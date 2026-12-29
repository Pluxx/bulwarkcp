package jobs

import (
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

func TestKeptZipsSurviveRetention(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	disk := newTarget(t, r, "disk", "local:main")
	planBoth(t, r, site, FormatZip, "", disk, newTarget(t, r, "drive", "gdrive:x"))
	var storage zipStorage
	storage.serve(agent)
	add := func(name, sum string, days int) {
		err := r.Store.AddBackupFile(t.Context(), db.AddBackupFileParams{
			SiteID: site.ID, TargetID: disk.ID, Name: name, Sha256: strings.Repeat(sum, 64), Size: 1 << 20, CreatedAt: time.Now().AddDate(0, 0, -days).Unix(),
		})
		if err != nil {
			t.Fatal(err)
		}
		storage.files["local:main"][name] = 1 << 20
	}
	add("shop-20261201T000000Z.zip", "1", 20)
	add("shop-20261101T000000Z.zip", "2", 40)
	if err := handlers["backup.keep"](t.Context(), r, []byte(`{"site_id":1,"backup":"`+strings.Repeat("2", 64)+`","keep":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := handlers["backup.run"](t.Context(), r, []byte(`{"site_id":1}`)); err != nil {
		t.Fatal(err)
	}
	if got := agent.inputs("backup.zip_delete", "names"); len(got) != 1 || !slices.Equal(got[0].([]any), []any{"shop-20261201T000000Z.zip"}) {
		t.Fatalf("removed: %v", got)
	}
}

func TestKeepingASnapshotMovesWhatIsKnownAboutIt(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	disk := newTarget(t, r, "disk", "local:main")
	planBoth(t, r, site, FormatSnapshots, "", disk, newTarget(t, r, "drive", "gdrive:x"))
	old, next := strings.Repeat("a", 64), strings.Repeat("b", 64)
	if err := writeNotes(t.Context(), r, site.ID, backupNotes{Dumps: map[string]map[string]string{old: {"mariadb/shop": "backups/x.sql"}}, Places: map[string]int64{old: disk.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Store.SetBackupNote(t.Context(), db.SetBackupNoteParams{SiteID: site.ID, TargetID: disk.ID, BackupID: old, Note: "before the update"}); err != nil {
		t.Fatal(err)
	}
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{{ID: old, Time: "2026-12-01T03:00:00Z"}}}, nil
	})
	agent.on("backup.keep", func(map[string]any) (any, error) { return ops.BackupKeepOut{Snapshot: next}, nil })
	if err := keepBackup(t.Context(), r, KeepArgs{SiteID: site.ID, Backup: old, Keep: true}); err != nil {
		t.Fatal(err)
	}
	marks, err := backupMarks(t.Context(), r.Store.Queries, site.ID, disk.ID)
	if err != nil || marks[next].Note != "before the update" || marks[next].Keep != 1 || marks[old].BackupID != "" {
		t.Fatalf("%+v, %v", marks, err)
	}
	notes, err := readNotes(t.Context(), r.Store, site.ID)
	if err != nil || notes.Dumps[next] == nil || notes.Places[next] != disk.ID || notes.Dumps[old] != nil {
		t.Fatalf("%+v, %v", notes, err)
	}
}

func TestMarksOfBackupsThatAreGoneAreDeleted(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "shop")
	disk := newTarget(t, r, "disk", "local:main")
	for _, id := range []string{"here", "gone"} {
		if err := r.Store.SetBackupNote(t.Context(), db.SetBackupNoteParams{SiteID: site.ID, TargetID: disk.ID, BackupID: id, Note: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	source := &backupSource{run: r, site: site, plan: db.BackupPlan{TargetID: disk.ID}}
	if err := source.tidyNotes(t.Context(), map[string]bool{"here": true}); err != nil {
		t.Fatal(err)
	}
	marks, err := backupMarks(t.Context(), r.Store.Queries, site.ID, disk.ID)
	if err != nil || len(marks) != 1 || marks["here"].Note != "x" {
		t.Fatalf("%+v, %v", marks, err)
	}
}

func TestExpiredTrashIsAskedForEverySiteAndGoesOn(t *testing.T) {
	r, agent := newRun(t)
	newSite(t, r, "gone")
	newSite(t, r, "shop")
	agent.on("file.trash_drop", func(in map[string]any) (any, error) {
		if in["site"] == "gone" {
			return nil, proto.Errorf("failed", "no permission")
		}
		return ops.FileTrashDropOut{Removed: 2}, nil
	})
	err := expireTrash(t.Context(), r, struct{}{})
	if err == nil || !strings.Contains(err.Error(), "gone") || r.Result != "2 old entries deleted" {
		t.Fatalf("%v, %q", err, r.Result)
	}
	before := agent.inputs("file.trash_drop", "before")
	if len(before) != 2 || before[0].(float64) > float64(time.Now().AddDate(0, 0, -trashFileDays).Unix())+5 {
		t.Fatalf("before: %v", before)
	}
}
