package jobs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

const (
	cronAlertPrefix = "cron:"
	// cronCalm is how long no run may fail before the alert closes: a command that fails now and then must not send a message each time.
	cronCalm = time.Hour
	// maxCronAlerts is for each site. Its customer writes the commands, but the messages go to the administrators.
	maxCronAlerts = 5
)

// cronFailed is when a command was last seen failing, by its ID. Only the watch uses it, one run at a time.
var cronFailed = map[int64]time.Time{}

// CronKey is the key of the alert about a scheduled command, one for a series of failed runs.
func CronKey(id int64) string { return fmt.Sprintf("%s%d", cronAlertPrefix, id) }

// watchCron notices failed runs. It clears the alert when the runs are good again for a while, and when the command is gone or switched off.
func watchCron(ctx context.Context, d *Deps, now time.Time) error {
	rows, err := d.Store.WatchedCron(ctx)
	if err != nil {
		return err
	}
	open, err := d.Store.OpenAlertsBelow(ctx, cronAlertPrefix)
	if err != nil {
		return err
	}
	alerted, watched, ofSite := map[string]bool{}, map[string]bool{}, map[int64]int{}
	for _, a := range open {
		alerted[a.Key] = true
		if a.SiteID != nil {
			ofSite[*a.SiteID]++
		}
	}
	commands, byID := []ops.CronRef{}, map[int64]db.WatchedCronRow{}
	for _, c := range rows {
		watched[strings.TrimPrefix(CronKey(c.ID), cronAlertPrefix)] = true
		byID[c.ID] = c
		commands = append(commands, ops.CronRef{Site: c.Site, ID: c.ID, History: alerted[CronKey(c.ID)]})
	}
	if err := clearStaleAlerts(ctx, d, cronAlertPrefix, func(name string) bool { return watched[name] }); err != nil {
		return err
	}
	if len(commands) == 0 {
		return nil
	}
	res, err := d.Agent.CronStates(ops.WithActor(ctx, "system"), ops.CronStatesIn{Commands: commands})
	if err != nil {
		return fmt.Errorf("state of the scheduled commands: %w", err)
	}
	for _, state := range res.States {
		c, ok := byID[state.ID]
		switch {
		case !ok || state.Result == "":
		case state.Result == "success":
			if alerted[CronKey(c.ID)] && now.Sub(cronFailed[c.ID]) >= cronCalm {
				delete(cronFailed, c.ID)
				err = ClearAlert(ctx, d, CronKey(c.ID))
			}
		default:
			cronFailed[c.ID] = now
			if alerted[CronKey(c.ID)] || ofSite[c.SiteID] >= maxCronAlerts {
				continue
			}
			ofSite[c.SiteID]++
			err = RaiseAlert(ctx, d, cronAlert(c, state))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func cronAlert(c db.WatchedCronRow, state ops.CronState) Alert {
	how := fmt.Sprintf("It ended with exit code %d.", state.ExitCode)
	if state.Result == "timeout" {
		how = "It ran longer than its time limit."
	}
	return Alert{
		Key: CronKey(c.ID), Severity: "warning", SiteID: &c.SiteID,
		Title:  "The scheduled command “" + clip(plainAnswer(c.Name, ""), 60) + "” of " + c.Site + " fails",
		Detail: how + " Its output is in the logs of the site. This alert closes when it runs well again.",
	}
}

func init() {
	Every("scheduled commands", 2*time.Minute, func(ctx context.Context, d *Deps) error { return watchCron(ctx, d, time.Now()) })
}
