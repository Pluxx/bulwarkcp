package jobs

import (
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

func TestRepoint(t *testing.T) {
	swaps := []DatabaseSwap{{From: DatabaseAccess{"shop", "shop", "oldpass"}, To: DatabaseAccess{"stage", "stage", "newpass"}}}
	for in, want := range map[string]string{
		"DB_DATABASE=shop\n":                           "DB_DATABASE=stage\n",
		"define( 'DB_USER', 'shop' );":                 "define( 'DB_USER', 'stage' );",
		"DATABASE_URL=mysql://shop:oldpass@h:1/shop?v": "DATABASE_URL=mysql://stage:newpass@h:1/stage?v",
		"'dbname' => 'shop',":                          "'dbname' => 'stage',",
		"APP_NAME=shop":                                "APP_NAME=shop",
		"DB_HOST=db.shop.example":                      "DB_HOST=db.shop.example",
		"DB_PREFIX=shop_":                              "DB_PREFIX=shop_",
		"SECRET=oldpass":                               "SECRET=newpass",
	} {
		if got := Repoint(in, swaps); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	mysql := []DatabaseSwap{{From: DatabaseAccess{"mysql", "mysql", "x1"}, To: DatabaseAccess{"a", "a", "x2"}}}
	if got := Repoint("DATABASE_URL=mysql://mysql@h/mysql", mysql); got != "DATABASE_URL=mysql://a@h/a" {
		t.Errorf("scheme: %q", got)
	}
}

// fakeSites is an agent with the app folders of sites in memory.
type fakeSites struct {
	mu    sync.Mutex
	files map[string]map[string]string // site -> path -> content
	calls []string
	// clash is the error of a copy whose files are in place already.
	clash *proto.Error
}

func (f *fakeSites) answer(req proto.Request) (any, *proto.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var in struct {
		Site, Name, Path, From, To, Engine string
		Offset                             int64
		Data                               []byte
		Suspended                          bool
	}
	_ = json.Unmarshal(req.Input, &in)
	call := req.Op
	missing := proto.Errorf("not_found", "no such file")
	switch req.Op {
	case "site.apply":
		var a ops.SiteApplyIn
		_ = json.Unmarshal(req.Input, &a)
		call += " " + a.Site.Name + map[bool]string{true: " offline"}[a.Site.Suspended]
	case "site.clone_files":
		old := f.files[in.To]
		f.files[in.To] = map[string]string{}
		maps.Copy(f.files[in.To], f.files[in.From])
		for p, c := range old {
			f.files[in.To][".before-clone-20260101000000/"+p] = c
		}
		if f.clash != nil {
			return nil, f.clash
		}
	case "site.releases":
		return ops.SiteReleasesOut{Releases: []string{}}, nil
	case "file.list":
		out := ops.FileListOut{Entries: []ops.FileEntry{}}
		for p := range f.files[in.Site] {
			rest, ok := p, in.Path == "."
			if !ok {
				rest, ok = strings.CutPrefix(p, in.Path+"/")
			}
			name, _, dir := strings.Cut(rest, "/")
			if ok && !slices.ContainsFunc(out.Entries, func(e ops.FileEntry) bool { return e.Name == name }) {
				out.Entries = append(out.Entries, ops.FileEntry{Name: name, Dir: dir})
			}
		}
		if len(out.Entries) == 0 && in.Path != "." {
			return nil, missing
		}
		return out, nil
	case "file.read":
		c, ok := f.files[in.Site][path.Clean(in.Path)]
		if !ok {
			return nil, missing
		}
		return ops.FileReadOut{Data: []byte(c[in.Offset:]), Size: int64(len(c)), ETag: "0123456789abcdef"}, nil
	case "file.write":
		f.files[in.Site][in.Path] = f.files[in.Site][in.Path][:in.Offset] + string(in.Data)
		return ops.FileWriteOut{}, nil
	case "file.delete":
		delete(f.files[in.Site], in.Path)
	case "db.dump":
		f.calls = append(f.calls, call+" "+in.Name+" "+in.Site)
		return ops.DBDumpOut{File: "backups/x.sql.gz"}, nil
	case "db.create", "db.import":
		call += " " + in.Name
	case "db.list":
		return ops.DBListOut{Databases: []ops.DBInfo{}}, nil
	}
	f.calls = append(f.calls, call)
	return struct{}{}, nil
}

func startSites(t *testing.T, d *Deps) *fakeSites {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "a.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	f := &fakeSites{files: map[string]map[string]string{}}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			var req proto.Request
			if proto.Read(conn, &req) == nil {
				out, failed := f.answer(req)
				raw, _ := json.Marshal(out)
				_ = proto.Write(conn, proto.Response{Done: true, Output: raw, Error: failed})
			}
			conn.Close()
		}
	}()
	d.Agent = &ops.Client{Socket: socket}
	return f
}

func staticSite(t *testing.T, d *Deps, name string) db.Site {
	t.Helper()
	c := siteconf.Default()
	c.Kind, c.Domains, c.Docroot = "static", []string{name + ".test"}, "public"
	raw, _ := json.Marshal(c)
	s, err := d.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: name, Config: string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCloneGetsItsOwnDatabaseBeforeItGoesLive(t *testing.T) {
	d := newDeps(t)
	f := startSites(t, d)
	live, copied := staticSite(t, d, "shop"), staticSite(t, d, "stage")
	old, err := AddDatabase(t.Context(), d.Store.Queries, d.Box, live.ID, "mariadb", "shop")
	if err != nil {
		t.Fatal(err)
	}
	next, err := AddDatabase(t.Context(), d.Store.Queries, d.Box, copied.ID, "mariadb", "stage")
	if err != nil {
		t.Fatal(err)
	}
	password, _ := DatabasePassword(d.Box, old)
	config := "DB_DATABASE=shop\nDB_PASSWORD=" + password + "\n"
	f.files["shop"] = map[string]string{".env": config, "public/index.php": "x", "wp-config.php": config}
	f.files["stage"] = map[string]string{}

	withWorker := strings.Replace(copied.Config, "{", `{"workers":[{"name":"queue","command":["php"],"count":1,"memory_mb":64}],`, 1)
	if err := d.Store.SetSiteConfig(t.Context(), db.SetSiteConfigParams{Config: withWorker, ID: copied.ID}); err != nil {
		t.Fatal(err)
	}
	r := &Run{Deps: d}
	if err := cloneSite(t.Context(), r, CloneArgs{SiteID: copied.ID, FromID: live.ID, Databases: []DatabaseCopy{{From: old.ID, To: next.ID}}}); err != nil {
		t.Fatal(err)
	}
	if now, err := d.Store.GetSite(t.Context(), copied.ID); err != nil || strings.Contains(now.Config, "workers") {
		t.Errorf("the copy keeps the workers: %v %s", err, now.Config)
	}
	for _, name := range []string{".env", "wp-config.php"} {
		got := f.files["stage"][name]
		if strings.Contains(got, password) || !strings.Contains(got, "DB_DATABASE=stage\n") {
			t.Errorf("%s of the copy: %q", name, got)
		}
		if f.files["shop"][name] != config {
			t.Errorf("%s of the original changed", name)
		}
	}
	want := []string{"site.apply stage offline", "site.clone_files", "db.create stage", "db.dump shop stage", "db.import stage", "site.apply stage"}
	if !slices.Equal(f.calls, want) {
		t.Errorf("order: %q", f.calls)
	}
	if got := cleanupArgs(t, d); !slices.Equal(got.Dumps, []string{"backups/x.sql.gz"}) || len(got.Folders) != 0 {
		t.Errorf("to clean up: %+v", got)
	}
}

// cleanupArgs returns what the one waiting clean-up job would delete. It waits without a lock, so that the site's
// other jobs run meanwhile.
func cleanupArgs(t *testing.T, d *Deps) (a CleanupArgs) {
	t.Helper()
	var sealed []byte
	var lock string
	var after int64
	row := d.Store.DB.QueryRowContext(t.Context(), "SELECT args_enc, lock_key, run_after FROM jobs WHERE kind = 'site.cleanup'")
	if err := row.Scan(&sealed, &lock, &after); err != nil {
		t.Fatal(err)
	}
	if lock != "" || after < time.Now().AddDate(0, 0, 6).Unix() {
		t.Errorf("lock %q, runs at %d", lock, after)
	}
	raw, err := d.Box.Open(argsLabel, sealed)
	if err == nil {
		err = json.Unmarshal(raw, &a)
	}
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestPushKeepsTheLiveConfig(t *testing.T) {
	d := newDeps(t)
	f := startSites(t, d)
	live, staging := staticSite(t, d, "shop"), staticSite(t, d, "stage")
	f.files["shop"] = map[string]string{".env": "live", "public/index.html": "old", ".before-clone-mine/note": "the user's own"}
	f.files["stage"] = map[string]string{".env": "staging", ".env.local": "staging", "public/index.html": "new", "public/wp-config.php": "staging"}
	r := &Run{Deps: d}
	if err := pushStaging(t.Context(), r, CloneArgs{SiteID: live.ID, FromID: staging.ID}); err != nil {
		t.Fatal(err)
	}
	got := f.files["shop"]
	if got[".env"] != "live" || got["public/index.html"] != "new" {
		t.Errorf("files: %v", got)
	}
	if _, ok := got[".env.local"]; ok || got["public/wp-config.php"] != "" {
		t.Errorf("staging config reached the live site: %v", got)
	}
	if !strings.Contains(r.Result, ".before-clone-20260101000000") || f.calls[0] != "site.apply shop offline" || f.calls[len(f.calls)-1] != "site.apply shop" {
		t.Errorf("%q %q", r.Result, f.calls)
	}
	left := cleanupArgs(t, d)
	if !slices.Equal(left.Folders, []string{".before-clone-20260101000000"}) {
		t.Fatalf("to clean up: %+v", left)
	}
	f.calls = nil
	if err := cleanupSite(t.Context(), r, left); err != nil || !slices.Equal(f.calls, []string{"file.delete"}) {
		t.Errorf("%v %q", err, f.calls)
	}
}

// An error after the switch must not leave the staging config on the live site. A canceled job doesn't learn its code.
func TestPushKeepsTheLiveConfigAfterALateError(t *testing.T) {
	for _, code := range []string{ops.FilesReplaced, "canceled"} {
		d := newDeps(t)
		f := startSites(t, d)
		live, staging := staticSite(t, d, "shop"), staticSite(t, d, "stage")
		f.files["shop"] = map[string]string{".env": "live"}
		f.files["stage"] = map[string]string{".env": "staging", "public/index.html": "new"}
		f.clash = proto.Errorf(code, "a link leads outside")
		if err := pushStaging(t.Context(), &Run{Deps: d}, CloneArgs{SiteID: live.ID, FromID: staging.ID}); err != nil {
			t.Fatal(err)
		}
		if got := f.files["shop"]; got[".env"] != "live" || got["public/index.html"] != "new" {
			t.Errorf("%s: %v", code, got)
		}
	}
}

// A purge that stopped after the files were gone has to end at the next try.
func TestPurgeContinues(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	newDatabase(t, r, site, "shop", DatabaseActive)
	inTrash(t, r, agent, site)
	raw, _ := json.Marshal(SiteArgs{SiteID: site.ID})
	agent.on("site.purge", func(map[string]any) (any, error) { return nil, errors.New("disk error") })
	if err := handlers["site.purge"](t.Context(), r, raw); err == nil || agent.count("db.drop") != 0 {
		t.Fatalf("the databases of a site that can still be restored: %v", err)
	}
	agent.on("site.purge", func(map[string]any) (any, error) { return nil, proto.Errorf("not_found", "gone") })
	if err := handlers["site.purge"](t.Context(), r, raw); err != nil || agent.count("db.drop") != 1 {
		t.Fatal(err)
	}
	if _, err := r.Store.GetSite(t.Context(), site.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("the site is still there: %v", err)
	}
}

// Killed on the way, the files are half old, half new: the site stays offline, and nothing may delete the old ones.
func TestPushThatStoppedHalfway(t *testing.T) {
	d := newDeps(t)
	f := startSites(t, d)
	live, staging := staticSite(t, d, "shop"), staticSite(t, d, "stage")
	f.files["shop"] = map[string]string{".env": "live"}
	f.files["stage"] = map[string]string{".env": "staging", ".bcp-clone-20260101000000-ready/public": "new"}
	f.clash = proto.Errorf("canceled", "killed")
	err := pushStaging(t.Context(), &Run{Deps: d}, CloneArgs{SiteID: live.ID, FromID: staging.ID})
	if err == nil || !strings.Contains(err.Error(), ".before-clone-20260101000000") || f.calls[len(f.calls)-1] != "site.apply shop offline" {
		t.Errorf("%v %v", err, f.calls)
	}
	n := 0
	if err := d.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM jobs WHERE kind = 'site.cleanup'").Scan(&n); err != nil || n != 0 {
		t.Error("the only copy of the old files is about to be deleted")
	}
}
