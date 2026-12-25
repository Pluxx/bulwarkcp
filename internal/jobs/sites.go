package jobs

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

type SiteArgs struct {
	SiteID int64 `json:"site_id"`
	// Previous is the config to go back to when the server refuses the new one.
	Previous string `json:"previous,omitempty"`
}

type SiteCreateArgs struct {
	SiteID      int64  `json:"site_id"`
	Certificate bool   `json:"certificate"`
	Database    string `json:"database"`
	// WordPress is set when the wizard installs it.
	WordPress *WordPress `json:"wordpress,omitempty"`
	// Setup is set when the wizard installs another app.
	Setup *AppSetup `json:"setup,omitempty"`
}

const trashDays = 7

// SetSiteState stores the state and tells open pages.
func SetSiteState(ctx context.Context, d *Deps, id int64, state, lastError string) error {
	if err := d.Store.SetSiteState(ctx, db.SetSiteStateParams{State: state, LastError: lastError, ID: id}); err != nil {
		return err
	}
	return events.Publish(ctx, d.Store, events.Event{Type: "site", SiteID: &id, Data: map[string]any{"id": id, "state": state}})
}

// failSite records an error without lifting a suspension.
func failSite(ctx context.Context, d *Deps, id int64, cause error) {
	state, err := d.Store.FailSite(ctx, db.FailSiteParams{LastError: cause.Error(), ID: id})
	if err == nil {
		_ = events.Publish(ctx, d.Store, events.Event{Type: "site", SiteID: &id, Data: map[string]any{"id": id, "state": state}})
	}
}

// ApplySite brings the server to the stored state of a site.
func ApplySite(ctx context.Context, r *Run, id int64) error {
	site, err := r.Store.GetSite(ctx, id)
	if err != nil {
		return err
	}
	if site.State == "trashed" {
		return nil
	}
	want, err := siteconf.Build(ctx, r.Store.Queries, r.Box, site)
	if err != nil {
		return err
	}
	if _, err := r.Agent.SiteApply(ctx, ops.SiteApplyIn{Site: want}); err != nil {
		return err
	}
	state := "active"
	if want.Suspended {
		state = "suspended"
	}
	return SetSiteState(ctx, r.Deps, id, state, "")
}

func applyOrRevert(ctx context.Context, r *Run, a SiteArgs) error {
	tried, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil {
		return err
	}
	err = ApplySite(ctx, r, a.SiteID)
	if err == nil && tried.State == "failed" { // a failed push to live leaves the site suspended on the server, without its timers
		if err := applyAllCron(ctx, r, tried); err != nil {
			return fmt.Errorf("the site is online again, but not all of its scheduled commands: %w", err)
		}
		return nil
	}
	if err == nil {
		return movePHPCommands(ctx, r, a)
	}
	// The agent already rolled the server back; bring the stored state in line with it.
	clean := context.WithoutCancel(ctx)
	if a.Previous != "" {
		var domains struct {
			Domains         []string `json:"domains"`
			RedirectDomains []string `json:"redirect_domains"`
		}
		if json.Unmarshal([]byte(a.Previous), &domains) == nil {
			newer := false
			revert := r.Store.Tx(clean, func(q *db.Queries) error {
				site, err := q.GetSite(clean, a.SiteID)
				if newer = err == nil && site.Config != tried.Config; err != nil || newer {
					return err
				}
				if err := q.SetSiteConfig(clean, db.SetSiteConfigParams{Config: a.Previous, ID: a.SiteID}); err != nil {
					return err
				}
				if err := q.DeleteSiteDomains(clean, a.SiteID); err != nil {
					return err
				}
				for _, name := range append(domains.Domains, domains.RedirectDomains...) {
					if err := q.AddSiteDomain(clean, db.AddSiteDomainParams{Domain: name, SiteID: a.SiteID}); err != nil {
						return err
					}
				}
				return nil
			})
			if revert != nil {
				return fmt.Errorf("%w; the previous settings could not be stored back: %w", err, revert)
			}
			if newer { // its own job applies it
				return fmt.Errorf("the change was not applied, and a newer one waits already: %w", err)
			}
			_ = events.Publish(clean, r.Store, events.Event{Type: "site", SiteID: &a.SiteID, Data: map[string]any{"id": a.SiteID}})
			if tried.State == "failed" { // it didn't run before either
				failSite(clean, r.Deps, a.SiteID, err)
				return err
			}
			return fmt.Errorf("the change was not applied, the site runs with its previous settings: %w", err)
		}
	}
	failSite(clean, r.Deps, a.SiteID, err)
	return err
}

func setSuspended(state string) func(context.Context, *Run, SiteArgs) error {
	return func(ctx context.Context, r *Run, a SiteArgs) error {
		site, err := r.Store.GetSite(ctx, a.SiteID)
		if err != nil {
			return err
		}
		if err := r.Store.SetSiteState(ctx, db.SetSiteStateParams{State: state, ID: a.SiteID}); err != nil {
			return err
		}
		if err := ApplySite(ctx, r, a.SiteID); err != nil {
			_ = SetSiteState(context.WithoutCancel(ctx), r.Deps, a.SiteID, site.State, err.Error())
			return err
		}
		if state == "suspended" {
			return nil
		}
		// Suspending stopped the timers on the server, and only the panel knows which of them were on.
		if err := applyAllCron(ctx, r, site); err != nil {
			return fmt.Errorf("the site is online again, but not all of its scheduled commands: %w", err)
		}
		return nil
	}
}

// movePHPCommands gives the scheduled commands the site's new PHP, whose program is part of their units.
func movePHPCommands(ctx context.Context, r *Run, a SiteArgs) error {
	if a.Previous == "" {
		return nil
	}
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil {
		return err
	}
	now, err := siteconf.Parse(site)
	if err != nil {
		return err
	}
	before, err := siteconf.Parse(db.Site{Config: a.Previous})
	if err != nil {
		return err
	}
	if now.Kind != "php" || before.PhpVersion == now.PhpVersion && siteconf.FrankenPHP(before) == siteconf.FrankenPHP(now) {
		return nil
	}
	if err := applyAllCron(ctx, r, site); err != nil {
		return fmt.Errorf("the site runs with its new PHP, but not all of its scheduled commands do: %w", err)
	}
	return nil
}

func newTrashID() string {
	raw := make([]byte, 4)
	_, _ = rand.Read(raw)
	return fmt.Sprintf("%s-%x", time.Now().UTC().Format("20060102"), raw)
}

func init() {
	Handle("site.create", func(ctx context.Context, r *Run, a SiteCreateArgs) error {
		site, err := r.Store.GetSite(ctx, a.SiteID)
		if err != nil {
			return err
		}
		r.Printf("Creating site %s", site.Name)
		if err := ApplySite(ctx, r, a.SiteID); err != nil {
			failSite(context.WithoutCancel(ctx), r.Deps, a.SiteID, err)
			return err
		}
		for _, step := range afterCreate {
			if err := step(ctx, r, site, a); err != nil {
				return err
			}
		}
		switch { // last, because it needs the database
		case a.WordPress != nil:
			return installWordPress(ctx, r, a.SiteID, *a.WordPress, nil)
		case a.Setup != nil:
			return installApp(ctx, r, a.SiteID, *a.Setup, nil)
		}
		return nil
	})
	Handle("site.apply", applyOrRevert)
	Handle("site.suspend", setSuspended("suspended"))
	Handle("site.resume", setSuspended("active"))
	Handle("site.restart", func(ctx context.Context, r *Run, a SiteArgs) error {
		site, err := r.Store.GetSite(ctx, a.SiteID)
		if err != nil {
			return err
		}
		_, err = r.Agent.SiteRestart(ctx, ops.SiteRestartIn{Name: site.Name})
		return err
	})
	Handle("site.scan", func(ctx context.Context, r *Run, a SiteArgs) error {
		site, err := r.Store.GetSite(ctx, a.SiteID)
		if err != nil {
			return err
		}
		res, err := r.Agent.SiteScan(ctx, ops.SiteScanIn{Name: site.Name})
		if err != nil {
			return err
		}
		for _, f := range res.Findings {
			r.Printf("%s", f)
		}
		r.Result = fmt.Sprintf("%d files checked, %d suspicious", res.Scanned, len(res.Findings))
		return nil
	})
	Handle("site.trash", func(ctx context.Context, r *Run, a SiteArgs) error {
		site, err := r.Store.GetSite(ctx, a.SiteID)
		if err != nil || site.State == "trashed" {
			return err
		}
		id := newTrashID()
		if _, err := r.Agent.SiteTrash(ctx, ops.SiteTrashIn{Name: site.Name, TrashID: id}); err != nil {
			return err
		}
		r.Result = fmt.Sprintf("It can be restored for %d days. Then its files and databases are deleted.", trashDays)
		if err := r.Store.SetSiteTrash(ctx, db.SetSiteTrashParams{State: "trashed", TrashID: id, TrashedAt: time.Now().Unix(), ID: site.ID}); err != nil {
			return err
		}
		return SetSiteState(ctx, r.Deps, site.ID, "trashed", "")
	})
	Handle("site.restore", func(ctx context.Context, r *Run, a SiteArgs) error {
		site, err := r.Store.GetSite(ctx, a.SiteID)
		if err != nil || site.State != "trashed" {
			return err
		}
		if _, err := r.Agent.SiteRestore(ctx, ops.SiteRestoreIn{Name: site.Name, TrashID: site.TrashID}); err != nil {
			return err
		}
		if err := r.Store.SetSiteTrash(ctx, db.SetSiteTrashParams{State: "pending", ID: site.ID}); err != nil {
			return err
		}
		if err := applyOrRevert(ctx, r, a); err != nil {
			return err
		}
		for _, step := range afterRestore {
			if err := step(ctx, r, site); err != nil {
				return err
			}
		}
		return nil
	})
	Handle("site.purge", func(ctx context.Context, r *Run, a SiteArgs) error {
		site, err := r.Store.GetSite(ctx, a.SiteID)
		if err != nil || site.State != "trashed" {
			return err
		}
		// The files go first: after that nobody can restore a site that lacks its databases. Not found: an earlier try got this far.
		if _, err := r.Agent.SitePurge(ctx, ops.SitePurgeIn{Name: site.Name, TrashID: site.TrashID}); err != nil && ops.ErrorCode(err) != "not_found" {
			return err
		}
		for _, step := range duringPurge {
			if err := step(ctx, r, site); err != nil {
				return err
			}
		}
		if err := r.Store.RetireName(ctx, site.Name); err != nil {
			return err
		}
		if err := r.Store.DeleteSite(ctx, site.ID); err != nil {
			return err
		}
		if err := shellKeysChanged(ctx, r); err != nil { // the site is gone all the same, and its keys open nothing any more
			r.Printf("Its SSH keys are still in the list of the server: %v", err)
		}
		return events.Publish(ctx, r.Store, events.Event{Type: "site", AdminOnly: true, Data: map[string]any{"id": site.ID, "state": "deleted"}})
	})
	Every("trash", 6*time.Hour, func(ctx context.Context, d *Deps) error {
		rows, err := d.Store.ExpiredTrash(ctx, time.Now().AddDate(0, 0, -trashDays).Unix())
		if err != nil {
			return err
		}
		for _, site := range rows {
			if _, err := Enqueue(ctx, d.Store.Queries, d.Box, Spec{Kind: "site.purge", Title: "Delete for good: " + site.Name, Lock: SiteLock(site.ID), Actor: "system", SiteID: &site.ID, Args: SiteArgs{SiteID: site.ID}}); err != nil {
				return err
			}
		}
		if len(rows) > 0 {
			Wake()
		}
		return nil
	})
}
