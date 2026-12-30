package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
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
	// DefaultAlertAfter is how many failures in a row make an alert. All before it are repeated after 30 seconds, see DueUptimeChecks.
	DefaultAlertAfter = 3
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
	ctx, cancel := context.WithTimeout(ctx, uptimeTimeout)
	defer cancel()
	var options UptimeOptions
	if err := json.Unmarshal([]byte(c.Options), &options); err != nil {
		return fmt.Errorf("The settings of this check can't be read. Save them again.") //nolint:staticcheck,revive // shown to the user
	}
	dialer := netguard.Dialer{Timeout: uptimeTimeout, OwnHost: ownHost(ctx, d, c.SiteID)}
	switch c.Kind {
	case UptimeHTTP:
		dialer.Ports = []uint16{80, 443}
		return fetch(ctx, netguard.Client(dialer, 5), c.Url, c.Keyword)
	case UptimeTCP:
		dialer.OwnPorts = options.OwnPorts
		return checkPort(ctx, dialer, c.Url)
	case UptimeCertificate:
		dialer.OwnPorts = options.OwnPorts
		return checkCertificate(ctx, dialer, c.Url, options.WarnDays)
	case UptimeFile:
		return checkFile(ctx, d, c, options)
	}
	return fmt.Errorf("This version of the panel doesn't know the kind of this check.") //nolint:staticcheck,revive // shown to the user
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
	result := db.SetUptimeResultParams{State: "up", LastMs: time.Since(start).Milliseconds(), CheckedAt: start.Unix(), ID: c.ID, Kind: c.Kind, Url: c.Url, Options: c.Options, Keyword: c.Keyword, AlertAfter: c.AlertAfter, WasCheckedAt: c.CheckedAt}
	if failure != nil {
		result.State, result.Failures, result.LastError = c.State, c.Failures+1, failure.Error()
		if result.Failures >= c.AlertAfter {
			result.State = "down"
		}
	}
	n, err := d.Store.SetUptimeResult(ctx, result)
	switch {
	case err != nil, n == 0: // changed or deleted in the meantime
		return err
	}
	// The alert first: the next look sees only the new state and would not close it any more.
	switch {
	case result.State == "down": // each time, because it can get worse; an alert that is open already stays as it is
		err = RaiseAlert(ctx, d, uptimeAlert(c, failure))
	case c.State == "down":
		err = ClearAlert(context.WithoutCancel(ctx), d, UptimeKey(c.ID))
	}
	return errors.Join(err, recordUptime(ctx, d, c, result.State, result.LastError, start))
}

// dropUnwatched closes the alerts of checks that rest, or whose site is offline on purpose: nothing would do so before it is back.
func dropUnwatched(ctx context.Context, d *Deps) error {
	watched, err := d.Store.WatchedUptimeChecks(ctx)
	if err != nil {
		return err
	}
	return clearStaleAlerts(ctx, d, "uptime:", func(name string) bool {
		return slices.ContainsFunc(watched, func(id int64) bool { return UptimeKey(id) == "uptime:"+name })
	})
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
		return errors.Join(dropUnwatched(ctx, d), checkUptime(ctx, d, time.Now()))
	})
}
