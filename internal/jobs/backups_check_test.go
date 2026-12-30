package jobs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

func TestNextCheck(t *testing.T) {
	at := func(day, hour int) time.Time { return time.Date(2026, 5, day, hour, 0, 0, 0, time.Local) }
	for _, c := range []struct {
		now  time.Time
		days int64
		want time.Time
	}{
		{at(20, 14), 1, at(21, 4)}, // never in the middle of the day
		{at(20, 2), 1, at(20, 4)},
		{at(20, 4), 7, at(27, 4)},
	} {
		if got := NextCheck(c.now, c.days); !got.Equal(c.want) {
			t.Errorf("%v, %d days: %v", c.now, c.days, got)
		}
	}
}

func theTarget(t *testing.T, r *Run) db.BackupTarget {
	t.Helper()
	list, err := r.Store.ListBackupTargets(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	return list[0]
}

func TestScheduleChecks(t *testing.T) {
	r, _ := newRun(t)
	newPlan(t, r, newSite(t, r, "shop"))
	now := time.Now()
	enqueue := func(want int) {
		t.Helper()
		if err := enqueueDueChecks(t.Context(), r.Deps, now); err != nil {
			t.Fatal(err)
		}
		if n := jobCount(t, r); n != want {
			t.Fatalf("%d jobs, not %d", n, want)
		}
	}
	enqueue(0) // off by default
	if _, err := r.Store.SetTargetCheckDays(t.Context(), db.SetTargetCheckDaysParams{CheckDays: 7, CheckNextAt: NextCheck(now, 1).Unix(), ID: theTarget(t, r).ID}); err != nil {
		t.Fatal(err)
	}
	enqueue(0) // not before the night
	now = now.AddDate(0, 0, 1)
	enqueue(1)
	enqueue(1) // the first still waits
	list, err := r.Store.ListJobs(t.Context(), db.ListJobsParams{State: new("queued")})
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if _, err := r.Store.CancelQueuedJob(t.Context(), db.CancelQueuedJobParams{ID: list[0].ID}); err != nil {
		t.Fatal(err)
	}
	enqueue(1) // a person canceled it, so it doesn't come back
	now = now.AddDate(0, 0, 7)
	enqueue(2)
}

func TestCheckBackups(t *testing.T) {
	r, agent := newRun(t)
	site, empty := newSite(t, r, "shop"), newSite(t, r, "new")
	d := newDatabase(t, r, site, "shop", DatabaseActive)
	newPlan(t, r, site)
	target := theTarget(t, r)
	if err := r.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: empty.ID, TargetID: target.ID, Format: FormatSnapshots, KeepDaily: 1, Enabled: 1}); err != nil {
		t.Fatal(err)
	}
	if err := writeNotes(t.Context(), r, site.ID, backupNotes{Dumps: map[string]map[string]string{newSnapshot: {dumpKey(d): "backups/shop-1.sql.gz"}}, Places: map[string]int64{newSnapshot: target.ID}}); err != nil {
		t.Fatal(err)
	}
	stored := []ops.Snapshot{snapshotAt(oldSnapshot, time.Now().Add(-time.Hour)), snapshotAt(newSnapshot, time.Now())}
	agent.on("backup.list", func(in map[string]any) (any, error) {
		if in["site"] == "new" {
			return ops.BackupListOut{Snapshots: []ops.Snapshot{}}, nil
		}
		return ops.BackupListOut{Snapshots: stored}, nil
	})
	agent.on("backup.trial", func(map[string]any) (any, error) { return ops.BackupTrialOut{Files: 2, Bytes: 5 << 20}, nil })
	run := func(ctx context.Context) error { return checkBackups(ctx, r, backupCheckArgs{target.ID}) }

	if err := run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := agent.inputs("backup.trial", "snapshot"); !slices.Equal(got, []any{newSnapshot}) { // the site without a backup is no fault yet
		t.Fatalf("tried: %v", got)
	}
	if got := agent.inputs("backup.trial", "dumps")[0].([]any); !slices.Equal(got, []any{"backups/shop-1.sql.gz"}) {
		t.Fatalf("dumps: %v", got)
	}
	if now := theTarget(t, r); now.CheckOkAt < now.CheckRunAt || now.CheckPart != 1 || !strings.Contains(r.Result, "5.0 MB") {
		t.Fatalf("after a good check: %+v, %q", now, r.Result)
	}

	// A damaged repository doesn't keep the sites from being tried, and its part is read again.
	agent.on("backup.check", func(map[string]any) (any, error) { return nil, errors.New("pack is damaged") })
	stored = nil
	err := run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "pack is damaged") || !strings.Contains(err.Error(), "site shop: the target has no snapshot") {
		t.Fatalf("faults: %v", err)
	}
	if got := agent.inputs("backup.check", "part"); !slices.Equal(got, []any{1.0, 2.0}) || theTarget(t, r).CheckPart != 1 || openAlerts(t, r) != 1 {
		t.Fatalf("parts %v, %d alerts", got, openAlerts(t, r))
	}
	if now := theTarget(t, r); now.CheckRunAt <= now.CheckOkAt { // also within the same second
		t.Fatalf("a failed check looks like a good one: %+v", now)
	}

	// The end of the worker is no fault of the backups.
	if err := ClearAlert(t.Context(), r.Deps, checkAlertKey(target.ID)); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	agent.on("backup.check", func(map[string]any) (any, error) { stop(); return nil, errors.New("canceled") })
	if err := run(ctx); err == nil || openAlerts(t, r) != 0 || theTarget(t, r).CheckNextAt != NextCheck(time.Now(), 1).Unix() {
		t.Fatalf("after an interruption: %v, %d alerts", err, openAlerts(t, r))
	}

	stored = []ops.Snapshot{snapshotAt(newSnapshot, time.Now())}
	agent.on("backup.check", nil)
	if err := run(t.Context()); err != nil || openAlerts(t, r) != 0 {
		t.Fatalf("%v, %d alerts", err, openAlerts(t, r))
	}
}

func TestCheckLoadsDumps(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	d := newDatabase(t, r, site, "shop", DatabaseActive)
	newPlan(t, r, site)
	target := theTarget(t, r)
	if err := writeNotes(t.Context(), r, site.ID, backupNotes{Dumps: map[string]map[string]string{newSnapshot: {dumpKey(d): "backups/shop-1.sql.gz"}}, Places: map[string]int64{newSnapshot: target.ID}}); err != nil {
		t.Fatal(err)
	}
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newSnapshot, time.Now())}}, nil
	})
	agent.on("backup.trial", func(map[string]any) (any, error) { return ops.BackupTrialOut{Files: 1, Bytes: 1}, nil })
	run := func() error { return checkBackups(t.Context(), r, backupCheckArgs{target.ID}) }
	if err := run(); err != nil || len(agent.inputs("backup.load", "file")) != 0 {
		t.Fatalf("loaded without being asked: %v", err)
	}
	passed := theTarget(t, r).CheckOkAt
	if _, err := r.Store.SetTargetCheckDays(t.Context(), db.SetTargetCheckDaysParams{CheckLoad: 1, ID: target.ID}); err != nil {
		t.Fatal(err)
	}
	agent.on("backup.load", func(map[string]any) (any, error) { return ops.BackupLoadOut{Skipped: "no room"}, nil })
	if err := run(); err != nil || openAlerts(t, r) != 0 || theTarget(t, r).CheckOkAt != passed {
		t.Fatalf("no room is neither a fault nor a pass: %v", err)
	}
	agent.on("backup.load", func(map[string]any) (any, error) { return nil, errors.New("syntax error") })
	if err := run(); err == nil || !strings.Contains(err.Error(), "load the dump of shop: ") || openAlerts(t, r) != 1 {
		t.Fatalf("a dump that doesn't load: %v", err)
	}
	agent.on("backup.load", func(map[string]any) (any, error) { return ops.BackupLoadOut{}, nil })
	if err := run(); err != nil || openAlerts(t, r) != 0 || agent.inputs("backup.load", "engine")[0] != d.Engine {
		t.Fatalf("a good dump: %v", err)
	}
}

// One site must not hide the others, whatever it puts in its backup.
func TestCheckRunsOutOfTime(t *testing.T) {
	r, agent := newRun(t)
	slow, other := newSite(t, r, "aslow"), newSite(t, r, "other")
	newPlan(t, r, slow)
	target := theTarget(t, r)
	if err := r.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: other.ID, TargetID: target.ID, Format: FormatSnapshots, KeepDaily: 1, Enabled: 1}); err != nil {
		t.Fatal(err)
	}
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newSnapshot, time.Now())}}, nil
	})
	agent.on("backup.trial", func(map[string]any) (any, error) {
		time.Sleep(150 * time.Millisecond) // longer than the check has
		return ops.BackupTrialOut{Files: 1, Bytes: 1}, nil
	})
	stored(t, r, slow, target.ID)
	stored(t, r, other, target.ID)
	defer func(old time.Duration) { checkTime = old }(checkTime)
	checkTime = 100 * time.Millisecond
	if err := RaiseAlert(t.Context(), r.Deps, Alert{Key: checkAlertKey(target.ID), Severity: "critical", Title: "of an earlier check"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := checkBackups(t.Context(), r, backupCheckArgs{target.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if got := agent.inputs("backup.trial", "site"); !slices.Equal(got, []any{"aslow", "other"}) {
		t.Errorf("the second check didn't begin with the other site: %v", got)
	}
	if now := theTarget(t, r); now.CheckOkAt != 0 || openAlerts(t, r) != 1 || !strings.Contains(r.Result, "could not be checked: 2") {
		t.Errorf("half a check counts as passed: %+v, %d alerts, %q", now, openAlerts(t, r), r.Result)
	}
}

func TestUnsureCheck(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newDatabase(t, r, site, "shop", DatabaseActive)
	newPlan(t, r, site)
	target := theTarget(t, r)
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newSnapshot, time.Now())}}, nil
	})
	run := func(name string) {
		t.Helper()
		if err := checkBackups(t.Context(), r, backupCheckArgs{target.ID}); err != nil || theTarget(t, r).CheckOkAt != 0 || openAlerts(t, r) != 0 {
			t.Errorf("%s: %v, %d alerts", name, err, openAlerts(t, r))
		}
	}
	if err := writeNotes(t.Context(), r, site.ID, backupNotes{Places: map[string]int64{oldSnapshot: target.ID}}); err != nil {
		t.Fatal(err)
	}
	run("no notes about the dumps")
	stored(t, r, site, target.ID)
	agent.on("backup.trial", func(map[string]any) (any, error) {
		return nil, errors.New("Fatal: repository is already locked by PID 7")
	})
	run("locked by another server")
}

// stored notes a snapshot of the site at the target.
func stored(t *testing.T, r *Run, site db.Site, target int64) {
	t.Helper()
	notes := backupNotes{Dumps: map[string]map[string]string{newSnapshot: {}}, Places: map[string]int64{newSnapshot: target}}
	if err := writeNotes(t.Context(), r, site.ID, notes); err != nil {
		t.Fatal(err)
	}
}

func TestCheckBeforeFirstBackup(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newPlan(t, r, site)
	target := theTarget(t, r)
	if err := r.Store.SetBackupOk(t.Context(), db.SetBackupOkParams{LastOkAt: 1, SiteID: site.ID}); err != nil { // at the target it had before
		t.Fatal(err)
	}
	stored(t, r, site, target.ID+1)
	err := checkBackups(t.Context(), r, backupCheckArgs{target.ID})
	if err != nil || openAlerts(t, r) != 0 || theTarget(t, r).CheckOkAt != 0 || len(agent.inputs("backup.check", "part")) != 0 {
		t.Errorf("%v, %d alerts, %q", err, openAlerts(t, r), r.Result)
	}

	stored(t, r, site, target.ID) // and then its plan was switched off: what is there still counts
	if err := r.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: site.ID, TargetID: target.ID, Format: FormatSnapshots, KeepDaily: 1}); err != nil {
		t.Fatal(err)
	}
	if err := checkBackups(t.Context(), r, backupCheckArgs{target.ID}); err != nil || len(agent.inputs("backup.check", "part")) != 1 {
		t.Errorf("without a plan: %v, %q", err, r.Result)
	}
}

func TestCheckOfSlowRepository(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newPlan(t, r, site)
	target := theTarget(t, r)
	stored(t, r, site, target.ID)
	defer func(old time.Duration) { repositoryTime = old }(repositoryTime)
	repositoryTime = 50 * time.Millisecond
	agent.on("backup.check", func(map[string]any) (any, error) {
		time.Sleep(100 * time.Millisecond)
		return nil, errors.New("canceled")
	})
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newSnapshot, time.Now())}}, nil
	})
	agent.on("backup.trial", func(map[string]any) (any, error) { return ops.BackupTrialOut{}, nil })
	err := checkBackups(t.Context(), r, backupCheckArgs{target.ID})
	if !strings.HasPrefix(r.Result, "The repository was not checked to its end") || !strings.Contains(r.Result, "in full: 1,") { // an empty site counts, too
		t.Errorf("result: %q", r.Result)
	}
	if now := theTarget(t, r); err != nil || openAlerts(t, r) != 0 || now.CheckOkAt != 0 || now.CheckPart != 0 || len(agent.inputs("backup.trial", "site")) != 1 {
		t.Errorf("%v, %d alerts, %+v", err, openAlerts(t, r), now)
	}
}

func TestCheckWhileThingsVanish(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newPlan(t, r, site)
	target := theTarget(t, r)
	stored(t, r, site, target.ID)
	agent.on("backup.list", func(map[string]any) (any, error) {
		if err := r.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "trashed", ID: site.ID}); err != nil {
			t.Error(err)
		}
		return nil, errors.New("there is no site named shop")
	})
	if err := checkBackups(t.Context(), r, backupCheckArgs{target.ID}); err != nil || openAlerts(t, r) != 0 {
		t.Errorf("site in the trash: %v, %d alerts", err, openAlerts(t, r))
	}

	agent.on("backup.check", func(map[string]any) (any, error) {
		if _, err := r.Store.DeleteBackupTarget(t.Context(), target.ID); err != nil {
			t.Error(err)
		}
		return nil, errors.New("connection lost")
	})
	if err := checkBackups(t.Context(), r, backupCheckArgs{target.ID}); err == nil || openAlerts(t, r) != 0 {
		t.Errorf("target removed: %v, %d alerts", err, openAlerts(t, r))
	}
}

func TestSitesOfTargetsTakeTurns(t *testing.T) {
	r, _ := newRun(t)
	one, two := newSite(t, r, "one"), newSite(t, r, "two")
	newPlan(t, r, one)
	first := theTarget(t, r)
	second, err := r.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{Name: "second", Repository: "local:second", PasswordEnc: first.PasswordEnc, EnvEnc: first.EnvEnc, CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, site := range []db.Site{one, two} {
		if err := r.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: site.ID, TargetID: first.ID, SecondTargetID: &second, Format: FormatSnapshots, KeepDaily: 1, Enabled: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Store.SetBackupTried(t.Context(), db.SetBackupTriedParams{TargetID: first.ID, At: 5, SiteID: one.ID}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{first.ID: "two", second: "one"} { // the attempt at one target says nothing about the other
		rows, err := r.Store.ListSitesOfTarget(t.Context(), id)
		longestWaitFirst(rows, id)
		if err != nil || len(rows) != 2 || rows[0].Site.Name != want {
			t.Errorf("target %d begins with %v, %v", id, rows, err)
		}
	}
}
