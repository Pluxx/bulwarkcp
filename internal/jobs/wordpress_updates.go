package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/store/db"
)

const (
	wordPressUpdates = "site.wordpress_updates"
	wordPressEvery   = 24 * time.Hour
)

// WordPressUpdatesArgs: Install is none (only look), minor (WordPress stays on its branch, such as 7.0) or all.
type WordPressUpdatesArgs struct {
	SiteID  int64  `json:"site_id"`
	Install string `json:"install"`
}

func WordPressUpdatesSpec(site db.Site, install string) Spec {
	title := "Update WordPress on " + site.Name
	if install == "none" {
		title = "Look for updates of WordPress on " + site.Name
	}
	return Spec{Kind: wordPressUpdates, Title: title, Lock: SiteLock(site.ID), SiteID: &site.ID, Args: WordPressUpdatesArgs{SiteID: site.ID, Install: install}}
}

func wordPressKey(kind string, siteID int64) string {
	return kind + ":" + strconv.FormatInt(siteID, 10)
}

func updateWordPress(ctx context.Context, r *Run, a WordPressUpdatesArgs) error {
	site, err := onlineSite(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	if a.Install != "none" {
		if err := backUpFirst(ctx, r, site); err != nil {
			return err
		}
	}
	out, err := r.Agent.SiteWordpressUpdates(ctx, ops.SiteWordpressUpdatesIn{Name: site.Name, Install: a.Install})
	if err != nil {
		if a.Install != "none" && ctx.Err() == nil {
			err = errors.Join(err, RaiseAlert(ctx, r.Deps, wordPressFailed(site, "Reason: "+outsideReason(err))))
		}
		return err
	}
	if site.App == "" { // brought along from another server
		if err := r.Store.SetSiteApp(ctx, db.SetSiteAppParams{App: "wordpress", ID: site.ID}); err != nil {
			return err
		}
	}
	if err := saveWordPress(ctx, r.Deps, site, out); err != nil {
		return err
	}
	if a.Install == "none" {
		return nil
	}
	listAfterUpdate(ctx, r, site)
	if out.Broken {
		return errors.Join(errors.New("the site answers with an error since the update"), RaiseAlert(ctx, r.Deps, Alert{
			Key: wordPressKey("wordpress-failed", site.ID), SiteID: &site.ID, Severity: "critical", Title: "The site " + site.Name + " answers with an error since the update of WordPress",
			Detail: "Look at the logs of the site, or restore its last backup.",
		}))
	}
	if len(out.Failed) > 0 {
		r.Result = "Not updated: " + strings.Join(out.Failed, ", ")
		return RaiseAlert(ctx, r.Deps, wordPressFailed(site, fmt.Sprintf("Not updated: %d. The job of the site names them.", len(out.Failed))))
	}
	r.Result = "WordPress, its plugins and themes are updated."
	return ClearAlert(ctx, r.Deps, wordPressKey("wordpress-failed", site.ID))
}

// listAfterUpdate renews the versions and drops the known holes that they no longer have. The next look does the same.
func listAfterUpdate(ctx context.Context, r *Run, site db.Site) {
	out, err := r.Agent.SiteWordpressExtensions(ctx, ops.SiteWordpressExtensionsIn{Name: site.Name})
	if err == nil {
		err = saveExtensions(ctx, r.Deps, site, out)
	}
	if err != nil {
		r.Printf("The list of plugins and themes could not be renewed: %v", err)
	}
}

// backUpFirst makes the way back from an update, if the site has a backup target.
func backUpFirst(ctx context.Context, r *Run, site db.Site) error {
	plan, err := r.Store.GetBackupPlan(ctx, site.ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && plan.Enabled == 0 {
		r.Printf("This site has no backups, so there is no way back from this change.")
		return nil
	}
	if err != nil {
		return err
	}
	r.Printf("Backing up the site first")
	// Customers may read this log and its error, which must not name where backups go.
	out := runBackup(ops.WithLog(ctx, func(string) {}), &Run{Deps: r.Deps, Job: r.Job, quiet: true}, site)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if out.err() != nil {
		r.Log.Error("backup before an update", "site", site.Name, "error", out.err())
	}
	if err := reportBackups(ctx, r.Deps, site, out); err != nil {
		return err
	}
	if !out.saved() {
		return errors.New("nothing was changed, because the backup before it failed. Start a backup of the site to see why")
	}
	return nil
}

// backUpIfWanted is for changes that save a backup only when an owner chose that.
func backUpIfWanted(ctx context.Context, r *Run, site db.Site) error {
	wanted, err := r.Store.Setting(ctx, SettingBackUpFirst)
	if err != nil || wanted != "1" {
		return err
	}
	return backUpFirst(ctx, r, site)
}

func wordPressFailed(site db.Site, detail string) Alert {
	return Alert{Key: wordPressKey("wordpress-failed", site.ID), SiteID: &site.ID, Severity: "warning", Title: "WordPress on " + site.Name + " could not be updated completely", Detail: detail}
}

// saveWordPress also tells people about waiting updates, once until all of them are installed.
func saveWordPress(ctx context.Context, d *Deps, site db.Site, out ops.SiteWordpressUpdatesOut) error {
	updates, err := json.Marshal(append([]ops.WordPressUpdate{}, out.Updates...))
	if err != nil {
		return err
	}
	if err := d.Store.SetWordPress(ctx, db.SetWordPressParams{SiteID: site.ID, Version: out.Version, Updates: string(updates), CheckedAt: time.Now().Unix()}); err != nil {
		return err
	}
	if err := events.Publish(ctx, d.Store, events.Event{Type: "site", SiteID: &site.ID, Data: map[string]any{"id": site.ID}}); err != nil {
		return err
	}
	key := wordPressKey("wordpress", site.ID)
	if len(out.Updates) == 0 {
		return ClearAlert(ctx, d, key)
	}
	// Without the names, which the plugins of the site choose.
	detail := fmt.Sprintf("Waiting updates: %d. The page of the site lists them.", len(out.Updates))
	return RaiseAlert(ctx, d, Alert{Key: key, SiteID: &site.ID, Severity: "info", Title: "WordPress on " + site.Name + " has updates", Detail: detail})
}

// checkWordPress looks at all sites that are due, one after another.
func checkWordPress(ctx context.Context, r *Run, _ struct{}) error {
	now := time.Now()
	sites, err := r.Store.WordPressDue(ctx, now.Add(-wordPressEvery).Unix())
	if err != nil {
		return err
	}
	for _, site := range sites {
		if err := r.Store.TryWordPress(ctx, db.TryWordPressParams{SiteID: site.ID, TriedAt: now.Unix()}); err != nil {
			return err
		}
		if err := checkOneWordPress(ctx, r, site); err != nil {
			if ctx.Err() != nil {
				return err
			}
			r.Printf("%s: %v", site.Name, err)
		}
	}
	r.Result = fmt.Sprintf("Sites: %d", len(sites))
	return nil
}

func checkOneWordPress(ctx context.Context, r *Run, site db.Site) error {
	out, err := r.Agent.SiteWordpressUpdates(ctx, ops.SiteWordpressUpdatesIn{Name: site.Name, Install: "none"})
	if err != nil {
		return err
	}
	state, err := r.Store.GetWordPress(ctx, site.ID)
	if err != nil {
		return err
	}
	if state.AutoUpdate == 0 || !minorUpdates(out) {
		return saveWordPress(ctx, r.Deps, site, out)
	}
	spec := WordPressUpdatesSpec(site, "minor")
	spec.Actor = "system"
	return enqueueAndWake(ctx, r.Deps, spec)
}

// minorUpdates: a new branch of WordPress waits for a person.
func minorUpdates(out ops.SiteWordpressUpdatesOut) bool {
	for _, u := range out.Updates {
		if u.Kind != "core" || wordPressBranch(u.To) == wordPressBranch(u.From) {
			return true
		}
	}
	return false
}

func wordPressBranch(version string) string {
	parts := strings.SplitN(version, ".", 3)
	return strings.Join(parts[:min(len(parts), 2)], ".")
}

func init() {
	Handle(wordPressUpdates, updateWordPress)
	Handle("wordpress.check", checkWordPress)
	Every("wordpress", time.Hour, func(ctx context.Context, d *Deps) error {
		due, err := d.Store.WordPressDue(ctx, time.Now().Add(-wordPressEvery).Unix())
		if err != nil || len(due) == 0 {
			return err
		}
		return enqueueAndWake(ctx, d, Spec{Kind: "wordpress.check", Title: "Look for updates of WordPress", Lock: "wordpress", Actor: "system", Args: struct{}{}})
	})
}
