package jobs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/store/db"
)

const (
	// SettingDomainExpiry switches the look-ups on, see PUT /domain-expiry.
	SettingDomainExpiry = "domain_expiry"
	domainAlertPrefix   = "domain-expiry:"
	lookupsPerRun       = 3 // spread over the day
	lookupAgain         = 24 * time.Hour
)

// RegistrableDomain is the part of a name that was registered at a registry, such as example.co.uk. ok is false for a name
// without one, such as an internal name.
func RegistrableDomain(host string) (string, bool) {
	host = strings.TrimPrefix(strings.ToLower(strings.TrimSuffix(host, ".")), "*.")
	if validate.Domain(host) != nil {
		return "", false
	}
	labels := strings.Split(host, ".")
	for i := 1; i < len(labels); i++ {
		suffix := strings.Join(labels[i:], ".")
		// Private suffixes such as github.io are skipped: the registry knows the name above them.
		if found, icann := publicsuffix.PublicSuffix(suffix); icann && found == suffix {
			return strings.Join(labels[i-1:], "."), true
		}
	}
	return "", false
}

// DomainsInUse are the registrable domains of the sites and of the panel.
func DomainsInUse(ctx context.Context, d *Deps) ([]string, error) {
	names, err := d.Store.AllDomains(ctx)
	if err != nil {
		return nil, err
	}
	panel, err := d.Store.Setting(ctx, SettingHostname)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, name := range append(names, panel) {
		if domain, ok := RegistrableDomain(name); ok {
			out = append(out, domain)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// lookupExpiry is replaced in tests. It returns the end of a registration.
var lookupExpiry = (&rdapClient{}).expiry

func syncDomains(ctx context.Context, d *Deps) ([]db.DomainExpiry, error) {
	used, err := DomainsInUse(ctx, d)
	if err != nil {
		return nil, err
	}
	for _, domain := range used {
		if err := d.Store.AddDomainExpiry(ctx, domain); err != nil {
			return nil, err
		}
	}
	rows, err := d.Store.ListDomainExpiry(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if _, found := slices.BinarySearch(used, row.Domain); !found {
			if err := d.Store.DeleteDomainExpiry(ctx, row.Domain); err != nil {
				return nil, err
			}
		}
	}
	return slices.DeleteFunc(rows, func(r db.DomainExpiry) bool { _, found := slices.BinarySearch(used, r.Domain); return !found }), nil
}

func watchDomains(ctx context.Context, d *Deps, now time.Time) error {
	on, err := d.Store.Setting(ctx, SettingDomainExpiry)
	if err != nil {
		return err
	}
	if on != "1" {
		return errors.Join(d.Store.ClearDomainExpiry(ctx), clearStaleAlerts(ctx, d, domainAlertPrefix, func(string) bool { return false }))
	}
	rows, err := syncDomains(ctx, d)
	if err != nil {
		return err
	}
	due := slices.Clone(rows)
	due = slices.DeleteFunc(due, func(r db.DomainExpiry) bool { return r.CheckedAt > now.Add(-lookupAgain).Unix() })
	slices.SortStableFunc(due, func(a, b db.DomainExpiry) int { return int(a.CheckedAt - b.CheckedAt) })
	for _, row := range due[:min(len(due), lookupsPerRun)] {
		// Noted first: also after a crash, a domain is asked about once a day at most.
		if err := d.Store.SetDomainExpiry(ctx, db.SetDomainExpiryParams{ExpiresAt: row.ExpiresAt, CheckedAt: now.Unix(), Domain: row.Domain}); err != nil {
			return err
		}
		expires, err := lookupExpiry(ctx, row.Domain)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			d.Log.Info("end of a domain registration is unknown", "domain", row.Domain, "error", err)
			expires = row.ExpiresAt // the last known date is better than none
		}
		if err := d.Store.SetDomainExpiry(ctx, db.SetDomainExpiryParams{ExpiresAt: expires, CheckedAt: now.Unix(), Domain: row.Domain}); err != nil {
			return err
		}
	}
	return judgeDomains(ctx, d, now)
}

// judgeDomains raises at 30 and again at 7 days. An unknown date changes nothing.
func judgeDomains(ctx context.Context, d *Deps, now time.Time) error {
	rows, err := d.Store.ListDomainExpiry(ctx)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	var problems []error
	for _, row := range rows {
		known[row.Domain] = true
		if row.ExpiresAt == 0 {
			continue
		}
		left := time.Unix(row.ExpiresAt, 0).Sub(now)
		if left > 30*24*time.Hour {
			problems = append(problems, ClearAlert(ctx, d, domainAlertPrefix+row.Domain))
			continue
		}
		severity := "warning"
		if left <= 7*24*time.Hour {
			severity = "critical"
		}
		date := time.Unix(row.ExpiresAt, 0).UTC().Format(time.DateOnly)
		problems = append(problems, RaiseAlert(ctx, d, Alert{
			Key: domainAlertPrefix + row.Domain, Severity: severity, Cause: date, Title: "The registration of " + row.Domain + " ends on " + date,
			Detail: "Renew it where you registered the domain. Without it, the sites under this name and their mail stop working.",
		}))
	}
	problems = append(problems, clearStaleAlerts(ctx, d, domainAlertPrefix, func(name string) bool { return known[name] }))
	return errors.Join(problems...)
}

func init() {
	// Apart, because a registry may answer slowly.
	EveryApart("domain registrations", 10*time.Minute,
		func(ctx context.Context, d *Deps) (bool, error) {
			on, err := d.Store.Setting(ctx, SettingDomainExpiry)
			if err != nil || on == "1" {
				return err == nil, err
			}
			rows, err := d.Store.ListDomainExpiry(ctx)
			return len(rows) > 0, err
		},
		func(ctx context.Context, d *Deps) error { return watchDomains(ctx, d, time.Now()) })
}
