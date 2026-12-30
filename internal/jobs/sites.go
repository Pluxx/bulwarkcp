package jobs

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

type SiteArgs struct {
	SiteID int64 `json:"site_id"`
	// Previous is the config to go back to when the server refuses the new one.
	Previous string `json:"previous,omitempty"`
	// Applied is the config this job was made for. If the site has another one by now, that one stays.
	Applied string `json:"applied,omitempty"`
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
	return publishSite(ctx, d, id, state)
}

func publishSite(ctx context.Context, d *Deps, id int64, state string) error {
	return events.Publish(ctx, d.Store, events.Event{Type: "site", SiteID: &id, Data: map[string]any{"id": id, "state": state}})
}

// failSite records an error without lifting a suspension.
func failSite(ctx context.Context, d *Deps, id int64, cause error) {
	state, err := d.Store.FailSite(ctx, db.FailSiteParams{LastError: cause.Error(), ID: id})
	if err == nil {
		_ = publishSite(ctx, d, id, state)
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
	if err := undoTrash(ctx, r, site); err != nil {
		return err
	}
	want, err := siteconf.Build(ctx, r.Store.Queries, r.Box, site)
	if err != nil {
		return err
	}
	if _, err := r.Agent.SiteApply(ctx, ops.SiteApplyIn{Site: want}); err != nil {
		return err
	}
	if err := mailApplied(ctx, r.Deps, id, want); err != nil {
		return err
	}
	state := "active"
	if want.Suspended {
		state = "suspended"
	}
	if err := ClearAlert(ctx, r.Deps, refreshAlertKey(id)); err != nil {
		return err
	}
	return SetSiteState(ctx, r.Deps, id, state, "")
}

func applyOrRevert(ctx context.Context, r *Run, a SiteArgs) error {
	tried, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil {
		return err
	}
	if tried.State == "trashed" { // moved there while this job waited
		return nil
	}
	err = ApplySite(ctx, r, a.SiteID)
	// After a failed push to live, or an interrupted trip to the trash or back, the server also lacks its timers.
	down := tried.State == "failed" || tried.State == "pending" || tried.TrashID != ""
	if err == nil && down {
		if err := bringBack(ctx, r, tried); err != nil {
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
				if newer = err == nil && (site.Config != tried.Config || a.Applied != "" && site.Config != a.Applied); err != nil || newer {
					return err
				}
				if err := StoreSiteConfig(clean, q, r.Box, a.SiteID, a.Previous); err != nil {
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
			if revert != nil { // for example because another site has one of the old domains by now
				err = fmt.Errorf("%w; the previous settings could not be stored back: %w", err, revert)
				failSite(clean, r.Deps, a.SiteID, err)
				return err
			}
			if newer { // its own job applies it
				return fmt.Errorf("the change was not applied, and a newer one waits already: %w", err)
			}
			_ = events.Publish(clean, r.Store, events.Event{Type: "site", SiteID: &a.SiteID, Data: map[string]any{"id": a.SiteID}})
			if down { // it didn't run before either
				failSite(clean, r.Deps, a.SiteID, err)
				return err
			}
			// Two changes in a row: the server may never have had the previous settings, because the job before this one failed, too.
			if back := ApplySite(clean, r, a.SiteID); back != nil {
				err = fmt.Errorf("the change was not applied: %w; the server doesn't confirm the previous settings either: %w", err, back)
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
		if state == "suspended" { // that cancels the work on the site, but it should have its backup of the night
			if err := r.Store.RepeatCanceledBackup(ctx, db.RepeatCanceledBackupParams{SiteID: a.SiteID, Since: r.Job.CreatedAt - 1}); err != nil {
				return err
			}
		}
		if site.State == "trashed" { // decides only how it comes back
			return r.Store.SuspendTrashedSite(ctx, db.SuspendTrashedSiteParams{Suspended: flagOf(state == "suspended"), ID: a.SiteID})
		}
		if err := r.Store.SetSiteState(ctx, db.SetSiteStateParams{State: state, ID: a.SiteID}); err != nil {
			return err
		}
		if err := ApplySite(ctx, r, a.SiteID); err != nil {
			_ = SetSiteState(context.WithoutCancel(ctx), r.Deps, a.SiteID, site.State, err.Error())
			return err
		}
		if err := followSite(ctx, r, a.SiteID); err != nil || state == "suspended" {
			return err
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

// trashSite stores the trash ID first: whatever interrupts it, the next try, or undoTrash, finds the files.
func trashSite(ctx context.Context, r *Run, a SiteArgs) error {
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil || site.State == "trashed" {
		return err
	}
	if err := restApp(ctx, r, site.ID); err != nil {
		return err
	}
	stored := context.WithoutCancel(ctx)
	id := site.TrashID
	if id == "" {
		id = newTrashID()
		if err := r.Store.SetTrashID(ctx, db.SetTrashIDParams{TrashID: id, ID: site.ID}); err != nil {
			return err
		}
	}
	_, err = r.Agent.SiteTrash(ctx, ops.SiteTrashIn{Name: site.Name, TrashID: id})
	if ops.ErrorCode(err) == "not_found" {
		// Moved by an earlier try, or the site never got a folder because creating it failed.
		if site.TrashID == "" && site.State != "pending" && site.State != "failed" {
			return errors.Join(err, r.Store.SetTrashID(stored, db.SetTrashIDParams{ID: site.ID}))
		}
		err = nil
	}
	if err != nil {
		return err
	}
	err = r.Store.Tx(stored, func(q *db.Queries) error {
		return siteToTrash(stored, q, r.Box, site, db.MoveSiteToTrashParams{TrashedAt: time.Now().Unix(), ID: site.ID})
	})
	if err != nil {
		return err
	}
	r.Result = fmt.Sprintf("It can be restored for %d days. Then its files and databases are deleted.", trashDays)
	return publishSite(stored, r.Deps, site.ID, "trashed")
}

// undoTrash brings back the files of a site whose move to the trash was interrupted. Applying it would make a new, empty folder instead.
func undoTrash(ctx context.Context, r *Run, site db.Site) error {
	if site.TrashID == "" {
		return nil
	}
	_, err := r.Agent.SiteRestore(ctx, ops.SiteRestoreIn{Name: site.Name, TrashID: site.TrashID})
	if err != nil && ops.ErrorCode(err) != "not_found" { // not found: they never left
		return fmt.Errorf("bring the files back from the trash: %w", err)
	}
	return r.Store.SetTrashID(context.WithoutCancel(ctx), db.SetTrashIDParams{ID: site.ID})
}

func restoreSite(ctx context.Context, r *Run, a SiteArgs) error {
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil || site.State != "trashed" {
		return err
	}
	_, err = r.Agent.SiteRestore(ctx, ops.SiteRestoreIn{Name: site.Name, TrashID: site.TrashID})
	if ops.ErrorCode(err) == "not_found" { // an earlier try may have moved the files already
		back, lookErr := hasFolder(ctx, r, site.Name)
		if err = errors.Join(err, lookErr); back {
			err = nil
		}
	}
	if err != nil {
		return err
	}
	stored := context.WithoutCancel(ctx)
	err = r.Store.Tx(stored, func(q *db.Queries) error {
		site, err = siteFromTrash(stored, q, r.Box, site.ID)
		return err
	})
	if err != nil {
		return err
	}
	if err := ApplySite(ctx, r, site.ID); err != nil {
		failSite(context.WithoutCancel(ctx), r.Deps, site.ID, err)
		return err
	}
	return bringBack(ctx, r, site)
}

// bringBack repeats what the trash removed from the server and applying a site doesn't restore.
func bringBack(ctx context.Context, r *Run, site db.Site) error {
	for _, step := range afterRestore {
		if err := step(ctx, r, site); err != nil {
			return err
		}
	}
	return nil
}

// hasFolder looks for the live files of a site. An error means that nobody can tell.
func hasFolder(ctx context.Context, r *Run, name string) (bool, error) {
	_, err := r.Agent.SiteDisk(ctx, ops.SiteDiskIn{Name: name})
	switch {
	case ops.ErrorCode(err) == "not_found":
		return false, nil
	case ops.ErrorCode(err) == "canceled" && ctx.Err() == nil: // the agent's time was up while it counted the files
		return true, nil
	}
	return err == nil, err
}

func purgeSite(ctx context.Context, r *Run, a SiteArgs) error {
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil || site.State != "trashed" {
		return err
	}
	live, err := hasFolder(ctx, r, site.Name)
	if err != nil {
		return fmt.Errorf("nothing was deleted, because the panel could not find out whether the site was restored: %w", err)
	}
	if live { // restoring it was interrupted, and its databases are in use
		return errors.New("nothing was deleted, because the files of the site are back in their place. Restore the site to finish that. You can move it to the trash again afterwards")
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
	if err := forgetSiteInPolicies(ctx, r.Store, site.Name); err != nil {
		return err
	}
	if err := metrics.Forget(ctx, r.Store, "site."+site.Name); err != nil {
		return err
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
}

func flagOf(on bool) int64 {
	if on {
		return 1
	}
	return 0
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
	Handle("site.trash", trashSite)
	Handle("site.restore", restoreSite)
	Handle("site.purge", purgeSite)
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
