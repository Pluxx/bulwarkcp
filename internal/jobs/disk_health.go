package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	diskFeature   = "diskhealth"
	diskCheckJob  = "disk.check"
	diskAlert     = "disk:" // plus the name of the disk
	diskEvery     = 24*time.Hour - 30*time.Minute
	diskTestEvery = 7*24*time.Hour - 12*time.Hour
	diskTestTime  = 3 * time.Minute // a short self-test takes about two
	diskFollowUps = 4

	settingDisksChecked = "diskhealth.checked"
	settingDisksTested  = "diskhealth.tested"
)

type diskCheckArgs struct {
	FollowUp int `json:"follow_up"` // how often this has looked for the end of a self-test; 0 is the check of the day
}

func startDiskCheck(ctx context.Context, d *Deps, a diskCheckArgs, after time.Time) error {
	waiting, err := d.Store.CountQueuedJobsOfKind(ctx, diskCheckJob)
	if err != nil || waiting > 0 {
		return err
	}
	_, err = Enqueue(ctx, d.Store.Queries, d.Box, Spec{Kind: diskCheckJob, Title: "Ask the disks about their health", Lock: diskFeature, Actor: "system", Args: a, After: after})
	if err == nil {
		Wake()
	}
	return err
}

func planDiskCheck(ctx context.Context, d *Deps, now time.Time) error {
	if !features.Enabled(ctx, d.Store, diskFeature) {
		return nil
	}
	last, err := settingTime(ctx, d.Store, settingDisksChecked)
	if err != nil || !diskWorkDue(last, now, diskEvery) {
		return err
	}
	return startDiskCheck(ctx, d, diskCheckArgs{}, time.Time{})
}

// diskWorkDue is also true when the clock was set back.
func diskWorkDue(last, now time.Time, every time.Duration) bool {
	return last.After(now) || now.Sub(last) >= every
}

func checkDisks(ctx context.Context, r *Run, a diskCheckArgs) error {
	if !features.Enabled(ctx, r.Store, diskFeature) {
		r.Result = "Not run: disk health is switched off."
		return nil
	}
	now := time.Now()
	if a.FollowUp == 0 { // before the work, so that a failure repeats tomorrow and not every hour
		if err := setSettingTime(ctx, r.Store, settingDisksChecked, now); err != nil {
			return err
		}
	}
	out, err := r.Agent.DiskHealth(ctx, ops.DiskHealthIn{})
	if err != nil {
		return err
	}
	if a.FollowUp == 0 {
		if err := testDisks(ctx, r, out.Disks, now); err != nil {
			return err
		}
	}
	known, err := storeDisks(ctx, r.Store, out.Disks, now)
	if err != nil {
		return err
	}
	problems := []error{alertDisks(ctx, r.Deps, known), systemChanged(ctx, r)}
	running := slices.ContainsFunc(out.Disks, func(d ops.DiskReport) bool { return d.Test == "running" })
	if running && a.FollowUp < diskFollowUps {
		problems = append(problems, startDiskCheck(ctx, r.Deps, diskCheckArgs{FollowUp: a.FollowUp + 1}, now.Add(diskTestTime)))
	}
	r.Result = fmt.Sprintf("%d disks", len(out.Disks))
	return errors.Join(problems...)
}

func setSettingTime(ctx context.Context, st *store.Store, key string, at time.Time) error {
	return st.SetSetting(ctx, db.SetSettingParams{Key: key, Value: strconv.FormatInt(at.Unix(), 10)})
}

// testDisks starts the self-tests of the week and notes them in the reports. A disk that is asleep or can't do it is left out.
func testDisks(ctx context.Context, r *Run, disks []ops.DiskReport, now time.Time) error {
	last, err := settingTime(ctx, r.Store, settingDisksTested)
	if err != nil || !diskWorkDue(last, now, diskTestEvery) {
		return err
	}
	for i, d := range disks {
		if d.State == "unknown" || d.Test == "running" {
			continue
		}
		if _, err := r.Agent.DiskTest(ctx, ops.DiskTestIn{Name: d.Name}); err != nil {
			if ctx.Err() != nil {
				return err
			}
			r.Printf("%s: %v", d.Name, err)
			continue
		}
		if disks[i].State != "failing" { // what failed last time counts until the new result is there
			disks[i].Test = "running"
		}
	}
	return setSettingTime(ctx, r.Store, settingDisksTested, now)
}

const (
	diskNoAnswer = "no_answer"
	diskGone     = "gone"
)

func asleep(d ops.DiskReport) bool { return d.State == "unknown" && len(d.Reasons) == 0 }

func answered(d ops.DiskReport) bool { return d.State != "" && d.State != "unknown" }

// complaints are what the disk itself said last.
func complaints(d ops.DiskReport) []string {
	return slices.DeleteFunc(slices.Clone(d.Reasons), func(r string) bool { return r == diskNoAnswer || r == diskGone })
}

// without keeps the last values of a disk that says nothing any more.
func without(last ops.DiskReport, reason string) ops.DiskReport {
	last.Reasons = append(complaints(last), reason)
	if last.State != "failing" {
		last.State = "warning"
	}
	if last.Test == "running" {
		last.Test = ""
	}
	return last
}

// nextReport is what counts after a check. fresh is false when the values are still those of before.
func nextReport(last, now ops.DiskReport) (report ops.DiskReport, fresh bool) {
	switch {
	case last.State != "" && asleep(now):
		return last, false
	case !answered(last) || answered(now):
		return now, true
	case slices.Contains(now.Reasons, diskNoAnswer) || now.Model == last.Model: // it could do more before
		return without(last, diskNoAnswer), false
	}
	return now, true // another disk, which can't say anything
}

// storeDisks replaces what is known, and returns it.
func storeDisks(ctx context.Context, st *store.Store, disks []ops.DiskReport, now time.Time) (known []ops.DiskReport, err error) {
	err = st.Tx(ctx, func(q *db.Queries) error {
		if !features.EnabledIn(ctx, q, diskFeature) { // switched off meanwhile
			return nil
		}
		rows, err := q.ListDiskHealth(ctx)
		if err != nil {
			return err
		}
		before := map[string]db.DiskHealth{}
		for _, row := range rows {
			before[row.Name] = row
		}
		for _, d := range disks {
			at := before[d.Name].CheckedAt
			report, fresh := nextReport(lastReport(before[d.Name]), d)
			if delete(before, d.Name); fresh {
				at = now.Unix()
			}
			if err := storeDisk(ctx, q, report, at); err != nil {
				return err
			}
			known = append(known, report)
		}
		for _, row := range before {
			last := lastReport(row)
			if !answered(last) || last.Removable && len(complaints(last)) == 0 {
				if err := forgetDisk(ctx, q, row.Name, now); err != nil {
					return err
				}
				continue
			}
			gone := without(last, diskGone)
			if err := storeDisk(ctx, q, gone, row.CheckedAt); err != nil {
				return err
			}
			known = append(known, gone)
		}
		return nil
	})
	return known, err
}

func lastReport(row db.DiskHealth) (d ops.DiskReport) {
	if json.Unmarshal([]byte(row.Report), &d) != nil { // as if there were none
		return ops.DiskReport{}
	}
	return d
}

func storeDisk(ctx context.Context, q *db.Queries, d ops.DiskReport, at int64) error {
	report, err := json.Marshal(d)
	if err == nil {
		err = q.SetDiskHealth(ctx, db.SetDiskHealthParams{Name: d.Name, Report: string(report), CheckedAt: at})
	}
	if err != nil {
		return fmt.Errorf("store the report of %s: %w", d.Name, err)
	}
	return nil
}

func forgetDisk(ctx context.Context, q *db.Queries, name string, now time.Time) error {
	_, err := q.ResolveAlert(ctx, db.ResolveAlertParams{ResolvedAt: now.Unix(), Key: diskAlert + name})
	return errors.Join(err, q.DeleteDiskHealth(ctx, name))
}

// diskReasons are for people, in the order of their weight.
var diskReasons = []struct{ reason, text string }{
	{diskGone, "The server doesn't see it any more."},
	{diskNoAnswer, "It didn't answer the last check."},
	{"failed", "The disk itself reports that it fails."},
	{"test_failed", "Its self-test found errors."},
	{"spare", "Its reserve for broken cells is used up."},
	{"pending", "It has sectors that it can't read any more."},
	{"media_errors", "It has lost data in some places."},
	{"reallocated", "It has replaced broken sectors."},
	{"wear", "It has reached the end of the life that its maker promises."},
	{"temperature", "It is too hot."},
}

func alertDisks(ctx context.Context, d *Deps, disks []ops.DiskReport) error {
	if !features.Enabled(ctx, d.Store, diskFeature) {
		return nil
	}
	var problems []error
	for _, disk := range disks {
		switch { // unknown says neither that it is better nor that it is worse
		case disk.State == "ok", slices.Contains(disk.Reasons, "unsupported"): // the second is another disk than the one of the alert
			problems = append(problems, ClearAlert(ctx, d, diskAlert+disk.Name))
		case answered(disk):
			problems = append(problems, RaiseAlert(ctx, d, diskProblem(disk)))
		}
	}
	return errors.Join(problems...)
}

func diskProblem(d ops.DiskReport) Alert {
	name := d.Name
	if d.Model != "" {
		name += " (" + d.Model + ")"
	}
	var texts []string
	for _, r := range diskReasons {
		if slices.Contains(d.Reasons, r.reason) {
			texts = append(texts, r.text)
		}
	}
	if len(texts) > 1 && len(complaints(d)) < len(d.Reasons) {
		texts = slices.Insert(texts, 1, "What was known before:")
	}
	// The model is part of the cause, because a new disk gets the name of the old one.
	a := Alert{Key: diskAlert + d.Name, Severity: "warning", Cause: d.Model + ":" + strings.Join(d.Reasons, ",")}
	if d.State == "failing" {
		a.Severity = "critical"
	}
	advice := "Make sure that your backups lie on another server, and plan to replace it."
	switch {
	case slices.Contains(d.Reasons, diskGone):
		a.Title = "The disk " + name + " has disappeared"
		advice = "Look at its cable and its slot. If you took it out, switch disk health off and on again, and the panel forgets it."
	case d.State == "failing":
		a.Title = "The disk " + name + " is failing"
		advice = "Back up everything to another server now, then replace it."
	case slices.Contains(d.Reasons, diskNoAnswer):
		a.Title = "The disk " + name + " doesn't answer any more"
	default:
		a.Title = "The disk " + name + " shows first problems"
		if len(d.Reasons) == 1 && d.Reasons[0] == "temperature" {
			advice = "Look at the fans and the air around the server."
		}
	}
	a.Detail = strings.Join(append(texts, advice), " ")
	return a
}

// StartDiskTest returns sql.ErrNoRows for a disk that the panel doesn't know.
func StartDiskTest(ctx context.Context, d *Deps, name string) error {
	row, err := d.Store.GetDiskHealth(ctx, name)
	if err != nil {
		return err
	}
	if _, err := d.Agent.DiskTest(ctx, ops.DiskTestIn{Name: name}); err != nil {
		return err
	}
	// The test runs in the disk now, also if the caller has gone.
	ctx = context.WithoutCancel(ctx)
	var report ops.DiskReport
	if err := json.Unmarshal([]byte(row.Report), &report); err != nil {
		return fmt.Errorf("read the report of %s: %w", name, err)
	}
	report.Test = "running"
	raw, err := json.Marshal(report)
	if err == nil {
		err = d.Store.SetDiskHealth(ctx, db.SetDiskHealthParams{Name: name, Report: string(raw), CheckedAt: row.CheckedAt})
	}
	if err != nil {
		return fmt.Errorf("note the test of %s: %w", name, err)
	}
	return startDiskCheck(ctx, d, diskCheckArgs{FollowUp: 1}, time.Now().Add(diskTestTime))
}

// forgetDisks runs when the feature is switched off. Nobody hears "solved" for an alert that was only dropped.
func forgetDisks(ctx context.Context, st *store.Store) error {
	var dropped []db.Alert
	err := st.Tx(ctx, func(q *db.Queries) (err error) {
		if dropped, err = q.ResolveDiskAlerts(ctx, time.Now().Unix()); err != nil {
			return err
		}
		for _, key := range []string{settingDisksChecked, settingDisksTested} { // switched on again, it starts anew
			if err := q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: ""}); err != nil {
				return err
			}
		}
		return q.DeleteAllDiskHealth(ctx)
	})
	if err != nil {
		return fmt.Errorf("forget the disks: %w", err)
	}
	for _, a := range dropped {
		err = errors.Join(err, publishAlert(ctx, &Deps{Store: st}, a.ID, nil, false))
	}
	return err
}

func init() {
	Handle(diskCheckJob, checkDisks)
	Every("disk health", time.Hour, func(ctx context.Context, d *Deps) error { return planDiskCheck(ctx, d, time.Now()) })
}
