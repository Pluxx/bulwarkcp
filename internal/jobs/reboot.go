package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/kernel"
	"bulwarkcp/internal/panelupdate"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	rebootCheck     = "system.reboot_check"
	rebootLate      = "reboot:late"
	rebootNeeded    = "reboot:needed"
	rebootLead      = 2 * time.Minute // the check runs this long before the restart
	rebootPostpone  = 15 * time.Minute
	rebootPatience  = 3 * time.Hour
	rebootShortest  = 3 * time.Minute // a check before an earlier restart would come too late
	panelUpdateWork = "Update of BulwarkCP"
)

type rebootCheckArgs struct {
	At    int64 `json:"at"`    // the plan this check belongs to
	Until int64 `json:"until"` // no postponing beyond this
}

// ImportantWork names what runs right now and would be left half done by a restart of the server.
func ImportantWork(ctx context.Context, s *store.Store) ([]string, error) {
	return workNow(ctx, s, func(kind string) bool { return slices.Contains(worthWaiting, kind) })
}

// RunningWork also names what a site started, such as a deploy: for actions of a person, who can wait or decide otherwise.
func RunningWork(ctx context.Context, s *store.Store) ([]string, error) {
	return workNow(ctx, s, func(kind string) bool { return kind != PingKind && kind != rebootCheck })
}

func workNow(ctx context.Context, s *store.Store, counts func(kind string) bool) ([]string, error) {
	running, err := s.ListJobs(ctx, db.ListJobsParams{State: new("running")})
	if err != nil {
		return nil, fmt.Errorf("look for running work: %w", err)
	}
	var work []string
	for _, j := range running {
		if counts(j.Kind) {
			work = append(work, j.Title)
		}
	}
	update, err := panelupdate.Current()
	if err != nil {
		return nil, fmt.Errorf("look for a running update: %w", err)
	}
	if update != nil {
		work = append(work, panelUpdateWork)
	}
	return work, nil
}

// PlanReboot hands the restart to systemd. Unless forced, a job looks for important work shortly before.
func PlanReboot(ctx context.Context, d *Deps, actor string, delay time.Duration, force bool) (time.Time, error) {
	at, err := planReboot(ctx, d, actor, delay, force, rebootCheckArgs{Until: time.Now().Add(delay + rebootPatience).Unix()})
	if err != nil {
		return at, err
	}
	return at, ClearAlert(ctx, d, rebootLate)
}

func planReboot(ctx context.Context, d *Deps, actor string, delay time.Duration, force bool, check rebootCheckArgs) (time.Time, error) {
	minutes := int((delay + time.Minute - 1) / time.Minute)
	out, err := d.Agent.SystemReboot(ops.WithActor(ctx, actor), ops.SystemRebootIn{Minutes: max(minutes, 1)})
	if err != nil {
		return time.Time{}, err
	}
	at := time.Unix(out.At, 0)
	if force || delay < rebootShortest {
		return at, nil
	}
	check.At = out.At
	_, err = Enqueue(ctx, d.Store.Queries, d.Box, Spec{
		Kind: rebootCheck, Title: "Look for running work before the server restarts", Actor: actor, Args: check, After: at.Add(-rebootLead),
	})
	if err != nil { // without the check it could cut off a restore
		_, undo := d.Agent.SystemRebootCancel(ops.WithActor(context.WithoutCancel(ctx), actor), ops.SystemRebootCancelIn{})
		return time.Time{}, errors.Join(fmt.Errorf("plan the check before the restart: %w", err), undo)
	}
	Wake()
	return at, nil
}

// checkBeforeReboot cancels the restart when it can't find out what runs: a late restart is better than a restore cut in half.
func checkBeforeReboot(ctx context.Context, r *Run, a rebootCheckArgs) error {
	err := lookBeforeReboot(ctx, r, a)
	if err == nil {
		return nil
	}
	return errors.Join(err, giveUpReboot(context.WithoutCancel(ctx), r, []string{"the check itself failed"}))
}

func lookBeforeReboot(ctx context.Context, r *Run, a rebootCheckArgs) error {
	info, err := r.Agent.SystemInfo(ctx, ops.SystemInfoIn{})
	if err != nil {
		return err
	}
	if info.RebootAt != a.At {
		r.Result = "This restart was canceled or planned anew."
		return nil
	}
	work, err := ImportantWork(ctx, r.Store)
	if err != nil {
		return err
	}
	if len(work) == 0 {
		r.Result = "Nothing important is running. The server restarts now."
		return nil
	}
	if time.Now().Add(rebootPostpone).After(time.Unix(a.Until, 0)) {
		return giveUpReboot(ctx, r, work)
	}
	at, err := planReboot(ctx, r.Deps, r.Job.Actor, rebootPostpone, false, a)
	if err != nil {
		return err
	}
	r.Result = fmt.Sprintf("The restart waits until %s for: %s", at.In(clock.Zone()).Format("15:04"), strings.Join(work, ", "))
	return systemChanged(ctx, r)
}

// restartsSoon covers the minutes after the check: a backup that starts then would be cut off.
func restartsSoon(ctx context.Context, d *Deps, now time.Time) (bool, error) {
	info, err := d.Agent.SystemInfo(ctx, ops.SystemInfoIn{})
	if err != nil {
		return false, fmt.Errorf("look for a planned restart: %w", err)
	}
	return info.RebootAt != 0 && time.Unix(info.RebootAt, 0).Sub(now) < 2*rebootLead, nil
}

func giveUpReboot(ctx context.Context, r *Run, work []string) error {
	if _, err := r.Agent.SystemRebootCancel(ctx, ops.SystemRebootCancelIn{}); err != nil {
		return err
	}
	r.Result = "The restart was canceled, because of: " + strings.Join(work, ", ")
	again := r.Store.SetSetting(ctx, db.SetSettingParams{Key: settingRestartFor, Value: ""}) // the next night may work
	return errors.Join(again, systemChanged(ctx, r), RaiseAlert(ctx, r.Deps, Alert{
		Key: rebootLate, Severity: "warning", Title: "The planned restart of the server did not happen",
		Detail: "Other work kept running for hours, or the panel could not find out whether something runs. Look at the jobs, then plan the restart again under System.",
	}))
}

const (
	// SettingRestartHour is the hour, 0 to 23, in which the server may restart on its own when an update needs it. Empty: never.
	SettingRestartHour = "auto_restart_hour"
	settingRestartFor  = "auto_restart_for"
	autoRestartDelay   = 5 * time.Minute
)

// RestartHour is -1 when the server never restarts on its own.
func RestartHour(setting string) int {
	hour, err := strconv.Atoi(setting)
	if err != nil || hour < 0 || hour > 23 {
		return -1
	}
	return hour
}

// autoRestart plans one restart per new kernel: if the server still runs the old one afterwards, another restart won't help.
func autoRestart(ctx context.Context, d *Deps, now time.Time, waiting string) error {
	setting, err := d.Store.Setting(ctx, SettingRestartHour)
	if err != nil || waiting == "" || RestartHour(setting) != now.Hour() {
		return err
	}
	done, err := d.Store.Setting(ctx, settingRestartFor)
	if err != nil {
		return err
	}
	if waiting == "packages" { // says nothing about which ones, but it is gone after a restart
		waiting += " " + now.Format(time.DateOnly)
	}
	if done == waiting {
		return nil
	}
	info, err := d.Agent.SystemInfo(ctx, ops.SystemInfoIn{})
	if err != nil || info.RebootAt != 0 { // a person has planned one
		return err
	}
	if _, err := PlanReboot(ctx, d, "system", autoRestartDelay, false); err != nil {
		return err
	}
	return d.Store.SetSetting(ctx, db.SetSettingParams{Key: settingRestartFor, Value: waiting})
}

func init() {
	Handle(rebootCheck, checkBeforeReboot)
	Every("restart", 10*time.Minute, func(ctx context.Context, d *Deps) error { return autoRestart(ctx, d, clock.Now(), kernel.Waiting()) })
}

// remindOfRestart tells people that installed updates, mostly of the kernel, protect only after a restart.
func remindOfRestart(ctx context.Context, d *Deps, needed bool) error {
	if !needed {
		return ClearAlert(ctx, d, rebootNeeded)
	}
	return RaiseAlert(ctx, d, Alert{
		Key: rebootNeeded, Severity: "warning", Title: "The server has to restart to finish an update",
		Detail: "Until then, the old version keeps running with the security holes that the update closes. Plan the restart under System, for example at night.",
	})
}
