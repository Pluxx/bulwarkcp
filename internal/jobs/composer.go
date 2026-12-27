package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const (
	composerKind     = "site.composer"
	changedInResult  = 10
	composerWayBack  = 20 * time.Minute
	errNoComposer    = "the site has no composer.json in its public folder or above it"
	errComposerInGit = "this site is deployed from Git. Update the packages in the repository, or the next deploy brings the old ones back"
)

// ComposerArgs: without Install, the job only looks. CheckPath is the page that has to work after an update.
type ComposerArgs struct {
	SiteID    int64  `json:"site_id"`
	Install   bool   `json:"install"`
	CheckPath string `json:"check_path"`
}

func ComposerSpec(site db.Site, install bool, checkPath string) Spec {
	title := "Look for newer Composer packages of " + site.Name
	if install {
		title = "Update the Composer packages of " + site.Name
	}
	return Spec{Kind: composerKind, Title: title, Lock: SiteLock(site.ID), SiteID: &site.ID, Args: ComposerArgs{SiteID: site.ID, Install: install, CheckPath: checkPath}}
}

func runComposer(ctx context.Context, r *Run, a ComposerArgs) error {
	site, err := onlineSite(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return err
	}
	folder, err := composerFolder(ctx, r, site.Name, c)
	if err != nil {
		return fmt.Errorf("look for composer.json: %w", err)
	}
	if folder == "" {
		if err := saveComposer(ctx, r, site, "", nil); err != nil || !a.Install {
			r.Result = "The site is no Composer project."
			return err
		}
		return errors.New(errNoComposer)
	}
	if a.Install {
		if err := installPackages(ctx, r, site, folder, a.CheckPath); err != nil {
			return err
		}
	}
	out, err := r.Agent.SiteComposerOutdated(ctx, ops.SiteComposerOutdatedIn{Name: site.Name, Folder: folder})
	if err != nil {
		if a.Install && ctx.Err() == nil { // the update itself worked
			r.Printf("The list of newer packages could not be read: %v", err)
			return nil
		}
		return err
	}
	if !a.Install {
		r.Result = fmt.Sprintf("Packages with a newer version: %d", len(out.Packages))
	}
	return saveComposer(ctx, r, site, folder, out.Packages)
}

// composerFolder looks in the public folder and in those above it. It returns "" when there is none.
func composerFolder(ctx context.Context, r *Run, site string, c apigen.SiteConfig) (string, error) {
	if c.Kind != "php" {
		return "", nil
	}
	for dir := path.Clean(c.Docroot); ; dir = path.Dir(dir) {
		_, err := r.Agent.FileRead(ctx, ops.FileReadIn{Site: site, Path: path.Join(dir, "composer.json"), Length: 1})
		if err == nil {
			return dir, nil
		}
		if ops.ErrorCode(err) != "not_found" {
			return "", err
		}
		if dir == "." || dir == "/" {
			return "", nil
		}
	}
}

func saveComposer(ctx context.Context, r *Run, site db.Site, folder string, packages []ops.ComposerPackage) error {
	raw, err := json.Marshal(append([]ops.ComposerPackage{}, packages...))
	if err != nil {
		return err
	}
	if err := r.Store.SetComposerProject(ctx, db.SetComposerProjectParams{SiteID: site.ID, Folder: folder, Packages: string(raw), CheckedAt: time.Now().Unix()}); err != nil {
		return err
	}
	return events.Publish(ctx, r.Store, events.Event{Type: "site", SiteID: &site.ID, Data: map[string]any{"id": site.ID}})
}

// installPackages leaves the site as it was, unless the update works. If this process dies in between, the agent still has the old packages
// and the next update starts from them.
func installPackages(ctx context.Context, r *Run, site db.Site, folder, checkPath string) error {
	if _, err := r.Store.GetGitDeploy(ctx, site.ID); err == nil {
		return errors.New(errComposerInGit)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	failedBefore := checkPage(ctx, r.Deps, site.ID, checkPath)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if failedBefore != nil {
		r.Printf("The page doesn't work before the update either, so it can't tell whether the update does: %v", failedBefore)
	}
	if err := backUpFirst(ctx, r, site); err != nil {
		return err
	}
	out, err := r.Agent.SiteComposerUpdate(ctx, ops.SiteComposerUpdateIn{Name: site.Name, Folder: folder})
	if err != nil {
		return err
	}
	if len(out.Changed) == 0 {
		r.Result = "All packages are up to date."
		return nil
	}
	finish := func(ctx context.Context, undo bool) error {
		_, err := r.Agent.SiteComposerFinish(ctx, ops.SiteComposerFinishIn{Name: site.Name, Folder: folder, Backup: out.Backup, Undo: undo})
		return err
	}
	for _, p := range out.Changed {
		r.Printf("%s", packageChange(p))
	}
	err = nil
	if failedBefore == nil {
		err = checkPage(ctx, r.Deps, site.ID, checkPath)
	}
	if err = errors.Join(err, ctx.Err()); err != nil {
		back, cancel := context.WithTimeout(context.WithoutCancel(ctx), composerWayBack)
		defer cancel()
		if undone := finish(back, true); undone != nil {
			return fmt.Errorf("the site doesn't work since the update (%w), and the old packages could not be brought back: %w", err, undone)
		}
		if still := checkPage(back, r.Deps, site.ID, checkPath); still != nil { // the scripts of the project ran again, or changed something else
			return fmt.Errorf("the site didn't work with the new packages. The old ones are back, but the page still fails: %w", still)
		}
		return fmt.Errorf("the site didn't work with the new packages and has its old ones again: %w", err)
	}
	r.Result = changesResult(out.Changed)
	if err := finish(ctx, false); err != nil { // only disk space: the next update tidies up
		r.Printf("The old packages could not be deleted: %v", err)
	}
	return lookForHolesAgain(ctx, r.Deps)
}

func packageChange(p ops.ComposerPackage) string {
	switch {
	case p.Current == "":
		return p.Name + " " + p.Newest + " (new)"
	case p.Newest == "":
		return p.Name + " " + p.Current + " (removed)"
	}
	return p.Name + " " + p.Current + " to " + p.Newest
}

func changesResult(changed []ops.ComposerPackage) string {
	var list []string
	for _, p := range changed[:min(len(changed), changedInResult)] {
		list = append(list, packageChange(p))
	}
	text := fmt.Sprintf("Changed packages: %d. %s", len(changed), strings.Join(list, ", "))
	if more := len(changed) - changedInResult; more > 0 {
		text += fmt.Sprintf(" and %d more, which the log names", more)
	}
	return text
}

func lookForHolesAgain(ctx context.Context, d *Deps) error {
	if on, err := d.Store.Setting(ctx, SettingKnownHoles); err != nil || on != "1" {
		return err
	}
	spec := KnownHolesSpec()
	spec.Actor = "system"
	return enqueueAndWake(ctx, d, spec)
}

func init() { Handle(composerKind, runComposer) }
