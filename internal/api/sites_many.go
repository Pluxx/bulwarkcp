package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// Changes to many sites at once: one that can't be changed doesn't stop the others, and the answer says why.

func (s *Server) ChangePhpVersion(ctx context.Context, in apigen.ChangePhpVersionRequestObject) (apigen.ChangePhpVersionResponseObject, error) {
	version := in.Body.Version
	if err := validate.PHPVersion(version); err != nil {
		return nil, badInput("version", "Choose one of the installed PHP versions.")
	}
	ids := slices.Compact(slices.Sorted(slices.Values(in.Body.SiteIds)))
	if slices.ContainsFunc(ids, func(id int64) bool { return !who(ctx).CanSite(id) }) {
		return nil, badInput("site_ids", "Choose only sites you have access to.")
	}
	note(ctx, "sites", ids)
	note(ctx, "version", version)
	out := apigen.ChangePhpVersion200JSONResponse{Jobs: []apigen.JobRef{}, Skipped: []apigen.SkippedSite{}}
	for _, id := range ids {
		jobID, err := s.changeConfig(ctx, id, func(site db.Site) (apigen.SiteConfig, error) { return withPHP(site, version) })
		var reason *Problem
		switch {
		case errors.As(err, &reason):
			out.Skipped = append(out.Skipped, apigen.SkippedSite{SiteID: id, Reason: reason.Message})
		case err != nil:
			return nil, err
		default:
			s.announce(ctx, jobID)
			out.Jobs = append(out.Jobs, apigen.JobRef{JobID: jobID})
		}
	}
	return out, nil
}

func withPHP(site db.Site, version string) (apigen.SiteConfig, error) {
	c, err := siteconf.Parse(site)
	switch {
	case err != nil:
		return c, err
	case c.Kind != "php":
		return c, problem(http.StatusConflict, "conflict", "This site doesn't run PHP.")
	case siteconf.FrankenPHP(c):
		return c, problem(http.StatusConflict, "conflict", "This site runs on FrankenPHP, which has a PHP version of its own.")
	case c.PhpVersion == version:
		return c, problem(http.StatusConflict, "conflict", "This site uses PHP %s already.", version)
	}
	c.PhpVersion = version
	return c, nil
}

func (s *Server) AddMissingUptime(ctx context.Context, _ apigen.AddMissingUptimeRequestObject) (apigen.AddMissingUptimeResponseObject, error) {
	out := apigen.AddMissingUptime200JSONResponse{Added: []int64{}, Skipped: []apigen.SkippedSite{}}
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		sites, err := q.ListSites(ctx)
		if err != nil {
			return err
		}
		checks, err := q.ListUptimeChecks(ctx)
		if err != nil {
			return err
		}
		total := len(checks)
		for _, site := range sites {
			has := slices.ContainsFunc(checks, func(c db.UptimeCheck) bool { return c.Kind == "http" && deref(c.SiteID) == site.ID })
			if has || site.State == "trashed" || site.State == "suspended" || !who(ctx).CanSite(site.ID) {
				continue
			}
			address, err := siteAddress(site)
			if err != nil {
				return err
			}
			reason := ""
			switch {
			case address == "":
				reason = "This site has no domain without a wildcard."
			case total >= maxUptimeChecks:
				reason = "There are as many uptime checks as the panel allows."
			}
			if reason != "" {
				out.Skipped = append(out.Skipped, apigen.SkippedSite{SiteID: site.ID, Reason: reason})
				continue
			}
			if _, err := q.CreateUptimeCheck(ctx, db.CreateUptimeCheckParams{SiteID: &site.ID, Kind: "http", Url: address, Options: "{}", AlertAfter: jobs.DefaultAlertAfter, IntervalS: defaultUptimeInterval, Enabled: 1}); err != nil {
				return err
			}
			total++
			out.Added = append(out.Added, site.ID)
		}
		return nil
	})
	note(ctx, "sites", out.Added)
	return out, err
}

// siteAddress is where visitors find a site, or "".
func siteAddress(site db.Site) (string, error) {
	c, err := siteconf.Parse(site)
	if err != nil {
		return "", err
	}
	scheme := "http://"
	if site.CertificateID != nil {
		scheme = "https://"
	}
	for _, name := range c.Domains {
		if !strings.HasPrefix(name, "*.") {
			return scheme + name + "/", nil
		}
	}
	return "", nil
}
