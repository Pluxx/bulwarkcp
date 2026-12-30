package jobs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const (
	testToken = `{"access_token":"access-1","token_type":"Bearer","refresh_token":"refresh-1","expiry":"2026-12-25T10:00:00Z"}`
	nextToken = `{"access_token":"access-2","token_type":"Bearer","refresh_token":"refresh-2","expiry":"2026-12-25T11:00:00Z"}`
	zipPhrase = "a long password"
)

func newTarget(t *testing.T, r *Run, name, repository string) db.BackupTarget {
	t.Helper()
	in := db.CreateBackupTargetParams{Name: name, Repository: repository, PasswordEnc: r.Box.Seal(TargetLabel(name, "password"), []byte(name+"-password"))}
	if IsCloud(repository) {
		sealed, err := r.Box.SealJSON(TargetLabel(name, "cloud"), ops.CloudAccount{ClientID: "id", ClientSecret: "client-secret", Token: testToken})
		if err != nil {
			t.Fatal(err)
		}
		in.CloudEnc = sealed
	}
	id, err := r.Store.CreateBackupTarget(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	return targetOf(t, r, id)
}

func targetOf(t *testing.T, r *Run, id int64) db.BackupTarget {
	t.Helper()
	target, err := r.Store.GetBackupTarget(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func planOf(t *testing.T, r *Run, site db.Site) db.BackupPlan {
	t.Helper()
	plan, err := r.Store.GetBackupPlan(t.Context(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func planBoth(t *testing.T, r *Run, site db.Site, format, password string, first, second db.BackupTarget) {
	t.Helper()
	in := db.SetBackupPlanParams{SiteID: site.ID, TargetID: first.ID, SecondTargetID: &second.ID, Format: format, KeepDaily: 1, Enabled: 1}
	if password != "" {
		in.ZipPasswordEnc = r.Box.Seal(ZipPasswordLabel(site.ID), []byte(password))
	}
	if err := errors.Join(r.Store.SetBackupPlan(t.Context(), in), features.Set(t.Context(), r.Store, "cloud", true)); err != nil {
		t.Fatal(err)
	}
}

func alertKeys(t *testing.T, r *Run) (keys []string) {
	t.Helper()
	rows, err := r.Store.ListAlerts(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range rows {
		keys = append(keys, a.Key)
	}
	slices.Sort(keys)
	return keys
}

// newer is a backup with an ID that names the repository, so that each place has its own.
func newer(repository string) string {
	return strings.Repeat(map[string]string{"local:main": "c", "gdrive:x": "d"}[repository], 16)
}

func TestTwoBackupsAreIndependent(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newDatabase(t, r, site, "shop", DatabaseActive)
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x"))
	agent.on("db.dump", dumpsTo("-1.sql.gz"))
	agent.on("backup.list", func(in map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newer(in["repository"].(string)), time.Now())}}, nil
	})
	broken := map[string]bool{}
	agent.on("backup.run", func(in map[string]any) (any, error) {
		repository := in["repository"].(string)
		if broken[repository] {
			return nil, errors.New("unreachable")
		}
		if in["password"] == "" || (in["cloud"] != nil) != (repository == "gdrive:x") {
			t.Errorf("%s: input %v", repository, in)
		}
		return ops.BackupRunOut{Snapshot: newer(repository), Stored: 5}, nil
	})
	run := func() error { return handlers["backup.run"](t.Context(), r, []byte(`{"site_id":1}`)) }
	for _, c := range []struct {
		name            string
		broken          []string
		alerts          []string
		firstOk, second bool
	}{
		{"first fails", []string{"local:main"}, []string{"backup:1"}, false, true},
		{"second fails", []string{"gdrive:x"}, []string{"backup-second:1"}, true, false},
		{"both fail", []string{"local:main", "gdrive:x"}, []string{"backup-second:1", "backup:1"}, false, false},
		{"both work", nil, nil, true, true},
	} {
		clear(broken)
		for _, b := range c.broken {
			broken[b] = true
		}
		if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE backup_plans SET last_ok_at = 0, second_ok_at = 0"); err != nil {
			t.Fatal(err)
		}
		dumps := agent.count("db.dump")
		if err := run(); (err == nil) != (len(c.broken) == 0) {
			t.Errorf("%s: %v", c.name, err)
		}
		plan := planOf(t, r, site)
		if (plan.LastOkAt > 0) != c.firstOk || (plan.SecondOkAt > 0) != c.second || !slices.Equal(alertKeys(t, r), c.alerts) {
			t.Errorf("%s: %+v, alerts %v", c.name, plan, alertKeys(t, r))
		}
		if n := agent.count("db.dump") - dumps; n != 1 {
			t.Errorf("%s: %d dumps", c.name, n)
		}
	}
	plan := planOf(t, r, site)
	notes, err := readNotes(t.Context(), r.Store, site.ID)
	if err != nil || plan.StoredBytes != 5 || plan.SecondStoredBytes != 5 || len(notes.Dumps) != 2 {
		t.Errorf("%+v, %v, %v", plan, notes, err)
	}

	agent.on("db.dump", func(map[string]any) (any, error) { return nil, errors.New("no space") })
	runs := agent.count("backup.run")
	if err := run(); err == nil || agent.count("backup.run") != runs || !slices.Equal(alertKeys(t, r), []string{"backup:1"}) {
		t.Errorf("without a dump: %v, alerts %v", err, alertKeys(t, r))
	}
}

func TestRestoreTellsWhatACustomerMayTake(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	user := customerWith(t, r, "k@example.com", site)
	_, err := r.Store.DB.ExecContext(t.Context(), "UPDATE sites SET disk_bytes = ?", 40<<20)
	if err = errors.Join(err, r.Store.SetCustomer(t.Context(), db.SetCustomerParams{UserID: user.ID, MaxSites: 9, DiskMb: 100, MemoryMb: 64, CpuPercent: 5})); err != nil {
		t.Fatal(err)
	}
	site.DiskBytes = 40 << 20
	agent.on("site.disk", func(map[string]any) (any, error) { return map[string]any{"bytes": 40 << 20}, nil })
	var most any
	keep := func(in map[string]any) (any, error) { most = in["max_bytes"]; return map[string]any{}, nil }
	agent.on("backup.restore", keep)
	agent.on("backup.zip_restore", keep)
	place := &BackupPlace{Target: newTarget(t, r, "disk", "local:main"), Password: zipPhrase}
	snapshot := SavedBackup{ID: strings.Repeat("a", 64)}
	zip := SavedBackup{ID: snapshot.ID, Zip: &db.BackupFile{Name: "shop-20261225T100000Z.zip", Size: 1, Sha256: snapshot.ID}}
	for name, c := range map[string]struct {
		backup           SavedBackup
		inPlace, passing bool
		want             float64
	}{
		"a copy": {snapshot, false, false, 60 << 20}, "for the dumps": {snapshot, false, true, 100 << 20},
		"in place": {snapshot, true, false, 60 << 20}, "a ZIP": {zip, false, false, 60 << 20},
	} {
		if err := restoreFiles(t.Context(), r, site, place, c.backup, c.inPlace, c.passing, ""); err != nil || most != c.want {
			t.Errorf("%s: %v, %v", name, most, err)
		}
	}

	// After a move, the stored size is that of the full site, but its folder is still empty.
	agent.on("site.disk", func(map[string]any) (any, error) { return map[string]any{"bytes": 0}, nil })
	if err := restoreFiles(t.Context(), r, site, place, snapshot, true, false, ""); err != nil || most != float64(100<<20) {
		t.Errorf("into an empty site: %v, %v", most, err)
	}
}

func TestSnapshotsOfADeletedSiteStayHidden(t *testing.T) {
	r, _ := newRun(t)
	site, now := newSite(t, r, "shop"), time.Now()
	site.CreatedAt = now.Unix()
	list := func() []ops.Snapshot {
		return []ops.Snapshot{snapshotAt("new", now.Add(time.Hour)), snapshotAt("old", now.Add(-time.Hour)), {ID: "odd", Time: "yesterday"}}
	}
	if got, err := ownSnapshots(t.Context(), r.Store.Queries, site, list()); err != nil || len(got) != 3 {
		t.Error("a name that was never used here, as after a move to a new server:", got, err)
	}
	if err := r.Store.RetireName(t.Context(), site.Name); err != nil {
		t.Fatal(err)
	}
	if got, err := ownSnapshots(t.Context(), r.Store.Queries, site, list()); err != nil || len(got) != 1 || got[0].ID != "new" {
		t.Error(got, err)
	}
}

func TestRestoreFromTheSecondPlace(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x"))
	agent.on("backup.list", func(in map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newer(in["repository"].(string)), time.Now())}}, nil
	})
	agent.on("backup.run", func(in map[string]any) (any, error) { return ops.BackupRunOut{Snapshot: newSnapshot}, nil })
	args := RestoreArgs{SiteID: site.ID, Place: SecondPlace, Snapshot: newer("gdrive:x"), InPlace: true, Files: true}
	if err := restoreBackup(t.Context(), r, args); err != nil {
		t.Fatal(err)
	}
	if got := agent.inputs("backup.run", "repository"); !slices.Equal(got, []any{"local:main"}) {
		t.Errorf("safety snapshot: %v", got)
	}
	if got := agent.inputs("backup.restore", "repository"); !slices.Equal(got, []any{"gdrive:x"}) {
		t.Errorf("restored from %v", got)
	}
	args.Place = ""
	if err := restoreBackup(t.Context(), r, args); err == nil {
		t.Error("the first place has no such snapshot")
	}
}

func TestSignInIsKeptFresh(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	drive := newTarget(t, r, "drive", "gdrive:x")
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), drive)
	open := func() *BackupPlace {
		_, p, err := OpenBackup(t.Context(), r.Store.Queries, r.Box, site.ID, SecondPlace)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	list := func(p *BackupPlace) error {
		_, err := p.List(t.Context(), r.Deps, site, FormatSnapshots)
		return err
	}
	agent.on("backup.list", func(map[string]any) (any, error) { return ops.BackupListOut{Token: nextToken}, nil })
	late := open()
	if err := list(open()); err != nil || open().Cloud[0].Token != nextToken {
		t.Fatalf("the new token is lost: %v", err)
	}
	if strings.Contains(string(targetOf(t, r, drive.ID).CloudEnc), "refresh-2") {
		t.Fatal("the token is not sealed")
	}
	agent.on("backup.list", func(map[string]any) (any, error) {
		return ops.BackupListOut{Token: strings.ReplaceAll(nextToken, "-2", "-3")}, nil
	})
	if err := list(late); err != nil || open().Cloud[0].Token != nextToken || late.Cloud[0].Token != nextToken {
		t.Fatalf("a late job replaced a newer token: %v", err)
	}

	agent.on("backup.list", func(map[string]any) (any, error) { return nil, proto.Errorf("sign_in", "connect again") })
	if err := list(open()); ops.ErrorCode(err) != "sign_in" || targetOf(t, r, drive.ID).SignedOut != 1 || !slices.Equal(alertKeys(t, r), []string{signInAlertKey(drive.ID)}) {
		t.Fatalf("an ended sign-in: %v, %v", err, alertKeys(t, r))
	}
	rows, err := r.Store.ListAlerts(t.Context(), 1)
	if err != nil || rows[0].SiteID != nil || strings.Contains(rows[0].Title+rows[0].Detail, "drive\"") {
		t.Fatalf("%+v, %v", rows, err)
	}
	agent.on("backup.list", nil)
	if err := list(open()); err != nil || targetOf(t, r, drive.ID).SignedOut != 0 || len(alertKeys(t, r)) != 0 {
		t.Fatalf("it works again: %v, %v", err, alertKeys(t, r))
	}
}

func TestOldSignInDoesNotEndTheNewOne(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	drive := newTarget(t, r, "drive", "onedrive:x")
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), drive)
	agent.on("backup.list", func(map[string]any) (any, error) {
		sealed, err := r.Box.SealJSON(TargetLabel("drive", "cloud"), ops.CloudAccount{ClientID: "id", Token: nextToken})
		if err == nil { // somebody signs in while the old token is refused
			_, err = r.Store.SetCloudAccount(context.Background(), db.SetCloudAccountParams{CloudEnc: sealed, ID: drive.ID})
		}
		return nil, errors.Join(err, proto.Errorf("sign_in", "connect again"))
	})
	_, p, err := OpenBackup(t.Context(), r.Store.Queries, r.Box, site.ID, SecondPlace)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.List(t.Context(), r.Deps, site, FormatSnapshots); err == nil || targetOf(t, r, drive.ID).SignedOut != 0 || openAlerts(t, r) != 0 {
		t.Fatalf("%v, %+v", err, targetOf(t, r, drive.ID))
	}
}

// zipStorage plays the agent with ZIP files at both places.
type zipStorage struct {
	files map[string]map[string]int64 // repository -> name -> size
	next  int
}

func (z *zipStorage) serve(agent *opsAgent) {
	z.files = map[string]map[string]int64{"local:main": {}, "gdrive:x": {}}
	names := func(raw any) (out []string) {
		for _, n := range raw.([]any) {
			out = append(out, n.(string))
		}
		return out
	}
	agent.on("backup.zip", func(map[string]any) (any, error) {
		z.next++
		id := string(rune('a' + z.next))
		return ops.BackupZipOut{Name: "shop-2026122" + string(rune('0'+z.next)) + "T100000Z.zip", Size: 1 << 20, Sha256: strings.Repeat(id, 64)}, nil
	})
	agent.on("backup.zip_store", func(in map[string]any) (any, error) {
		z.files[in["repository"].(string)][in["name"].(string)] = 1 << 20
		return ops.BackupZipStoreOut{}, nil
	})
	agent.on("backup.zip_delete", func(in map[string]any) (any, error) {
		for _, n := range names(in["names"]) {
			delete(z.files[in["repository"].(string)], n)
		}
		return ops.BackupZipDeleteOut{}, nil
	})
	agent.on("backup.zip_list", func(in map[string]any) (any, error) {
		out := ops.BackupZipListOut{Files: []ops.StoredFile{{Name: "shop-20200101T000000Z.zip", Size: 9}}} // not made by this panel
		for _, n := range slices.Sorted(maps.Keys(z.files[in["repository"].(string)])) {
			out.Files = append(out.Files, ops.StoredFile{Name: n, Size: 1 << 20})
		}
		return out, nil
	})
}

func TestZipGoesToBothPlaces(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	d := newDatabase(t, r, site, "shop", DatabaseActive)
	disk, drive := newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x")
	planBoth(t, r, site, FormatZip, zipPhrase, disk, drive)
	agent.on("db.dump", dumpsTo("-1.sql.gz"))
	var storage zipStorage
	storage.serve(agent)
	run := func() error { r.Result = ""; return handlers["backup.run"](t.Context(), r, []byte(`{"site_id":1}`)) }
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if agent.count("backup.zip") != 1 || agent.count("backup.zip_store") != 2 || agent.count("backup.zip_drop") != 1 || agent.count("backup.run")+agent.count("backup.list") != 0 {
		t.Fatalf("packed %d, stored %d, dropped %d", agent.count("backup.zip"), agent.count("backup.zip_store"), agent.count("backup.zip_drop"))
	}
	if got := agent.inputs("backup.zip", "password"); got[0] != zipPhrase || !strings.Contains(r.Result, "encrypted. Second backup: ZIP") || strings.Contains(r.Result, zipPhrase) {
		t.Fatalf("%v, %q", got, r.Result)
	}

	planBoth(t, r, site, FormatZip, "", disk, drive) // the password is removed; the old file keeps its own
	if err := run(); err != nil || !strings.Contains(r.Result, "without a password") {
		t.Fatal(err, r.Result)
	}
	_, p, err := OpenBackup(t.Context(), r.Store.Queries, r.Box, site.ID, SecondPlace)
	if err != nil {
		t.Fatal(err)
	}
	list, err := p.List(t.Context(), r.Deps, site, FormatZip)
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v, %v", list, err)
	}
	for _, b := range list {
		want := ""
		if b.ID == strings.Repeat("b", 64) {
			want = zipPhrase
		}
		if got, err := FilePassword(r.Box, *b.Zip); err != nil || got != want {
			t.Errorf("%.8s: password %q, %v", b.ID, got, err)
		}
	}

	args := RestoreArgs{SiteID: site.ID, Place: SecondPlace, Snapshot: strings.Repeat("b", 64), InPlace: true, Files: true, Databases: true}
	if err := restoreBackup(t.Context(), r, args); err != nil {
		t.Fatal(err)
	}
	if got := agent.inputs("backup.zip_restore", "in_place"); !slices.Equal(got, []any{nil, true}) && !slices.Equal(got, []any{false, true}) {
		t.Errorf("restored: %v", got)
	}
	if got := agent.inputs("backup.zip_restore", "password"); !slices.Equal(got, []any{zipPhrase, zipPhrase}) {
		t.Errorf("passwords: %v", got)
	}
	if got := agent.inputs("db.import", "path"); !slices.Equal(got, []any{"app/.restore-bbbbbbbb/backups/shop-1.sql.gz"}) || d.Name != "shop" {
		t.Errorf("imported: %v", got)
	}
	if len(storage.files["local:main"]) != 3 || len(storage.files["gdrive:x"]) != 2 {
		t.Errorf("the safety copy belongs to the first place only: %v", storage.files)
	}
}

func TestOldZipsAreRemoved(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	disk := newTarget(t, r, "disk", "local:main")
	planBoth(t, r, site, FormatZip, "", disk, newTarget(t, r, "drive", "gdrive:x"))
	var storage zipStorage
	storage.serve(agent)
	add := func(name, sum string, age time.Duration) {
		err := r.Store.AddBackupFile(t.Context(), db.AddBackupFileParams{SiteID: site.ID, TargetID: disk.ID, Name: name, Sha256: strings.Repeat(sum, 64), Size: 1 << 20, CreatedAt: time.Now().Add(-age).Unix()})
		if err != nil {
			t.Fatal(err)
		}
		storage.files["local:main"][name] = 1 << 20
	}
	add("shop-20261201T000000Z.zip", "1", 20*24*time.Hour)
	storage.files["local:main"]["shop-20250101T000000Z.zip"] = 5 // not made by this panel

	agent.on("backup.zip_store", func(map[string]any) (any, error) { return nil, errors.New("disk full") })
	if err := handlers["backup.run"](t.Context(), r, []byte(`{"site_id":1}`)); err == nil || agent.count("backup.zip_delete") != 0 {
		t.Fatalf("an old file was removed although the new one failed: %v", err)
	}
	storage.serve(agent)
	storage.files["local:main"]["shop-20250101T000000Z.zip"] = 5
	if err := handlers["backup.run"](t.Context(), r, []byte(`{"site_id":1}`)); err != nil {
		t.Fatal(err)
	}
	if got := agent.inputs("backup.zip_delete", "names"); len(got) != 1 || !slices.Equal(got[0].([]any), []any{"shop-20261201T000000Z.zip"}) {
		t.Fatalf("removed: %v", got)
	}
	files, err := r.Store.ListBackupFiles(t.Context(), db.ListBackupFilesParams{SiteID: site.ID, TargetID: disk.ID})
	if err != nil || len(files) != 1 {
		t.Fatalf("%+v, %v", files, err)
	}
}

func TestOutdatedFiles(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.Local)
	var files []db.BackupFile
	for day := range 100 { // two a day, the newest first
		at := now.AddDate(0, 0, -day)
		files = append(files, db.BackupFile{ID: int64(day)*2 + 1, CreatedAt: at.Unix()}, db.BackupFile{ID: int64(day)*2 + 2, CreatedAt: at.Add(-6 * time.Hour).Unix()})
	}
	kept := func(p db.BackupPlan) (days []string) {
		gone := outdatedFiles(files, p)
		for _, f := range files {
			if !slices.ContainsFunc(gone, func(g db.BackupFile) bool { return g.ID == f.ID }) {
				days = append(days, time.Unix(f.CreatedAt, 0).Format("01-02T15"))
			}
		}
		return days
	}
	recent := []string{"12-25T12", "12-25T06", "12-24T12", "12-24T06"}
	for name, c := range map[string]struct {
		plan db.BackupPlan
		want []string
	}{
		"daily":   {db.BackupPlan{KeepDaily: 4}, append(slices.Clone(recent), "12-23T12", "12-22T12")},
		"weekly":  {db.BackupPlan{KeepDaily: 1, KeepWeekly: 3}, append(slices.Clone(recent), "12-20T12", "12-13T12")},
		"monthly": {db.BackupPlan{KeepDaily: 1, KeepMonthly: 3}, append(slices.Clone(recent), "11-30T12", "10-31T12")},
		"nothing": {db.BackupPlan{}, recent},
	} {
		if got := kept(c.plan); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
	if outdatedFiles(files[:1], db.BackupPlan{}) != nil || outdatedFiles(nil, db.BackupPlan{}) != nil {
		t.Error("the newest file is never removed")
	}
}

func TestFeatureIsNeededForCloud(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x"))
	if err := switchFeature(t.Context(), r, FeatureArgs{Name: "cloud"}); !errors.Is(err, ErrCloudInUse) || !features.Enabled(t.Context(), r.Store, "cloud") {
		t.Fatalf("switched off while a plan needs it: %v", err)
	}
	if err := features.Set(t.Context(), r.Store, "cloud", false); err != nil {
		t.Fatal(err)
	}
	agent.on("backup.run", func(map[string]any) (any, error) { return ops.BackupRunOut{Snapshot: newSnapshot}, nil })
	if err := handlers["backup.run"](t.Context(), r, []byte(`{"site_id":1}`)); !errors.Is(err, ErrCloudOff) || agent.count("backup.run") != 1 {
		t.Fatalf("%d backups with the feature off, %v", agent.count("backup.run"), err)
	}
	for repository, want := range map[string][2]bool{
		"local:x": {false, false}, "s3:https://s3.test/b": {false, true}, "b2:b": {false, true}, "rest:https://b.test/": {false, false}, "onedrive:x": {true, true},
	} {
		if got := [2]bool{NeedsCloud(repository, FormatSnapshots), NeedsCloud(repository, FormatZip)}; got != want {
			t.Errorf("%s: %v", repository, got)
		}
	}
}

// A customer reads the log of an update, which must not name where backups go.
func TestBackupBeforeAnUpdateIsQuiet(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x"))
	broken := map[string]bool{"local:main": true}
	agent.on("backup.run", func(in map[string]any) (any, error) {
		if broken[in["repository"].(string)] {
			return nil, errors.New("repository secret-place is broken")
		}
		return ops.BackupRunOut{Snapshot: newSnapshot}, nil
	})
	if err := backUpFirst(t.Context(), r, site); err != nil || !slices.Equal(alertKeys(t, r), []string{"backup:1"}) {
		t.Fatalf("one of two backups is enough: %v, %v", err, alertKeys(t, r))
	}
	broken["gdrive:x"] = true
	err := backUpFirst(t.Context(), r, site)
	if err == nil || strings.Contains(err.Error()+strings.Join(r.lines, " "), "secret-place") {
		t.Fatalf("%v, %v", err, r.lines)
	}
}

func TestBackupBeforeChangesOnlyWhenWanted(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x"))
	agent.on("backup.run", func(map[string]any) (any, error) { return nil, errors.New("broken") })
	rollBack := func() error {
		return handlers["site.rollback"](t.Context(), r, fmt.Appendf(nil, `{"site_id":%d,"release":"20260101000000"}`, site.ID))
	}
	if err := rollBack(); err != nil || len(agent.inputs("site.rollback", "name")) != 1 || len(agent.inputs("backup.run", "repository")) != 0 {
		t.Fatalf("switched off: %v", err)
	}
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingBackUpFirst, Value: "1"}); err != nil {
		t.Fatal(err)
	}
	if err := rollBack(); err == nil || len(agent.inputs("site.rollback", "name")) != 1 {
		t.Fatalf("the backup failed, but the site changed: %v", err)
	}
}

func TestStoppedBeforeTheSecondBackup(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x"))
	ctx, stop := context.WithCancel(t.Context())
	agent.on("backup.run", func(map[string]any) (any, error) {
		return ops.BackupRunOut{Snapshot: newer("local:main"), Stored: 5}, nil
	})
	agent.on("backup.list", func(map[string]any) (any, error) {
		stop() // the first backup is saved, the second has not begun
		return ops.BackupListOut{}, nil
	})
	err := handlers["backup.run"](ctx, r, []byte(`{"site_id":1}`))
	if err == nil || agent.count("backup.run") != 1 || planOf(t, r, site).LastOkAt == 0 || len(alertKeys(t, r)) == 0 {
		t.Errorf("%v, alerts %v", err, alertKeys(t, r))
	}
}

func TestSafetySnapshotGoesWhereTheBackupIs(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	planBoth(t, r, site, FormatSnapshots, "", newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x"))
	agent.on("backup.list", func(in map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newer(in["repository"].(string)), time.Now())}}, nil
	})
	broken := []string{"local:main"}
	agent.on("backup.run", func(in map[string]any) (any, error) {
		if slices.Contains(broken, in["repository"].(string)) {
			return nil, errors.New("unreachable")
		}
		if in["keep_all"] != true {
			t.Error("it may push out the backup to restore")
		}
		return ops.BackupRunOut{Snapshot: newSnapshot, Stored: 7}, nil
	})
	restore := func(place string) error {
		repository := map[string]string{FirstPlace: "local:main", SecondPlace: "gdrive:x"}[place]
		return restoreBackup(t.Context(), r, RestoreArgs{SiteID: site.ID, Place: place, Snapshot: newer(repository), InPlace: true, Files: true})
	}
	if err := restore(FirstPlace); err == nil || agent.count("backup.restore") != 0 || agent.count("backup.run") != 1 {
		t.Fatalf("restored without a way back, or the snapshot is where nobody looks: %v", err)
	}
	if err := restore(SecondPlace); err != nil || !strings.Contains(r.Result, "of the second backup") || planOf(t, r, site).SecondStoredBytes != 7 {
		t.Fatalf("%v, %q", err, r.Result)
	}
	restored := agent.count("backup.restore")
	broken = append(broken, "gdrive:x")
	if err := restore(SecondPlace); err == nil || agent.count("backup.restore") != restored {
		t.Fatalf("restored without a way back: %v", err)
	}
}

func TestNotesOfATargetThatLeftThePlan(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	disk, drive := newTarget(t, r, "disk", "local:main"), newTarget(t, r, "drive", "gdrive:x")
	planBoth(t, r, site, FormatSnapshots, "", disk, drive)
	agent.on("backup.list", func(in map[string]any) (any, error) {
		return ops.BackupListOut{Snapshots: []ops.Snapshot{snapshotAt(newer(in["repository"].(string)), time.Now())}}, nil
	})
	agent.on("backup.run", func(in map[string]any) (any, error) {
		return ops.BackupRunOut{Snapshot: newer(in["repository"].(string))}, nil
	})
	backUp := func(want ...string) {
		t.Helper()
		if err := handlers["backup.run"](t.Context(), r, []byte(`{"site_id":1}`)); err != nil {
			t.Fatal(err)
		}
		notes, err := readNotes(t.Context(), r.Store, site.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.Sorted(maps.Keys(notes.Dumps)); !slices.Equal(got, want) || len(notes.Places) != len(want) {
			t.Fatalf("notes about %v, want %v", got, want)
		}
	}
	main, away := newer("local:main"), newer("gdrive:x")
	backUp(main, away)
	in := db.SetBackupPlanParams{SiteID: site.ID, TargetID: disk.ID, Format: FormatSnapshots, KeepDaily: 1, Enabled: 1}
	if err := r.Store.SetBackupPlan(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	backUp(main, away)
	if _, err := r.Store.DeleteBackupTarget(t.Context(), drive.ID); err != nil {
		t.Fatal(err)
	}
	backUp(main)
}
