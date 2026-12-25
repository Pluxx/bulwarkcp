package jobs

import (
	"context"
	"encoding/json"
	"errors"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/store/db"
)

type CronArgs struct {
	SiteID int64 `json:"site_id"`
	ID     int64 `json:"id"`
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

func cronChanged(ctx context.Context, r *Run, siteID int64) error {
	return events.Publish(ctx, r.Store, events.Event{Type: "site", SiteID: &siteID, Data: map[string]any{"id": siteID}})
}

func init() {
	Handle("cron.apply", func(ctx context.Context, r *Run, a CronArgs) error {
		site, err := liveSite(ctx, r, a.SiteID)
		if err != nil {
			return err
		}
		c, err := r.Store.GetCronJob(ctx, db.GetCronJobParams{ID: a.ID, SiteID: a.SiteID})
		if err != nil {
			return err
		}
		if err := applyCron(ctx, r, site, c); err != nil {
			return err
		}
		return cronChanged(ctx, r, a.SiteID)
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
