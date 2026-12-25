package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/features"
	"bulwarkcp/internal/netguard"
	"bulwarkcp/internal/store/db"
)

const (
	uptimeParallel = 10
	uptimeTimeout  = 8 * time.Second
	uptimeBudget   = 12 * time.Second // of one run, because other tasks wait for it; must be longer than uptimeTimeout
	uptimePerRun   = 50
	uptimePerSite  = 5       // in one run; the others are first in the next one
	uptimeBody     = 1 << 20 // searched for the keyword
	failuresToDown = 3       // the first ones are repeated after 30 seconds, see DueUptimeChecks
)

func UptimeKey(id int64) string { return fmt.Sprintf("uptime:%d", id) }

// ownHost reports whether a name belongs to the site of a check, or, for checks of admins without a site, to any site.
func ownHost(ctx context.Context, d *Deps, siteID *int64) func(string) bool {
	return func(host string) bool {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if panel, err := d.Store.Setting(ctx, SettingHostname); err != nil || strings.EqualFold(panel, host) {
			return false // also when a wildcard of the site covers the panel
		}
		if siteID == nil {
			_, err := d.Store.SiteOfDomain(ctx, host)
			return err == nil
		}
		domains, _ := d.Store.DomainsOfSite(ctx, *siteID)
		for _, name := range domains {
			if name == host {
				return true
			}
			if parent, wildcard := strings.CutPrefix(name, "*."); wildcard {
				if _, rest, ok := strings.Cut(host, "."); ok && rest == parent {
					return true
				}
			}
		}
		return false
	}
}

// probe is replaced in tests.
var probe = func(ctx context.Context, d *Deps, c db.UptimeCheck) error {
	client := netguard.Client(netguard.Dialer{Timeout: uptimeTimeout, OwnHost: ownHost(ctx, d, c.SiteID), Ports: []uint16{80, 443}}, 5)
	return fetch(ctx, client, c.Url, c.Keyword)
}

// fetch returns an error that is a sentence for the user.
func fetch(ctx context.Context, client *http.Client, address, keyword string) error {
	if u, err := url.Parse(address); err != nil || netguard.CheckURL(u) != nil {
		return errors.New("The address isn't valid.") //nolint:staticcheck // shown to the user
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return errors.New("The address isn't valid.") //nolint:staticcheck // shown to the user
	}
	req.Header.Set("User-Agent", "BulwarkCP uptime check")
	res, err := client.Do(req)
	if err != nil {
		return errors.New(netguard.Explain(err))
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return fmt.Errorf("The site answers with error %d (%s).", res.StatusCode, http.StatusText(res.StatusCode)) //nolint:staticcheck,revive // shown to the user
	}
	if keyword == "" {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, uptimeBody))
	if err != nil {
		return errors.New(netguard.Explain(err))
	}
	if !bytes.Contains(body, []byte(keyword)) {
		return errors.New("The page loads, but the expected text isn't on it.") //nolint:staticcheck // shown to the user
	}
	return nil
}

func checkUptime(ctx context.Context, d *Deps, now time.Time) error {
	due, err := d.Store.DueUptimeChecks(ctx, now.Unix())
	if err != nil {
		return err
	}
	due = fairShare(due)
	var wg sync.WaitGroup
	slots := make(chan struct{}, uptimeParallel)
	problems := make([]error, len(due))
	lastStart := time.Now().Add(uptimeBudget - uptimeTimeout)
	for i, c := range due {
		slots <- struct{}{}
		if time.Now().After(lastStart) { // still due next time, and then the first
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			problems[i] = guarded(func() error { return checkOne(ctx, d, c) })
		})
	}
	wg.Wait()
	return errors.Join(problems...)
}

// fairShare keeps the checks that waited longest, but only a few of each site.
func fairShare(due []db.UptimeCheck) []db.UptimeCheck {
	perSite := map[int64]int{}
	out := []db.UptimeCheck{}
	for _, c := range due {
		if len(out) == uptimePerRun {
			break
		}
		if c.SiteID != nil {
			if perSite[*c.SiteID]++; perSite[*c.SiteID] > uptimePerSite {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

func checkOne(ctx context.Context, d *Deps, c db.UptimeCheck) error {
	start := time.Now()
	failure := probe(ctx, d, c)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	result := db.SetUptimeResultParams{State: "up", LastMs: time.Since(start).Milliseconds(), CheckedAt: start.Unix(), ID: c.ID, Url: c.Url}
	if failure != nil {
		result.State, result.Failures, result.LastError = c.State, c.Failures+1, failure.Error()
		if result.Failures >= failuresToDown {
			result.State = "down"
		}
	}
	n, err := d.Store.SetUptimeResult(ctx, result)
	if err != nil || n == 0 || result.State == c.State { // 0: changed or deleted in the meantime
		return err
	}
	switch {
	case result.State == "down":
		u, err := url.Parse(c.Url)
		if err != nil {
			return err
		}
		return RaiseAlert(ctx, d, Alert{Key: UptimeKey(c.ID), Severity: "critical", Title: u.Host + " is down", Detail: result.LastError + " Checked: " + u.Scheme + "://" + u.Host + u.EscapedPath(), SiteID: c.SiteID})
	case c.State == "down":
		return ClearAlert(ctx, d, UptimeKey(c.ID))
	}
	return nil
}

func init() {
	wasOn := true // once after each start: alerts may be left from before
	Every("uptime", 30*time.Second, func(ctx context.Context, d *Deps) error {
		on := features.Enabled(ctx, d.Store, "uptime")
		if !on {
			if !wasOn {
				return nil
			}
			wasOn = false
			return clearStaleAlerts(ctx, d, "uptime:", func(string) bool { return false })
		}
		wasOn = true
		return checkUptime(ctx, d, time.Now())
	})
}
