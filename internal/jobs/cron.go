package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/store/db"
)

type CronArgs struct {
	SiteID int64 `json:"site_id"`
	ID     int64 `json:"id"`
	// New and Previous say what cron.apply goes back to when the server refuses the command.
	New      bool        `json:"new,omitempty"`
	Previous *db.CronJob `json:"previous,omitempty"`
}

func applyCron(ctx context.Context, r *Run, site db.Site, c db.CronJob) error {
	var command []string
	if err := json.Unmarshal([]byte(c.Command), &command); err != nil {
		return err
	}
	_, err := r.Agent.CronApply(ctx, ops.CronApplyIn{
		Site: site.Name, ID: c.ID, Schedule: c.Schedule, Command: command, TimeoutS: int(c.TimeoutS), Enabled: c.Enabled != 0,
	})
	return err
}

func applyAllCron(ctx context.Context, r *Run, site db.Site) error {
	rows, err := r.Store.ListCronJobs(ctx, site.ID)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range rows {
		errs = append(errs, applyCron(ctx, r, site, c))
	}
	return errors.Join(errs...)
}

// applyOrUndoCron goes back after a failure: a stored command that the server refuses would break every later change of the site.
func applyOrUndoCron(ctx context.Context, r *Run, site db.Site, tried db.CronJob, a CronArgs) error {
	failure := applyCron(ctx, r, site, tried)
	if failure == nil {
		return nil
	}
	clean := context.WithoutCancel(ctx)
	switch {
	case a.New:
		if err := undoNewCron(clean, r, site, tried); err != nil {
			return fmt.Errorf("%w; the new command could not be removed again: %w", failure, err)
		}
		return fmt.Errorf("the command was not added: %w", failure)
	case a.Previous != nil:
		if err := undoCronChange(clean, r, site, tried, *a.Previous); err != nil {
			return fmt.Errorf("%w; the previous command could not be brought back: %w", failure, err)
		}
		return fmt.Errorf("the change was not applied, the command stays as it was: %w", failure)
	}
	return failure
}

// undoNewCron asks the server first: if the agent's answer got lost, the command may run already.
func undoNewCron(ctx context.Context, r *Run, site db.Site, tried db.CronJob) error {
	if _, err := r.Agent.CronDelete(ctx, ops.CronDeleteIn{Site: site.Name, ID: tried.ID}); err != nil {
		return err
	}
	return r.Store.Tx(ctx, func(q *db.Queries) error {
		if newer, err := newerCron(ctx, q, tried); err != nil || newer {
			return err
		}
		return q.DeleteCronJob(ctx, db.DeleteCronJobParams{ID: tried.ID, SiteID: tried.SiteID})
	})
}

func undoCronChange(ctx context.Context, r *Run, site db.Site, tried, previous db.CronJob) error {
	newer := false
	err := r.Store.Tx(ctx, func(q *db.Queries) (err error) {
		if newer, err = newerCron(ctx, q, tried); err != nil || newer {
			return err
		}
		_, err = q.UpdateCronJob(ctx, db.UpdateCronJobParams{Name: previous.Name, Schedule: previous.Schedule, Command: previous.Command,
			TimeoutS: previous.TimeoutS, Enabled: previous.Enabled, ID: tried.ID, SiteID: tried.SiteID})
		return err
	})
	if err != nil || newer {
		return err
	}
	return applyCron(ctx, r, site, previous)
}

// unappliedCron is for a site that can't take the command, for example because it went to the trash first. Its restore would stumble over
// a stored command that the server never checked.
func unappliedCron(ctx context.Context, r *Run, a CronArgs, failure error) error {
	if errors.Is(failure, sql.ErrNoRows) {
		return failure // its commands are gone with it
	}
	if err := takeBackCron(context.WithoutCancel(ctx), r, a); err != nil {
		return fmt.Errorf("%w; the change of the command could not be taken back: %w", failure, err)
	}
	return failure
}

// newerCron is true when a newer change waits, whose own job applies or undoes it.
func newerCron(ctx context.Context, q *db.Queries, tried db.CronJob) (bool, error) {
	now, err := q.GetCronJob(ctx, db.GetCronJobParams{ID: tried.ID, SiteID: tried.SiteID})
	return now != tried, err
}

func cronChanged(ctx context.Context, r *Run, siteID int64) error {
	return events.Publish(ctx, r.Store, events.Event{Type: "site", SiteID: &siteID, Data: map[string]any{"id": siteID}})
}

func init() {
	Handle("cron.apply", func(ctx context.Context, r *Run, a CronArgs) error {
		site, err := liveSite(ctx, r, a.SiteID)
		if err != nil {
			return unappliedCron(ctx, r, a, err)
		}
		c, err := r.Store.GetCronJob(ctx, db.GetCronJobParams{ID: a.ID, SiteID: a.SiteID})
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("the command was removed meanwhile")
		}
		if err != nil {
			return err
		}
		err = applyOrUndoCron(ctx, r, site, c, a)
		return errors.Join(err, cronChanged(context.WithoutCancel(ctx), r, a.SiteID))
	})
	Handle("cron.delete", func(ctx context.Context, r *Run, a CronArgs) error {
		site, err := liveSite(ctx, r, a.SiteID)
		if err != nil {
			return err
		}
		if _, err := r.Agent.CronDelete(ctx, ops.CronDeleteIn{Site: site.Name, ID: a.ID}); err != nil {
			return err
		}
		if err := r.Store.DeleteCronJob(ctx, db.DeleteCronJobParams{ID: a.ID, SiteID: a.SiteID}); err != nil {
			return err
		}
		return cronChanged(ctx, r, a.SiteID)
	})
	Handle("cron.run", func(ctx context.Context, r *Run, a CronArgs) error {
		site, err := onlineSite(ctx, r, a.SiteID)
		if err != nil {
			return err
		}
		_, err = r.Agent.CronRun(ctx, ops.CronRunIn{Site: site.Name, ID: a.ID})
		return err
	})
}
