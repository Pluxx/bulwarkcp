package jobs

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/cloudauth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const driveToken = `{"access_token":"old","refresh_token":"r","token_type":"Bearer","expiry":"2030-01-01T00:00:00Z"}`

// fakeDrive plays the agent for a drive with these folders, and for a site with the files in there.
type fakeDrive struct {
	folders       map[string][]ops.DriveEntry
	there         map[string]string // target to the path it really has
	many          bool              // too many to list
	fetched, made []string
	deleted       []string
	before        func(path string) error // of each fetch
	cut           string                  // the folder with too many entries
	twice         map[string]int
}

func newFakeDrive(agent *opsAgent) *fakeDrive {
	f := &fakeDrive{folders: map[string][]ops.DriveEntry{}, there: map[string]string{}}
	agent.on("drive.list", func(in map[string]any) (any, error) {
		entries, ok := f.folders[in["path"].(string)]
		if !ok {
			return nil, proto.Errorf("not_found", "no such folder")
		}
		return ops.DriveListOut{Entries: entries, Truncated: f.cut == in["path"], Twice: f.twice[in["path"].(string)]}, nil
	})
	agent.on("drive.fetch", func(in map[string]any) (any, error) {
		if f.before != nil {
			if err := f.before(in["path"].(string)); err != nil {
				return nil, err
			}
		}
		f.fetched = append(f.fetched, in["target"].(string))
		return ops.DriveFetchOut{Size: 4, Token: strings.Replace(driveToken, "old", "new", 1)}, nil
	})
	agent.on("file.read", func(in map[string]any) (any, error) {
		if real, ok := f.there[in["path"].(string)]; ok {
			return ops.FileReadOut{Path: real}, nil
		}
		return nil, proto.Errorf("not_found", "no such file")
	})
	agent.on("file.list", func(in map[string]any) (any, error) {
		out := ops.FileListOut{Truncated: f.many}
		for name := range f.there {
			if path.Dir(name) == in["path"] && !f.many {
				out.Entries = append(out.Entries, ops.FileEntry{Name: path.Base(name)})
			}
		}
		return out, nil
	})
	agent.on("drive.mkdir", func(in map[string]any) (any, error) {
		f.made = append(f.made, in["path"].(string))
		return map[string]any{}, nil
	})
	agent.on("drive.drop", func(in map[string]any) (any, error) {
		f.deleted = append(f.deleted, in["target"].(string))
		return map[string]any{}, nil
	})
	return f
}

type driveTest struct {
	r     *Run
	agent *opsAgent
	drive *fakeDrive
	args  DriveCopyArgs
}

// newDriveTest has a developer with a drive and access to the site "shop".
func newDriveTest(t *testing.T) *driveTest {
	t.Helper()
	free := freeForFetch
	t.Cleanup(func() { freeForFetch = free })
	freeForFetch = func() (int64, error) { return 1 << 20, nil }
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	execSQL(t, r.Deps, "INSERT INTO users (id, email, name, role, password_hash, created_at) VALUES (1, 'd@example.com', 'd', 'developer', 'x', 1)")
	execSQL(t, r.Deps, "INSERT INTO site_grants (user_id, site_id) VALUES (1, ?)", site.ID)
	if err := features.Set(t.Context(), r.Store, DrivesFeature, true); err != nil {
		t.Fatal(err)
	}
	id := addDrive(t, r, 1, "Mine", "account", time.Now())
	r.Job.ID = enqueued(t, r, Spec{Kind: DriveCopyKind, Args: DriveCopyArgs{}})
	execSQL(t, r.Deps, "UPDATE jobs SET state = 'running' WHERE id = ?", r.Job.ID)
	return &driveTest{r, agent, newFakeDrive(agent), DriveCopyArgs{DriveID: id, UserID: 1, SiteID: site.ID, Place: "shop", Folder: "up"}}
}

func addDrive(t *testing.T, r *Run, userID int64, name, account string, used time.Time) int64 {
	t.Helper()
	sealed, err := r.Box.SealJSON(DriveLabel(userID, name), ops.CloudAccount{ClientID: "55-a", ClientSecret: "s", Drive: account, Token: driveToken})
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.Store.CreateDrive(t.Context(), db.CreateDriveParams{UserID: userID, Name: name, Kind: "gdrive", AccountEnc: sealed, CreatedAt: 1, UsedAt: used.Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (d *driveTest) copy(t *testing.T, paths ...string) error {
	t.Helper()
	args := d.args
	args.Paths = paths
	return copyFromDrive(t.Context(), d.r, args)
}

func file(name string) ops.DriveEntry   { return ops.DriveEntry{Name: name, Size: 4} }
func folder(name string) ops.DriveEntry { return ops.DriveEntry{Name: name, Dir: true} }

func TestDriveCopy(t *testing.T) {
	d := newDriveTest(t)
	d.drive.folders["."] = []ops.DriveEntry{folder("web"), file("old.txt"), file("link.txt")}
	d.drive.folders["web"] = []ops.DriveEntry{
		file("a.txt"), file(".htaccess"), file("x.php"), file("a:b"), file("a*b"), file("..."), {Name: "big.iso", Size: 2 << 20},
		folder("sub"), {Name: "doc.docx", Size: -1},
	}
	d.drive.folders["web/sub"] = []ops.DriveEntry{file("b.txt")}
	d.drive.there["up/old.txt"], d.drive.there["up/link.txt"] = "up/old.txt", "up/code.php"
	err := d.copy(t, "web", "web/a.txt", "old.txt", "link.txt", "gone")
	want := []string{"up/web/a.txt", "up/web/a_b", "up/web/sub/b.txt", "up/web/doc.docx"}
	if !slices.Equal(d.drive.fetched, want) || !slices.Equal(d.drive.made, []string{"up/web", "up/web/sub"}) {
		t.Fatalf("%v, %v", d.drive.fetched, d.drive.made)
	}
	// Failed: gone, a second a_b, "..." and the large one. Skipped: two that run, two that exist.
	if err == nil || !strings.HasPrefix(d.r.Result, "4 copied, 4 skipped, 4 failed. Left out inside folders: 2 that") {
		t.Fatal(d.r.Result, err)
	}
	account := func() string {
		drive, err := d.r.Store.DriveToDrop(t.Context(), d.args.DriveID)
		if err != nil {
			t.Fatal(err)
		}
		a, err := OpenDrive(d.r.Box, drive)
		if err != nil {
			t.Fatal(err)
		}
		return a.Token
	}
	if !strings.Contains(account(), `"new"`) {
		t.Error("the new token was not stored")
	}

	d.drive.fetched, d.args.Overwrite = nil, true
	if err := d.copy(t, "old.txt", "link.txt"); err != nil || !slices.Equal(d.drive.fetched, []string{"up/old.txt"}) {
		t.Errorf("a link to code is no way around the yes: %v, %v", d.drive.fetched, err)
	}
	d.drive.fetched, d.args.Code = nil, true
	if err := d.copy(t, "web/.htaccess", "web/x.php", "link.txt"); err != nil || !slices.Equal(d.drive.fetched, []string{"up/code.php", "up/.htaccess", "up/x.php"}) {
		t.Errorf("%v, %v", d.drive.fetched, err)
	}
	d.args.Overwrite = false
	if err := d.copy(t, "old.txt"); err == nil || d.r.Result != "0 copied, 1 skipped, 0 failed" {
		t.Error("nothing was copied", err)
	}
}

// The folder around a chosen file is read only to find it.
func TestDriveCopyCountsOnlyWhatWasChosen(t *testing.T) {
	d := newDriveTest(t)
	d.drive.folders["."], d.drive.folders["web"] = []ops.DriveEntry{folder("web"), file("a.txt")}, []ops.DriveEntry{file("b.txt")}
	d.drive.cut, d.drive.twice = ".", map[string]int{".": 2, "web": 1}
	if err := d.copy(t, "a.txt"); err != nil || d.r.Result != "1 copied, 0 skipped, 0 failed" {
		t.Error(d.r.Result, err)
	}
	d.drive.cut = "web"
	if err := d.copy(t, "web"); err == nil || d.r.Result != "1 copied, 1 skipped, 1 failed" {
		t.Error(d.r.Result, err)
	}
}

func TestCanceledDriveCopyIsMeasured(t *testing.T) {
	d := newDriveTest(t)
	server := newQuotas(t, d.agent)
	server.folder["shop"] = 7 << 20
	d.drive.folders["."] = []ops.DriveEntry{file("a.txt")}
	args := d.args
	args.Paths = []string{"a.txt"}
	sealed, err := d.r.Box.SealJSON(argsLabel, args)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		cause error
		want  int64
	}{{context.Canceled, 0}, {errCanceled, 7 << 20}} { // the end of the worker, and a person
		ctx, cancel := context.WithCancelCause(t.Context())
		d.drive.before = func(string) error { cancel(c.cause); return nil }
		(&Worker{Deps: d.r.Deps}).work(t.Context(), ctx, db.Job{ID: d.r.Job.ID, Kind: DriveCopyKind, ArgsEnc: sealed, SiteID: &d.args.SiteID})
		if site, err := d.r.Store.GetSite(t.Context(), d.args.SiteID); err != nil || site.DiskBytes != c.want {
			t.Errorf("%v: %d bytes, %v", c.cause, site.DiskBytes, err)
		}
	}
}

// What ends a copy halfway: each is noticed before the next file.
func TestDriveCopyStops(t *testing.T) {
	for name, c := range map[string]struct {
		query string
		want  error
	}{
		"grant taken":        {"DELETE FROM site_grants", errDriveAccess},
		"person disabled":    {"UPDATE users SET disabled = 1", errDriveAccess},
		"person demoted":     {"UPDATE users SET role = 'viewer'", errDriveAccess},
		"drive disconnected": {"DELETE FROM drives", errDriveGone},
		"site renamed":       {"UPDATE sites SET name = 'other'", errDriveTarget},
		"site trashed":       {"UPDATE sites SET state = 'trashed'", errDriveTarget},
		"feature off":        {"UPDATE settings SET value = '0' WHERE key LIKE '%drives'", errDriveOff},
	} {
		d := newDriveTest(t)
		d.drive.folders["."] = []ops.DriveEntry{file("a"), file("b")}
		d.drive.before = func(string) error {
			execSQL(t, d.r.Deps, c.query)
			return nil
		}
		if err := d.copy(t, "a", "b"); !errors.Is(err, c.want) || len(d.drive.fetched) != 1 {
			t.Errorf("%s: %v, %v", name, err, d.drive.fetched)
		}
	}
}

func TestDriveCopyFailures(t *testing.T) {
	d := newDriveTest(t)
	d.drive.folders["."] = []ops.DriveEntry{file("a"), file("b")}
	code := "failed"
	d.drive.before = func(path string) error {
		if path == "a" {
			return proto.Errorf(code, "no")
		}
		return nil
	}
	if err := d.copy(t, "a", "b"); err == nil || !slices.Equal(d.drive.fetched, []string{"up/b"}) || len(d.drive.deleted) != 0 { // the agent has cleaned up, and the file could be of somebody else
		t.Errorf("one failure doesn't stop the rest: %v, %v, %v", err, d.drive.fetched, d.drive.deleted)
	}
	d.drive.fetched, code = nil, "sign_in"
	drive := func() db.Drife {
		got, err := d.r.Store.DriveToDrop(t.Context(), d.args.DriveID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if err := d.copy(t, "a", "b"); !errors.Is(err, errDriveSignIn) || len(d.drive.fetched) != 0 || drive().SignedOut != 1 {
		t.Error(err, d.drive.fetched)
	}

	// A full disk ends it, too.
	execSQL(t, d.r.Deps, "UPDATE drives SET signed_out = 0")
	freeForFetch = func() (int64, error) { return 0, nil }
	if err := d.copy(t, "b"); !errors.Is(err, errFetchDisk) {
		t.Error(err)
	}
}

// The agent notes a failed read in its log, so nothing is read that isn't there.
func TestDriveCopyAsksForNoMissingFile(t *testing.T) {
	d := newDriveTest(t)
	d.drive.folders["."] = []ops.DriveEntry{file("old"), file("Salary")}
	d.drive.there["up/old"] = "up/old"
	if err := d.copy(t, "old", "Salary"); err != nil || !slices.Equal(d.agent.inputs("file.read", "path"), []any{"up/old"}) {
		t.Error(err, d.agent.inputs("file.read", "path"))
	}
	if d.agent.count("file.list") != 1 {
		t.Error("the folder is listed once for each file")
	}
	d.drive.fetched, d.drive.many = nil, true
	if err := d.copy(t, "old"); err == nil || len(d.drive.fetched) != 0 {
		t.Error("a file was replaced, because its folder has too many names", d.drive.fetched)
	}
}

func TestDriveCopyKeepsNothingUnfinished(t *testing.T) {
	d := newDriveTest(t)
	d.drive.folders["."] = []ops.DriveEntry{file("a")}

	ctx, cancel := context.WithCancel(t.Context())
	d.drive.before = func(string) error { cancel(); return errAgentGone }
	d.args.Paths = []string{"a"}
	if err := copyFromDrive(ctx, d.r, d.args); !errors.Is(err, context.Canceled) || !slices.Equal(d.drive.deleted, []string{"up/a"}) {
		t.Error("canceled", err, d.drive.deleted)
	}

	// A killed worker left the note, which the next one reads.
	d.drive.deleted = nil
	job, err := d.r.Store.GetJob(t.Context(), d.r.Job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := pickUp(t.Context(), d.r.Deps, job); err != nil || !slices.Equal(d.drive.deleted, []string{"up/a"}) {
		t.Error("killed", err, d.drive.deleted)
	}
}

func TestSwitchingDrivesOffCancelsCopies(t *testing.T) {
	d := newDriveTest(t)
	queued := enqueued(t, d.r, Spec{Kind: DriveCopyKind, Args: DriveCopyArgs{}})
	if err := SwitchOff(t.Context(), d.r.Store, DrivesFeature); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{queued: "canceled", d.r.Job.ID: "running"} {
		job, err := d.r.Store.GetJob(t.Context(), id)
		if err != nil || job.State != want || want == "running" && job.Cancel != 1 {
			t.Errorf("%+v %v", job, err)
		}
	}
}

type revocations []string

func (r *revocations) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	*r = append(*r, string(body))
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}"))}, nil
}

func TestIdleDrivesAreDisconnected(t *testing.T) {
	d := newDriveTest(t)
	asked, client := &revocations{}, driveCloud
	t.Cleanup(func() { driveCloud = client })
	driveCloud = cloudauth.Client{HTTP: &http.Client{Transport: asked}}
	execSQL(t, d.r.Deps, "INSERT INTO users (id, email, name, role, password_hash, created_at) VALUES (2, 'e@example.com', 'e', ?, 'x', 1)", auth.RoleAdmin)
	long := time.Now().Add(-driveUnused - time.Hour)
	addDrive(t, d.r, 2, "Old", "another", long)
	if err := dropIdleDrives(t.Context(), d.r.Deps, time.Now()); err != nil || len(*asked) != 1 {
		t.Fatal(err, *asked)
	}
	if left, err := AllDrives(t.Context(), d.r.Store.Queries); err != nil || len(left) != 1 || left[0].Name != "Mine" {
		t.Error(left, err)
	}
	// Off means no request.
	addDrive(t, d.r, 2, "Older", "third", long)
	if err := features.Set(t.Context(), d.r.Store, DrivesFeature, false); err != nil {
		t.Fatal(err)
	}
	if err := dropIdleDrives(t.Context(), d.r.Deps, time.Now()); err != nil || len(*asked) != 1 {
		t.Fatal(err, *asked)
	}
}

func TestDriveNames(t *testing.T) {
	for name, want := range map[string]bool{
		"a.php": true, "a.PHP7": true, "a.phtml": true, "a.phar": true, "a.phps": true, ".user.ini": true, ".env": true, ".ENV.local": true,
		".htaccess": true, "a.php.": true, "a.php\u202e": true, "a.txt": false, "environment.md": false, "php": false, "user.ini": false,
	} {
		if DriveRuns(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
	for name, want := range map[string]bool{
		"AGENTS.md": true, "agents.override.md": true, "CLAUDE.local.md": true, "GEMINI.md": true, "opencode.json": true, "opencode.jsonc": true, "README.md": false, "AGENTS.txt": false,
	} {
		if DriveSteersAgents(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
	for name, want := range map[string][2]string{
		".htaccess": {"htaccess", ".htaccess"}, ".env": {"env", ".env"}, ".git": {"git", "git"}, "../x": {"x", "x"}, "a\nb": {"ab", "ab"},
	} {
		if got := [2]string{driveName(name, false), driveName(name, true)}; got != want {
			t.Errorf("%q: %q", name, got)
		}
	}
}

// Nobody saw what lies inside a chosen folder, so neither yes counts there.
func TestDriveCopyYesCountsForChosenOnly(t *testing.T) {
	d := newDriveTest(t)
	d.drive.folders["."] = []ops.DriveEntry{folder("web")}
	d.drive.folders["web"] = []ops.DriveEntry{file("old"), file("new"), file("x.php"), file("y.php"), file(".env")}
	d.drive.there["up/web/old"] = "up/web/old"
	d.args.Code, d.args.Overwrite = true, true
	if err := d.copy(t, "web"); err != nil || !slices.Equal(d.drive.fetched, []string{"up/web/new"}) || !slices.Equal(d.agent.inputs("drive.fetch", "overwrite"), []any{false}) {
		t.Fatal(err, d.drive.fetched)
	}
	if want := "1 copied, 4 skipped, 0 failed. Left out inside folders: 3 that could run or give instructions, 1 that exist already."; !strings.HasPrefix(d.r.Result, want) {
		t.Error(d.r.Result)
	}
	d.drive.fetched = nil
	if err := d.copy(t, "web", "web/old", "web/x.php"); err != nil || !slices.Equal(d.drive.fetched, []string{"up/web/old", "up/web/new", "up/web/x.php"}) {
		t.Error(err, d.drive.fetched)
	}
}

func TestDriveCopyIntoWorkspaceHoldsInstructions(t *testing.T) {
	d := newDriveTest(t)
	execSQL(t, d.r.Deps, "UPDATE users SET role = 'admin'")
	execSQL(t, d.r.Deps, "INSERT INTO coding_workspaces (id, name, state, created_at) VALUES (7, 'lab', ?, 1)", WorkspaceReady)
	if err := features.Set(t.Context(), d.r.Store, codingFeature, true); err != nil {
		t.Fatal(err)
	}
	d.drive.folders["."] = []ops.DriveEntry{file("claude.md"), file("Gemini.MD"), folder("p")}
	d.drive.folders["p"] = []ops.DriveEntry{file("AGENTS.md"), file("a.md")}
	site := d.args
	d.args.SiteID, d.args.WorkspaceID, d.args.Place = 0, 7, "@lab"
	if err := d.copy(t, "claude.md", "p"); err != nil || !slices.Equal(d.drive.fetched, []string{"up/p/a.md"}) {
		t.Fatal(err, d.drive.fetched)
	}
	d.drive.fetched, d.args.Code = nil, true
	if err := d.copy(t, "Gemini.MD"); err != nil || len(d.drive.fetched) != 1 {
		t.Error(err, d.drive.fetched)
	}
	d.drive.fetched, d.args = nil, site // a site reads none of them
	execSQL(t, d.r.Deps, "UPDATE users SET role = 'developer'")
	if err := d.copy(t, "claude.md"); err != nil || len(d.drive.fetched) != 1 {
		t.Error(err, d.drive.fetched)
	}
}

func TestDriveCopyWaitsForTheAgent(t *testing.T) {
	d := newDriveTest(t)
	wait := driveBusyWait
	t.Cleanup(func() { driveBusyWait = wait })
	driveBusyWait = time.Millisecond
	d.drive.folders["."] = []ops.DriveEntry{file("a")}
	busy := 2
	d.drive.before = func(string) error {
		if busy--; busy >= 0 {
			return proto.Errorf("busy", "too many drives are in use right now; try again later")
		}
		return nil
	}
	if err := d.copy(t, "a"); err != nil || d.r.Result != "1 copied, 0 skipped, 0 failed" {
		t.Error(err, d.r.Result)
	}
	busy = 1000
	if err := d.copy(t, "a"); err == nil || busy != 1000-driveBusyTries {
		t.Error("no end to the waiting", err, busy)
	}
}

func TestDriveCopyLogIsForItsStarter(t *testing.T) {
	d := newDriveTest(t)
	d.r.Job.Kind, d.r.Job.UserID = DriveCopyKind, &d.args.UserID
	d.r.Printf("Copied up/diary.txt")
	d.r.flush()
	if n := number(t, d.r.Deps, "SELECT count(*) FROM events WHERE type = 'job.log' AND data LIKE '%\"only\":1%'"); n != 1 {
		t.Error("the event doesn't say whom it is for", n)
	}
}

func TestRestoreBringsNoDriveBack(t *testing.T) {
	d := newDriveTest(t)
	m := &Move{q: d.r.Store.Queries}
	if err := m.endOpenWork(t.Context()); err != nil {
		t.Fatal(err)
	}
	if left, err := AllDrives(t.Context(), d.r.Store.Queries); err != nil || len(left) != 0 {
		t.Error(left, err)
	}
}

func number(t *testing.T, d *Deps, query string) (n int) {
	t.Helper()
	if err := d.Store.DB.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The hourly measurement counts what a running copy has written, so it must not be subtracted twice.
func TestDriveCopyRoomOfCustomer(t *testing.T) {
	d := newDriveTest(t)
	freeForFetch = func() (int64, error) { return 1 << 40, nil }
	site, err := d.r.Store.GetSite(t.Context(), d.args.SiteID)
	if err != nil {
		t.Fatal(err)
	}
	user := customerWith(t, d.r, "k@example.com", site)
	if err := d.r.Store.SetCustomer(t.Context(), db.SetCustomerParams{UserID: user.ID, MaxSites: 1, DiskMb: 100, MemoryMb: 64, CpuPercent: 5}); err != nil {
		t.Fatal(err)
	}
	c := &driveCopy{Run: d.r, args: d.args}
	for _, step := range []struct{ measured, copied, want int64 }{{10, 0, 90}, {10, 60, 30}, {70, 60, 30}, {70, 80, 10}} {
		execSQL(t, d.r.Deps, "UPDATE sites SET disk_bytes = ?", step.measured<<20)
		c.bytes = step.copied << 20
		if room, err := c.room(t.Context()); err != nil || room != step.want<<20 {
			t.Errorf("%+v: %d MB, %v", step, room>>20, err)
		}
	}
}
