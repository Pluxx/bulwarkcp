package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/store/db"
)

// The change of these jobs is stored before they run. Without them, the panel shows something else than what the server does.
var (
	// These always go on to the end, or a site stays half made or half deleted, or keys of a removed pack stay stored.
	unstoppable = []string{"site.create", "site.apply", "site.trash", "site.restore", "site.purge", "site.suspend", "site.resume", "site.ssh_keys", "panel.apply", packRemove}
	// These go back when they are canceled, but only once they run.
	stoppableOnceRunning = []string{"nginx.protocols"}
	// These take back what was stored for them if they are canceled before they run. It happens when it is their turn,
	// so that the work before them is done.
	wayBack = map[string]handler{
		"cron.apply":  goBack(takeBackCron),
		"stack.apply": goBack(takeBackStack),
		"stack.delete": goBack(func(ctx context.Context, r *Run, a StackArgs) error {
			return SetStackState(ctx, r.Deps, a.StackID, StackFailed, "It was not deleted. Save its settings to go on with it, or delete it again.")
		}),
		"database.create": goBack(takeBackDatabase),
		"site.clone":      goBack(takeBackClone),
		"site.app": goBack(func(ctx context.Context, r *Run, a AppArgs) error {
			return restoreConfig(ctx, r, a.SiteID, a.Applied, a.Previous)
		}),
		"site.wordpress": goBack(func(ctx context.Context, r *Run, a WordPressArgs) error {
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

// CancelJobsOfSite leaves the removal of leftovers alone, which would never come again.
func CancelJobsOfSite(ctx context.Context, q *db.Queries, siteID int64) error {
	open, err := q.OpenJobsOfSite(ctx, &siteID)
	if err != nil {
		return err
	}
	return cancelAll(ctx, q, slices.DeleteFunc(open, func(j db.Job) bool { return j.Kind == "site.cleanup" }))
}

func goBack[T any](fn func(ctx context.Context, r *Run, args T) error) handler {
	return func(ctx context.Context, r *Run, raw []byte) error {
		var args T
		if err := json.Unmarshal(raw, &args); err != nil {
			return fmt.Errorf("job arguments: %w", err)
		}
		return fn(ctx, r, args)
	}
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
	err := r.Store.SetStackSpec(ctx, db.SetStackSpecParams{
		Recipe: p.Recipe, Compose: p.Compose, FieldsEnc: p.FieldsEnc, EnvEnc: p.EnvEnc, Limits: p.Limits, Ports: p.Ports, State: p.State, LastError: p.LastError, ID: p.ID,
	})
	if err != nil {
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
		err = r.Store.DeleteCronJob(ctx, db.DeleteCronJobParams{ID: a.ID, SiteID: a.SiteID})
	case a.New:
		err = undoNewCron(ctx, r, site, stored)
	case a.Previous != nil && site.State == "trashed":
		p := a.Previous
		_, err = r.Store.UpdateCronJob(ctx, db.UpdateCronJobParams{Name: p.Name, Schedule: p.Schedule, Command: p.Command, TimeoutS: p.TimeoutS, Enabled: p.Enabled, ID: a.ID, SiteID: a.SiteID})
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
