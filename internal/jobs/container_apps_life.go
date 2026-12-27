package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/store/db"
)

// appOf returns false for a site without an app.
func appOf(ctx context.Context, q *db.Queries, siteID int64) (db.App, bool, error) {
	app, err := q.GetApp(ctx, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return app, false, nil
	}
	if err != nil {
		return app, false, fmt.Errorf("look for the app of the site: %w", err)
	}
	return app, true, nil
}

func controlApp(ctx context.Context, r *Run, a AppControlArgs) error {
	if a.Action != "start" && a.Action != "stop" && a.Action != "restart" {
		return fmt.Errorf("unknown action %q", a.Action)
	}
	if _, err := onlineSite(ctx, r, a.SiteID); err != nil {
		return err
	}
	ctx, w, err := openApp(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	if w.app.Release == 0 {
		return errors.New("the app has no release yet; update it first")
	}
	if a.Action == "stop" {
		err = w.stop(ctx)
	} else {
		err = w.start(ctx, a.Action == "restart")
	}
	if err != nil {
		return w.hidden(err)
	}
	_ = w.retryDeletion(ctx, a.Action != "stop") // the log says so
	return forgetResume(context.WithoutCancel(ctx), r.Store, w.stack.ID)
}

// stop shows the maintenance page first. A failure leaves the state that the server has.
func (w *appWork) stop(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	if err := w.settle(ctx, StackStopped, ""); err != nil {
		return err
	}
	if err := w.control(ctx, "stop"); err != nil {
		return errors.Join(err, w.settle(ctx, StackFailed, w.secrets.hide("The app could not be stopped: "+err.Error())))
	}
	return nil
}

// start writes the files again, because what a failed or interrupted change left there may be another release.
func (w *appWork) start(ctx context.Context, again bool) error {
	err := w.apply(ctx, w.config, !again, w.live())
	if err == nil && again {
		err = w.control(ctx, "restart")
	}
	if err == nil {
		err = w.waitUntilHealthy(ctx, w.app.Slot, w.config.HealthPath)
	}
	if err == nil {
		return w.settle(context.WithoutCancel(ctx), StackActive, "")
	}
	err = why(ctx, err)
	w.showLogs(context.WithoutCancel(ctx))
	return errors.Join(err, w.settle(context.WithoutCancel(ctx), StackFailed, w.secrets.hide("The app did not start: "+err.Error())))
}

func (w *appWork) showLogs(ctx context.Context) {
	out, err := w.Agent.StackLogs(ctx, ops.StackLogsIn{Name: w.stack.Name, Lines: 40})
	if err != nil {
		return
	}
	for _, line := range out.Lines {
		w.Printf("%s", w.secrets.hide(line))
	}
}

// followSite stops the app of a site that went offline, and starts one that ran before when the site is back.
func followSite(ctx context.Context, r *Run, siteID int64) error {
	_, ok, err := appOf(ctx, r.Store.Queries, siteID)
	if err != nil || !ok {
		return err
	}
	ctx, w, err := openApp(ctx, r, siteID)
	if err != nil {
		return err
	}
	if rests(w.site) { // in every state: the containers of an app that failed may run on
		return w.rest(ctx)
	}
	if w.app.Release == 0 || w.stack.State != StackActive {
		return nil
	}
	if err := w.start(ctx, false); err != nil {
		return w.errorf("the site is back, but not its app: %v", err)
	}
	_ = w.retryDeletion(ctx, true) // the log says so
	return nil
}

// rests says whether an app must not run, because its site is offline.
func rests(site db.Site) bool { return site.State == "trashed" || isOffline(site) }

// appRests is false for a stack without an app.
func appRests(ctx context.Context, q *db.Queries, stack db.Stack) (bool, error) {
	app, err := q.AppOfStack(ctx, stack.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("look for the app of the stack: %w", err)
	}
	site, err := q.GetSite(ctx, app.SiteID)
	if err != nil {
		return false, fmt.Errorf("load the site of the app: %w", err)
	}
	return rests(site), nil
}

// ErrRestoreOffline: the command could only run once the site is back, when nobody waits for it any more.
var ErrRestoreOffline = errors.New("the site of this app is offline, but the app has a command that must run after a restore. Bring the site back online first")

// CheckAppRestore refuses a restore after which the command of the app could not run.
func CheckAppRestore(ctx context.Context, q *db.Queries, stack db.Stack) error {
	offline, err := appRests(ctx, q, stack)
	if err != nil || !offline {
		return err
	}
	command, err := restoreCommand(ctx, q, stack)
	if err == nil && len(command) > 0 {
		err = ErrRestoreOffline
	}
	return err
}

func restoreCommand(ctx context.Context, q *db.Queries, stack db.Stack) ([]string, error) {
	app, err := q.AppOfStack(ctx, stack.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("look for the app of the stack: %w", err)
	}
	var config apigen.AppConfig
	if err := json.Unmarshal([]byte(app.Config), &config); err != nil {
		return nil, fmt.Errorf("read the settings of the app: %w", err)
	}
	return config.Commands.Restore, nil
}

// rest stops the containers of an app that starts again together with its site.
func (w *appWork) rest(ctx context.Context) error {
	if err := w.control(ctx, "stop"); err != nil && ops.ErrorCode(err) != "not_found" {
		return fmt.Errorf("the app of the site could not be stopped: %w", w.errorf("%v", err))
	}
	return nil
}

// restApp is for a site on its way to the trash.
func restApp(ctx context.Context, r *Run, siteID int64) error {
	_, ok, err := appOf(ctx, r.Store.Queries, siteID)
	if err != nil || !ok {
		return err
	}
	ctx, w, err := openApp(ctx, r, siteID)
	if err != nil {
		return err
	}
	return w.rest(ctx)
}

// forgetRelease deletes a release with its image and the copy of its database, so that nobody can go back to it. It may be repeated.
func forgetRelease(ctx context.Context, r *Run, a AppForgetArgs) error {
	ctx, w, err := openApp(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	if a.Number == w.app.Release {
		return fmt.Errorf("release %d is live", a.Number)
	}
	_ = w.retryDeletion(ctx, w.stack.State == StackActive) // the log says so
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		row, err := q.GetAppRelease(ctx, db.GetAppReleaseParams{SiteID: a.SiteID, Number: a.Number})
		if errors.Is(err, sql.ErrNoRows) { // this job runs again
			return nil
		}
		if err == nil {
			err = distrustCache(ctx, q, row)
		}
		if err != nil {
			return err
		}
		return q.DeleteAppRelease(ctx, db.DeleteAppReleaseParams{SiteID: a.SiteID, Number: a.Number})
	})
	if err != nil {
		return fmt.Errorf("delete release %d: %w", a.Number, err)
	}
	left, err := r.Store.ListAppReleases(ctx, a.SiteID)
	if err != nil {
		return fmt.Errorf("list the releases that stay: %w", err)
	}
	if err := w.prune(ctx, false); err != nil {
		return w.errorf("release %d can't be used any more, but its files are still on the server. The next task of the app tries that again: %v", a.Number, err)
	}
	r.Result = fmt.Sprintf("Release %d was deleted.", a.Number)
	if slices.ContainsFunc(left, func(row db.AppRelease) bool { return row.ImageNumber == a.Number && row.State != releaseFailed }) {
		r.Result = fmt.Sprintf("Release %d was deleted. Another release uses its image, so that stays.", a.Number)
	}
	return publishStack(ctx, r.Deps, w.stack.ID, w.stack.State)
}

// deleteApp may be repeated: each step knows whether it has happened.
func deleteApp(ctx context.Context, r *Run, a AppDeleteArgs) error {
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if a.Backup {
		if err := lastAppBackup(ctx, r, a.SiteID); err != nil {
			return fmt.Errorf("nothing was deleted, because the backup failed: %w", err)
		}
		a.Backup = false
		sealed, err := r.Box.SealJSON(argsLabel, a)
		if err == nil {
			err = r.Store.SetRunningJobArgs(ctx, db.SetRunningJobArgsParams{ArgsEnc: sealed, ID: r.Job.ID})
		}
		if err != nil {
			return fmt.Errorf("nothing was deleted, because the progress could not be stored: %w", err)
		}
	}
	r.Printf("Deleting the site %s, its app and all of its data", site.Name)
	if err := trashSite(ctx, r, SiteArgs{SiteID: a.SiteID}); err != nil {
		return fmt.Errorf("take the site offline: %w", err)
	}
	r.Result = ""
	return purgeSite(ctx, r, SiteArgs{SiteID: a.SiteID})
}

func lastAppBackup(ctx context.Context, r *Run, siteID int64) error {
	ctx, w, err := openApp(ctx, r, siteID)
	if err != nil {
		return err
	}
	place, err := OpenStackPlace(ctx, r.Store.Queries, r.Box, w.stack.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return errNoStackPlan
	}
	if err == nil {
		err = saveOnPlan(ctx, r, w.stack, place)
	}
	if err != nil {
		return w.errorf("%v", err)
	}
	return nil
}

func dropApp(ctx context.Context, r *Run, site db.Site) error {
	app, ok, err := appOf(ctx, r.Store.Queries, site.ID)
	if err != nil || !ok {
		return err
	}
	if err := deleteStack(ctx, r, StackArgs{StackID: app.StackID}); err != nil {
		return fmt.Errorf("delete the app of the site: %w", err)
	}
	return errors.Join(r.Store.DeleteSetting(ctx, appVolumesKey(site.ID)), r.Store.DeleteSetting(ctx, appCacheKey(site.ID)), ClearAlert(ctx, r.Deps, DeployAlertKey(site.ID)))
}

// appStack is an app that is reached through its stack, or nil. The progress of the context hides its secrets.
func appStack(ctx context.Context, r *Run, stack db.Stack) (context.Context, *appWork, error) {
	if stack.Recipe != AppRecipe {
		return ctx, nil, nil
	}
	app, err := r.Store.AppOfStack(ctx, stack.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return ctx, nil, nil
	}
	if err != nil {
		return ctx, nil, fmt.Errorf("look for the app of the stack: %w", err)
	}
	return openApp(ctx, r, app.SiteID)
}

// beforeAppBackup lets the app write what belongs into its backup.
func beforeAppBackup(ctx context.Context, r *Run, stack db.Stack) error {
	ctx, w, err := appStack(ctx, r, stack)
	if err != nil || w == nil || w.app.Release == 0 {
		return err
	}
	if w.stack.State != StackPending { // or an update is at work on it, which has tried this already
		_ = w.retryDeletion(ctx, w.stack.State == StackActive)
	}
	if len(w.config.Commands.Backup) == 0 {
		return nil
	}
	if stack.State != StackActive || rests(w.site) {
		w.Printf("The app doesn't run, so its command for backups was left out")
		return nil
	}
	return w.hidden(w.command(ctx, "backups", w.app.Slot, w.config.Commands.Backup))
}

// afterAppRestore has the app take over the restored data. The site shows its maintenance page meanwhile.
func afterAppRestore(ctx context.Context, r *Run, stack db.Stack) error {
	ctx, w, err := appStack(ctx, r, stack)
	if err != nil || w == nil || w.app.Release == 0 {
		return err
	}
	if command := w.config.Commands.Restore; len(command) > 0 {
		if err := w.command(ctx, "restored backups", w.app.Slot, command); err != nil {
			return w.hidden(err)
		}
	}
	return w.hidden(w.waitUntilHealthy(ctx, w.app.Slot, w.config.HealthPath))
}

// appStackChanged gives nginx the port of the app, or the maintenance page, after the state of a stack changed.
func appStackChanged(ctx context.Context, r *Run, stackID int64) error {
	app, err := r.Store.AppOfStack(ctx, stackID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look for the app of the stack: %w", err)
	}
	if err := ApplySite(ctx, r, app.SiteID); err != nil {
		return fmt.Errorf("switch the site of the app: %w", err)
	}
	return nil
}

// rebuildAppImage gets the live release again on a new server. Releases from before were only on the old one.
func rebuildAppImage(ctx context.Context, r *Run, stack db.Stack) error {
	ctx, w, err := appStack(ctx, r, stack)
	if err != nil || w == nil || w.app.Release == 0 {
		return err
	}
	row := w.release
	if w.config.Source == apigen.AppConfigSourceGit {
		d, missing := w.repository(ctx)
		if missing != nil {
			return missing
		}
		err = w.buildInto(ctx, d, &row, w.config, row.CommitID, false)
	} else {
		err = w.fetchInto(ctx, &row, digestOnly(row.Image, row.Digest), w.config.RegistryUser, w.registry)
	}
	if err != nil {
		return w.hidden(err)
	}
	return r.Store.Tx(context.WithoutCancel(ctx), func(q *db.Queries) error {
		err := q.SetAppReleaseImage(ctx, db.SetAppReleaseImageParams{
			ImageNumber: row.ImageNumber, Digest: row.Digest, ImageID: row.ImageID, CommitID: row.CommitID, Size: row.Size, SiteID: row.SiteID, Number: row.Number,
		})
		if err != nil {
			return err
		}
		if err := q.SetAppReleaseDump(ctx, db.SetAppReleaseDumpParams{SiteID: row.SiteID, Number: row.Number}); err != nil { // it isn't in the backup
			return err
		}
		releases, err := q.ListAppReleases(ctx, row.SiteID)
		if err != nil {
			return err
		}
		for _, old := range releases {
			if old.State != releaseReady {
				continue
			}
			if err := q.DeleteAppRelease(ctx, db.DeleteAppReleaseParams{SiteID: old.SiteID, Number: old.Number}); err != nil {
				return err
			}
		}
		return nil
	})
}

// digestOnly asks for the very image that ran, even if its tag means another one by now.
func digestOnly(image, digest string) string {
	if digest == "" || strings.Contains(image, "@") {
		return image
	}
	return image + "@" + digest
}

// pickUpApp lets the job itself go on: it keeps its place before everything else that waits for this app.
func pickUpApp(ctx context.Context, d *Deps, job db.Job) (mine bool, err error) {
	kind := job.Kind
	switch kind {
	case AppCreate, AppUpdate, AppSettings, AppSource, AppActivate, appRecover:
		kind = appRecover
	case AppSetUp, AppControl, AppDelete, AppForget:
	default:
		return false, nil
	}
	args := map[string]any{}
	if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &args); err != nil {
		return true, fmt.Errorf("read the progress of the app: %w", err)
	}
	tries, _ := args["tries"].(float64)
	if tries >= maxAppTries { // perhaps it kills the worker
		return true, errors.Join(
			failPendingApp(ctx, &Run{Deps: d}, *job.SiteID, errors.New("the panel was restarted several times during this change. Start the app, or update it again")),
			failOpenReleases(ctx, d.Store.Queries, *job.SiteID))
	}
	args["tries"] = tries + 1
	sealed, err := d.Box.SealJSON(argsLabel, args)
	if err != nil {
		return true, err
	}
	return true, d.Store.RequeueJob(ctx, db.RequeueJobParams{Kind: kind, ArgsEnc: sealed, ID: job.ID})
}

const maxAppTries = 3

func init() {
	Handle(AppControl, controlApp)
	Handle(AppDelete, deleteApp)
	Handle(AppForget, forgetRelease)
	duringPurge = append(duringPurge, dropApp)
	afterRestore = append(afterRestore, func(ctx context.Context, r *Run, site db.Site) error { return followSite(ctx, r, site.ID) })
}
