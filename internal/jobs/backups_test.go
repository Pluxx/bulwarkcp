package jobs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

const (
	oldSnapshot = "aaaaaaaabbbbbbbb"
	newSnapshot = "ccccccccdddddddd"
)

func newPlan(t *testing.T, r *Run, site db.Site) {
	t.Helper()
	target, err := r.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{
		Name: "disk", Repository: "local:main", PasswordEnc: r.Box.Seal(TargetLabel("disk", "password"), []byte("repository-password")),
	})
	if err == nil {
		err = r.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: site.ID, TargetID: target, Format: FormatSnapshots, Hour: 3, KeepDaily: 7, Enabled: 1})
	}
	if err != nil {
		t.Fatal(err)
	}
}

func snapshotAt(id string, at time.Time) ops.Snapshot {
	return ops.Snapshot{ID: id, Time: at.UTC().Format(time.RFC3339), Size: 3 << 20}
}

func openAlerts(t *testing.T, r *Run) (n int) {
	t.Helper()
	if err := r.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM alerts WHERE resolved_at = 0").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestBackupDue(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	now := at("2026-05-10 12:00")
	for _, c := range []struct {
		name    string
		hour    int64
		last    string
		enabled int64
		want    bool
	}{
		{"yesterday", 3, "2026-05-09 03:05", 1, true},
		{"done today", 3, "2026-05-10 03:05", 1, false},
		{"run by hand before the hour", 3, "2026-05-10 02:00", 1, true},
		{"later today", 15, "2026-05-09 15:05", 1, false},
		{"missed yesterday", 15, "2026-05-08 15:05", 1, true},
		{"switched off", 3, "2026-05-01 03:05", 0, false},
	} {
		if got := backupDue(db.BackupPlan{Hour: c.hour, Enabled: c.enabled, LastRunAt: at(c.last).Unix()}, now); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestScheduleBackups(t *testing.T) {
	r, _ := newRun(t)
	site, trashed := newSite(t, r, "shop"), newSite(t, r, "old")
	newPlan(t, r, site)
	plan, err := r.Store.GetBackupPlan(t.Context(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: trashed.ID, TargetID: plan.TargetID, Format: FormatSnapshots, KeepDaily: 1, Enabled: 1}); err != nil {
		t.Fatal(err)
	}
	if err := r.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "trashed", ID: trashed.ID}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for range 2 { // the second check finds nothing to do
		if err := enqueueDueBackups(t.Context(), r.Deps, now); err != nil {
			t.Fatal(err)
		}
		if n := jobCount(t, r); n != 1 {
			t.Fatalf("%d jobs", n)
		}
	}
}

func TestBackupAlert(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newDatabase(t, r, site, "shop", DatabaseActive)
	newPlan(t, r, site)
	agent.on("db.dump", dumpsTo("-1.sql.gz"))
	agent.on("backup.run", func(map[string]any) (any, error) { return nil, errors.New("connection refused") })
	run := func(ctx context.Context) error { return handlers["backup.run"](ctx, r, []byte(`{"site_id":1}`)) }
	for range 2 {
		if err := run(t.Context()); err == nil {
			t.Fatal("no error")
		}
	}
	if n := openAlerts(t, r); n != 1 {
		t.Fatalf("%d open alerts after two failures", n)
	}
	if got := agent.inputs("backup.clean", "path"); !slices.Equal(got, []any{"shop-1.sql.gz", "shop-1.sql.gz"}) {
		t.Fatalf("dumps left behind by failed backups, cleaned: %v", got)
	}

	agent.on("backup.run", func(in map[string]any) (any, error) {
		if in["keep_all"] == true || in["keep_daily"] != 7.0 || in["password"] != "repository-password" {
			t.Errorf("input: %v", in)
		}
		return ops.BackupRunOut{Snapshot: newSnapshot}, nil
	})
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newSnapshot, time.Now())}}, nil
	})
	agent.on("backup.clean", func(map[string]any) (any, error) { return nil, errors.New("read-only file system") })
	if err := run(t.Context()); err != nil {
		t.Fatalf("a failed clean-up must not fail the backup: %v", err)
	}
	plan, err := r.Store.GetBackupPlan(t.Context(), site.ID)
	if err != nil || plan.LastOkAt == 0 || openAlerts(t, r) != 0 || !strings.Contains(r.Result, "3.0 MB") || !strings.Contains(r.Result, "not verified") {
		t.Fatalf("after a good backup: %+v, %q, %v", plan, r.Result, err)
	}
}

func TestRestore(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	d := newDatabase(t, r, site, "shop", DatabaseActive)
	newPlan(t, r, site)
	if err := writeNotes(t.Context(), r, site.ID, backupNotes{Dumps: map[string]map[string]string{oldSnapshot: {dumpKey(d): "backups/shop-0.sql.gz"}}}); err != nil {
		t.Fatal(err)
	}
	taken := time.Now() // a snapshot of today: the safety snapshot keeps it
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(oldSnapshot, taken)}}, nil
	})
	agent.on("db.dump", dumpsTo("-1.sql.gz"))
	args := RestoreArgs{SiteID: site.ID, Snapshot: oldSnapshot[:8], InPlace: true, Files: true, Databases: true}
	restore := func() error { return restoreBackup(t.Context(), r, args) }

	agent.on("backup.run", func(map[string]any) (any, error) { return nil, errors.New("disk full") })
	if err := restore(); err == nil || agent.count("backup.restore") != 0 {
		t.Fatalf("restored without a safety snapshot: %v", err)
	}

	agent.on("backup.run", func(in map[string]any) (any, error) {
		if in["keep_all"] != true {
			t.Error("the safety snapshot may remove older ones")
		}
		return ops.BackupRunOut{Snapshot: newSnapshot}, nil
	})
	agent.on("db.import", func(map[string]any) (any, error) { return nil, errors.New("syntax error") })
	copied := ".restore-" + oldSnapshot[:8]
	if err := restore(); err == nil || !strings.Contains(r.Result, newSnapshot[:8]) || !strings.Contains(r.Result, copied) || slices.Contains(agent.inputs("file.delete", "path"), any(copied)) {
		t.Fatalf("after a failed restore: %v, %q", err, r.Result)
	}

	agent.on("db.import", nil)
	applies := agent.count("site.apply")
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.Result, "stayed as they are") {
		t.Errorf("%q", r.Result)
	}
	if got := agent.inputs("site.apply", "site")[applies:]; len(got) != 2 || got[0].(map[string]any)["suspended"] != true || got[1].(map[string]any)["suspended"] == true {
		t.Fatalf("the site was not offline while its files were replaced, and online afterwards: %v", got)
	}
	if got := agent.inputs("db.import", "path"); got[len(got)-1] != "app/"+copied+"/backups/shop-0.sql.gz" {
		t.Fatalf("imported: %v", got)
	}
	if !slices.Contains(agent.inputs("file.delete", "path"), any(copied)) {
		t.Fatal("the side copy stays after a successful restore")
	}

	newDatabase(t, r, site, "later", DatabaseActive)
	if err := restore(); err != nil || !strings.Contains(r.Result, "stayed as they are: later.") {
		t.Fatalf("nobody is told that a database was left out: %q %v", r.Result, err)
	}

	// A copy somebody unpacked on purpose is not this job's to delete.
	deleted := agent.count("file.delete")
	args.InPlace = false
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if got := RestoredFolder(db.Job{Kind: "backup.restore", State: "done", FinishedAt: time.Now().Unix(), Result: r.Result}, time.Now()); got != copied {
		t.Fatalf("no link to the folder: %q from %q", got, r.Result)
	}
	args.InPlace = true
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if n := agent.count("file.delete"); n != deleted {
		t.Fatal("a copy that somebody wanted was deleted")
	}
}

func TestRestoredCopyIsRemoved(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newPlan(t, r, site)
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(oldSnapshot, time.Now())}}, nil
	})
	agent.on("backup.restore", func(map[string]any) (any, error) { return nil, errors.New("disk full") })
	args := RestoreArgs{SiteID: site.ID, Snapshot: oldSnapshot}
	if err := restoreBackup(t.Context(), r, args); err == nil || !strings.Contains(r.Result, "incomplete") {
		t.Fatalf("%v, %q", err, r.Result)
	}
	left := cleanupArgs(t, r.Deps) // half a copy goes away, too
	folder := ".restore-" + oldSnapshot[:8]
	if !slices.Equal(left.Folders, []string{folder}) {
		t.Fatalf("%+v", left)
	}

	if err := cleanupSite(t.Context(), r, left); err != nil || agent.count("file.delete") != 0 {
		t.Fatalf("removed a copy that was unpacked again: %v", err)
	}
	notes := backupNotes{Copies: map[string]int64{oldSnapshot: time.Now().Add(-copyLife).Unix()}}
	if err := writeNotes(t.Context(), r, site.ID, notes); err != nil {
		t.Fatal(err)
	}
	if err := cleanupSite(t.Context(), r, left); err != nil || !slices.Contains(agent.inputs("file.delete", "path"), any(folder)) {
		t.Fatalf("still there after a week: %v", err)
	}
	agent.on("file.delete", func(map[string]any) (any, error) { return nil, proto.Errorf("not_found", "gone") })
	if err := cleanupSite(t.Context(), r, left); err != nil {
		t.Fatalf("already deleted: %v", err)
	}
}

func TestRestoredFolder(t *testing.T) {
	now := time.Now()
	copied := db.Job{Kind: "backup.restore", State: "done", FinishedAt: now.Unix(), Result: "Unpacked into .restore-aaaaaaaa."}
	for name, c := range map[string]struct {
		change func(*db.Job)
		want   string
	}{
		"copy":         {func(*db.Job) {}, ".restore-aaaaaaaa"},
		"live":         {func(j *db.Job) { j.Result = "The state before the restore is in snapshot aaaaaaaa." }, ""},
		"failed":       {func(j *db.Job) { j.State = "failed" }, ""},
		"after a week": {func(j *db.Job) { j.FinishedAt = now.Add(-copyLife).Unix() }, ""},
		"other work":   {func(j *db.Job) { j.Kind = "backup.run" }, ""},
		"other name":   {func(j *db.Job) { j.Result = ".restore-aaaaaaaab" }, ""},
	} {
		j := copied
		if c.change(&j); RestoredFolder(j, now) != c.want {
			t.Errorf("%s: %q", name, RestoredFolder(j, now))
		}
	}
}
