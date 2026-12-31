package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/store/db"
)

// The change of these jobs is stored before they run. Without them, the panel shows something else than what the server does.
var (
	// These always go on to the end, or a site stays half made or half deleted, keys of a removed pack stay stored,
	// or the server restarts in the middle of a restore. A restart is canceled itself, by the owner.
	unstoppable = []string{"site.create", "site.apply", "site.trash", "site.restore", "site.purge", "site.suspend", "site.resume", "site.ssh_keys", "panel.apply", vpnApply, packRemove, AppControl, AppDelete, appRecover, rebootCheck}
	// These go back when they are canceled, but only once they run.
	stoppableOnceRunning = []string{"nginx.protocols", AppCreate, AppSetUp}
	// These take back what was stored for them if they are canceled before they run. It happens when it is their turn,
	// so that the work before them is done.
	wayBack = map[string]handler{
		"cron.apply":  decoded(takeBackCron),
		"stack.apply": decoded(takeBackStack),
		"stack.delete": decoded(func(ctx context.Context, r *Run, a StackArgs) error {
			return SetStackState(ctx, r.Deps, a.StackID, StackFailed, "It was not deleted. Save its settings to go on with it, or delete it again.")
		}),
		"database.create": decoded(takeBackDatabase),
		workspaceKind: decoded(func(ctx context.Context, r *Run, a WorkspaceArgs) error {
			_, err := r.Store.SetWorkspaceState(ctx, db.SetWorkspaceStateParams{State: WorkspaceFailed, LastError: "The job was canceled. Delete the workspace to start over.", ID: a.ID})
			return errors.Join(err, PublishCoding(ctx, r.Deps))
		}),
		"site.clone": decoded(takeBackClone),
		"site.app": decoded(func(ctx context.Context, r *Run, a AppArgs) error {
			return restoreConfig(ctx, r, a.SiteID, a.Applied, a.Previous)
		}),
		"site.wordpress": decoded(func(ctx context.Context, r *Run, a WordPressArgs) error {
			return restoreConfig(ctx, r, a.SiteID, a.Applied, a.Previous)
		}),
	}
)

// MayCancel reports whether the job can be canceled without leaving panel and server apart.
func MayCancel(j db.Job) bool {
	return !slices.Contains(unstoppable, j.Kind) && (j.State != "queued" || !slices.Contains(stoppableOnceRunning, j.Kind))
}

// Cancel stops a job that MayCancel allows. Call Wake after the commit.
func Cancel(ctx context.Context, q *db.Queries, j db.Job) error {
	if wayBack[j.Kind] == nil {
		n, err := q.CancelQueuedJob(ctx, db.CancelQueuedJobParams{FinishedAt: time.Now().Unix(), ID: j.ID})
		if err != nil || n > 0 {
			return err
		}
	}
	return q.RequestJobCancel(ctx, j.ID)
}

func cancelAll(ctx context.Context, q *db.Queries, list []db.Job) error {
	for _, j := range list {
		if !MayCancel(j) {
			continue
		}
		if err := Cancel(ctx, q, j); err != nil {
			return fmt.Errorf("cancel job %d: %w", j.ID, err)
		}
	}
	return nil
}

// CancelAppJobs ends the jobs of these kinds that wait for an app or work on it. It returns how many others there are.
func CancelAppJobs(ctx context.Context, q *db.Queries, app db.App, kinds ...string) (others int64, err error) {
	open, err := q.OpenJobsOfSite(ctx, &app.SiteID)
	if err != nil {
		return 0, err
	}
	open = slices.DeleteFunc(open, func(j db.Job) bool { return !slices.Contains(kinds, j.Kind) })
	if err := cancelAll(ctx, q, open); err != nil {
		return 0, err
	}
	n, err := q.CountStackJobs(ctx, &app.StackID)
	for _, j := range open {
		if j.State == "running" { // it goes back first
			n--
		}
	}
	return n, err
}

// CancelJobsOfSite leaves the removal of leftovers alone, which would never come again.
func CancelJobsOfSite(ctx context.Context, q *db.Queries, siteID int64) error {
	open, err := q.OpenJobsOfSite(ctx, &siteID)
	if err != nil {
		return err
	}
	return cancelAll(ctx, q, slices.DeleteFunc(open, func(j db.Job) bool { return j.Kind == "site.cleanup" }))
}

// takeBack runs in place of a job that was canceled before it started. The end of the worker doesn't stop it halfway.
func (r *Run) takeBack(ctx context.Context) error {
	fn := wayBack[r.Job.Kind]
	if fn == nil {
		return nil
	}
	raw, err := r.Box.Open(argsLabel, r.Job.ArgsEnc)
	if err == nil {
		err = fn(context.WithoutCancel(ctx), r, raw)
	}
	if err != nil {
		return fmt.Errorf("the job was canceled, but its change could not be taken back: %w", err)
	}
	return nil
}

// takeBackStack: the server still has the version from before.
func takeBackStack(ctx context.Context, r *Run, a StackArgs) error {
	p := a.Previous
	if p == nil {
		return SetStackState(ctx, r.Deps, a.StackID, StackFailed, "This was canceled before it started. Save the settings to start it.")
	}
	if err := storeStackAlone(ctx, r.Deps, *p); err != nil {
		return err
	}
	return publishStack(ctx, r.Deps, p.ID, p.State)
}

func takeBackClone(ctx context.Context, r *Run, a CloneArgs) error {
	for _, c := range a.Databases {
		d, err := r.Store.GetDatabase(ctx, c.To)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err == nil && d.State == DatabaseCreating {
			err = setDatabaseState(ctx, r, d, DatabaseFailed)
		}
		if err != nil {
			return err
		}
	}
	failSite(ctx, r.Deps, a.SiteID, errors.New("the copy was canceled before it started. Delete this site and make a new copy"))
	return nil
}

// takeBackDatabase leaves the name free again. The server knows nothing of a pending database.
func takeBackDatabase(ctx context.Context, r *Run, a DatabaseArgs) error {
	d, err := r.Store.GetDatabase(ctx, a.DatabaseID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || d.State != DatabasePending {
		return err
	}
	return deleteDatabaseRow(ctx, r, d)
}

func takeBackCron(ctx context.Context, r *Run, a CronArgs) error {
	if passed, err := passOnCron(ctx, r, a); err != nil || passed {
		return err
	}
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil {
		return err
	}
	stored, err := r.Store.GetCronJob(ctx, db.GetCronJobParams{ID: a.ID, SiteID: a.SiteID})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case a.New && site.State == "trashed": // the server has none of its commands
		err = r.Store.Tx(ctx, func(q *db.Queries) error {
			return RemoveCron(ctx, q, r.Box, db.DeleteCronJobParams{ID: a.ID, SiteID: a.SiteID})
		})
	case a.New:
		err = undoNewCron(ctx, r, site, stored)
	case a.Previous != nil && site.State == "trashed":
		err = r.Store.Tx(ctx, func(q *db.Queries) error { return ChangeCron(ctx, q, r.Box, asBefore(*a.Previous)) })
	case a.Previous != nil:
		err = undoCronChange(ctx, r, site, stored, *a.Previous)
	}
	return errors.Join(err, cronChanged(ctx, r, a.SiteID))
}

// passOnCron is for a command that was changed again meanwhile: the later job goes back to what this one would have.
func passOnCron(ctx context.Context, r *Run, a CronArgs) (passed bool, err error) {
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		later, err := q.QueuedAfter(ctx, db.QueuedAfterParams{Kind: r.Job.Kind, LockKey: r.Job.LockKey, ID: r.Job.ID})
		if err != nil {
			return err
		}
		for _, j := range later {
			var next CronArgs
			if err := r.Box.OpenJSON(argsLabel, j.ArgsEnc, &next); err != nil {
				return err
			}
			if next.ID != a.ID {
				continue
			}
			next.New, next.Previous, passed = a.New, a.Previous, true
			sealed, err := r.Box.SealJSON(argsLabel, next)
			if err != nil {
				return err
			}
			return q.SetJobArgs(ctx, db.SetJobArgsParams{ArgsEnc: sealed, ID: j.ID})
		}
		return nil
	})
	return passed, err
}
