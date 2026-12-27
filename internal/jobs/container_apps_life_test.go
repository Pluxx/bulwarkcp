package jobs

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

func TestControlApp(t *testing.T) {
	s := newAppServer(t, nil)
	control := func(action string) error {
		return s.job(AppControl, AppControlArgs{SiteID: s.site.ID, Action: action})
	}
	wantError(t, control("start"), "no release yet")
	s.live()
	wantError(t, control("update"), "unknown action")
	if err := errors.Join(control("restart"), control("stop"), control("start")); err != nil {
		t.Fatal(err)
	}
	s.want("write a:r1", "restart", "site a", "site maintenance", "stop", "start a:r1", "site a")
	s.sick[0] = true
	err := control("start")
	wantError(t, err, "status 500")
	s.want("start a:r1", "site maintenance")
	s.state(1, StackFailed, "live")
	s.noSecrets(err)

	s.sick[0] = false
	if err := call(t, s.r, "stack.control", StackControlArgs{StackID: s.app.StackID, Action: "start"}); err != nil {
		t.Fatal(err)
	}
	s.state(1, StackActive, "live") // the stack leads to its app
}

func TestAppFollowsItsSite(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	site := SiteArgs{SiteID: s.site.ID}
	for _, step := range []struct {
		kind string
		want []string
	}{
		{"site.suspend", []string{"site suspended", "stop"}},
		{"site.resume", []string{"site a", "start a:r1", "site a"}},
		{"site.trash", []string{"stop", "trash"}},
		{"site.restore", []string{"untrash", "site a", "start a:r1", "site a"}},
	} {
		if err := s.job(step.kind, site); err != nil {
			t.Fatal(step.kind, err)
		}
		s.want(step.want...)
		s.state(1, StackActive, "live")
	}
	if err := s.job("site.suspend", site); err != nil {
		t.Fatal(err)
	}
	s.steps = nil
	wantError(t, s.update(), "suspended")
	wantError(t, s.job(AppControl, AppControlArgs{SiteID: s.site.ID, Action: "start"}), "suspended")
	s.want()

	// A stopped app stays stopped.
	s = newAppServer(t, nil)
	s.live()
	if err := errors.Join(s.job(AppControl, AppControlArgs{SiteID: s.site.ID, Action: "stop"}), s.job("site.suspend", site), s.job("site.resume", site)); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "stop", "site suspended", "stop", "site maintenance")
}

// Docker and nginx may repeat what they were given.
func TestErrorsWithoutSecrets(t *testing.T) {
	leak := errors.New("invalid value " + appSecret)
	s := newAppServer(t, func(c *apigen.AppConfig) { c.Commands.Backup = []string{"/app", "save"} })
	s.live()
	planStack(t, s.r, s.stack())
	site := SiteArgs{SiteID: s.site.ID}
	s.fail["run a /app save"] = leak
	err := s.job("stack.backup", StackBackupArgs{StackID: s.app.StackID})
	wantError(t, err, "invalid value ***")
	s.noSecrets(err)
	if err := s.job("site.suspend", site); err != nil {
		t.Fatal(err)
	}
	s.fail["start a:r1"] = leak
	err = s.job("site.resume", site)
	wantError(t, err, "invalid value ***")
	s.noSecrets(err)

	s = newAppServer(t, nil)
	s.live()
	s.fail["site a"] = leak
	err = s.job(appRecover, AppReleaseArgs{SiteID: s.site.ID, Number: 1})
	wantError(t, err, "invalid value ***")
	s.noSecrets(err)
	if err := rebuildAppImage(t.Context(), s.r, s.stack()); err != nil {
		t.Fatal(err)
	}
	s.fail["fetch 1"] = leak
	err = rebuildAppImage(t.Context(), s.r, s.stack())
	wantError(t, err, "invalid value ***")
	s.noSecrets(err)
}

func TestDeleteApp(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.live()
	planStack(t, s.r, s.stack())
	s.agent.on("site.disk", func(map[string]any) (any, error) { return nil, proto.Errorf("not_found", "no such site") })
	s.fail["backup"] = errors.New("target offline")
	del := AppDeleteArgs{SiteID: s.site.ID, Backup: true}
	wantError(t, s.job(AppDelete, del), "nothing was deleted", "target offline")
	s.want("backup")
	delete(s.fail, "backup")
	s.fail["delete"] = errors.New("busy")
	wantError(t, s.job(AppDelete, del), "busy")
	s.want("backup", "stop", "trash", "purge", "delete")
	delete(s.fail, "delete")
	if err := s.job(AppDelete, AppDeleteArgs{SiteID: s.site.ID}); err != nil {
		t.Fatal(err)
	}
	s.want("purge", "delete")
	stacks, _ := s.r.Store.ListStacks(t.Context())
	sites, _ := s.r.Store.ListSites(t.Context())
	_, err := s.r.Store.GetApp(t.Context(), s.site.ID)
	if len(stacks) != 0 || len(sites) != 0 || err == nil {
		t.Errorf("left: %v %v %v", stacks, sites, err)
	}
	if err := s.job(AppDelete, AppDeleteArgs{SiteID: s.site.ID}); err != nil {
		t.Errorf("a repeated deletion: %v", err)
	}
}

func TestBackupCommandsOfAnApp(t *testing.T) {
	s := newAppServer(t, func(c *apigen.AppConfig) {
		c.Volumes = []apigen.AppVolume{{Name: "files", Path: "/data"}}
		c.Commands.Backup, c.Commands.Restore = []string{"/app", "save"}, []string{"/app", "load"}
	})
	s.live()
	planStack(t, s.r, s.stack())
	backup := func() error { return s.job("stack.backup", StackBackupArgs{StackID: s.app.StackID}) }
	if err := backup(); err != nil {
		t.Fatal(err)
	}
	s.want("run a /app save", "backup")
	s.fail["run a /app save"] = exitCode(2)
	err := backup()
	wantError(t, err, "exit code 2")
	s.want("run a /app save")
	s.noSecrets(err)
	delete(s.fail, "run a /app save")

	s.agent.on("stack.restore", func(map[string]any) (any, error) { return nil, s.step("restore") })
	restore := StackRestoreArgs{StackID: s.app.StackID, Snapshot: s.snapshots[0]}
	if err := s.job("stack.restore", restore); err != nil {
		t.Fatal(err)
	}
	s.want("run a /app save", "backup", "site maintenance", "restore", "start", "run a /app load", "site a")
	s.fail["run a /app load"] = exitCode(2)
	wantError(t, s.job("stack.restore", restore), "exit code 2")
	s.want("run a /app save", "backup", "site maintenance", "restore", "start", "run a /app load", "site maintenance")
	s.state(1, StackFailed, "live")
	if err := backup(); err != nil { // it doesn't run, so its command can't either
		t.Fatal(err)
	}
	s.want("backup")
}

func TestOneLockForAnApp(t *testing.T) {
	s := newAppServer(t, nil)
	other := plainStack(t, s.r, "wiki")
	for _, c := range []struct {
		spec Spec
		want string
	}{
		{StackBackupSpec(s.stack()), SiteLock(s.site.ID)}, {StackBackupSpec(other), StackLock(other.ID)}, {AppSpec(AppUpdate, "", s.app, AppReleaseArgs{}), SiteLock(s.site.ID)},
	} {
		job, err := s.r.Store.GetJob(t.Context(), enqueued(t, s.r, c.spec))
		if err != nil || job.LockKey != c.want {
			t.Errorf("%s: lock %s, want %s (%v)", job.Kind, job.LockKey, c.want, err)
		}
	}
}

// An app rests together with its site, whatever happens to its stack meanwhile, and starts when the site is back.
func TestAppOfAnOfflineSite(t *testing.T) {
	for name, change := range map[string]struct {
		do   func(s *appServer) error
		want []string
	}{
		"docker off and on": {func(s *appServer) error {
			return errors.Join(stopStacks(t.Context(), s.r), resumeStacks(t.Context(), s.r))
		}, []string{"shutdown", "site suspended"}},
		"restore": {func(s *appServer) error {
			planStack(t, s.r, s.stack())
			s.snapshots = []string{strings.Repeat("a", 64)}
			err := s.job("stack.restore", StackRestoreArgs{StackID: s.app.StackID, Snapshot: s.snapshots[0]})
			if !strings.Contains(s.r.Result, "The app starts with the restored data when the site is back.") {
				t.Errorf("result: %q", s.r.Result)
			}
			return err
		}, []string{"backup", "site suspended", "restore", "site suspended"}},
		"failed restore": {func(s *appServer) error {
			planStack(t, s.r, s.stack())
			s.snapshots = []string{strings.Repeat("a", 64)}
			s.fail["restore"] = &proto.Error{Code: ops.FilesReplaced, Message: "disk full"}
			s.during["restore"] = func() { delete(s.fail, "restore") } // going back works
			wantError(t, s.job("stack.restore", StackRestoreArgs{StackID: s.app.StackID, Snapshot: s.snapshots[0]}), "previous version again")
			return nil
		}, []string{"backup", "site suspended", "restore", "write a:r1", "restore", "site suspended"}},
		"new server": {func(s *appServer) error {
			if err := rebuildTheStack(t.Context(), s.r, "shop", rebuildNotes{Running: []string{"shop"}}); !errors.As(err, new(noData)) {
				return err
			}
			return nil
		}, []string{"write a:r1", "fetch 1", "site suspended"}},
		"deletion of a database": {func(s *appServer) error {
			execSQL(t, s.r.Deps, "UPDATE apps SET database_doomed = 1")
			_, w, err := openApp(t.Context(), s.r, s.site.ID)
			if err != nil {
				return err
			}
			return w.retryDeletion(t.Context(), true)
		}, []string{"write a:r1 database", "pull", "run database rm -rf -- " + databaseData, "write a:r1", "prune 1 and all dumps"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newAppServer(t, nil)
			s.live()
			s.agent.on("stack.restore", func(map[string]any) (any, error) { return nil, s.step("restore") })
			if err := errors.Join(features.Set(t.Context(), s.r.Store, "docker", true), s.job("site.suspend", SiteArgs{SiteID: s.site.ID})); err != nil {
				t.Fatal(err)
			}
			s.steps = nil
			if err := change.do(s); err != nil {
				t.Fatal(err)
			}
			s.want(change.want...)
			s.state(1, StackActive, "live")
			if err := s.job("site.resume", SiteArgs{SiteID: s.site.ID}); err != nil {
				t.Fatal(err)
			}
			s.want("site a", "start a:r1", "site a")
		})
	}
}

func TestFailedAppFollowsItsSite(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	execSQL(t, s.r.Deps, "UPDATE stacks SET state = 'failed'")
	if err := s.job("site.suspend", SiteArgs{SiteID: s.site.ID}); err != nil {
		t.Fatal(err)
	}
	s.want("site suspended", "stop")
	if err := s.job("site.resume", SiteArgs{SiteID: s.site.ID}); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance") // somebody has to look at it first
	s.state(1, StackFailed, "live")
}

func TestRestoreCommandIsNotForgotten(t *testing.T) {
	s := newAppServer(t, func(c *apigen.AppConfig) { c.Commands.Restore = []string{"/app", "load"} })
	s.live()
	planStack(t, s.r, s.stack())
	s.snapshots = []string{strings.Repeat("a", 64)}
	s.agent.on("stack.restore", func(map[string]any) (any, error) { return nil, s.step("restore") })
	restore := func() error {
		s.steps = nil
		return s.job("stack.restore", StackRestoreArgs{StackID: s.app.StackID, Snapshot: s.snapshots[0]})
	}
	if err := s.job("site.suspend", SiteArgs{SiteID: s.site.ID}); err != nil {
		t.Fatal(err)
	}
	wantError(t, restore(), "nothing was changed", "Bring the site back online first")
	s.want()
	if err := errors.Join(s.job("site.resume", SiteArgs{SiteID: s.site.ID}), s.job(AppControl, AppControlArgs{SiteID: s.site.ID, Action: "stop"}), restore()); err != nil {
		t.Fatal(err)
	}
	s.want("backup", "site maintenance", "restore", "site maintenance")
	if !strings.Contains(s.r.Result, "its command for restored backups was left out") {
		t.Errorf("result: %q", s.r.Result)
	}
}

// What repairs and refreshes send to the server must be what the app needs.
func TestSiteOfAnApp(t *testing.T) {
	s := newAppServer(t, nil)
	port := func() (int, bool) {
		site, err := s.r.Store.GetSite(t.Context(), s.site.ID)
		if err != nil {
			t.Fatal(err)
		}
		out, err := siteconf.Build(t.Context(), s.r.Store.Queries, s.r.Box, site)
		if err != nil {
			t.Fatal(err)
		}
		return out.Port, out.Maintenance
	}
	ports, _ := appPorts(s.stack())
	if _, maintenance := port(); !maintenance {
		t.Error("a site without a release is online")
	}
	s.live()
	if got, maintenance := port(); got != ports[0] || maintenance {
		t.Errorf("port %d, maintenance %t", got, maintenance)
	}
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	if got, maintenance := port(); got != ports[1] || maintenance {
		t.Errorf("port %d, maintenance %t", got, maintenance)
	}
	if err := features.Set(t.Context(), s.r.Store, "docker", true); err != nil {
		t.Fatal(err)
	}
	s.steps = nil
	if err := stopStacks(t.Context(), s.r); err != nil {
		t.Fatal(err)
	}
	s.want("shutdown", "site maintenance")
	if err := resumeStacks(t.Context(), s.r); err != nil {
		t.Fatal(err)
	}
	s.want("start b:r2", "site b")
}

func TestAppStackHasNoHistory(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	rows, err := s.r.Store.ListRevisions(t.Context(), db.ListRevisionsParams{Kind: new("stack")})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Kind == "stack" {
			t.Errorf("%+v", row)
		}
	}
}

func TestRebuildAnApp(t *testing.T) {
	for _, source := range []apigen.AppConfigSource{apigen.AppConfigSourceImage, apigen.AppConfigSourceGit} {
		s := newAppServer(t, func(c *apigen.AppConfig) { c.Source = source })
		s.live()
		if err := s.update(); err != nil {
			t.Fatal(err)
		}
		s.steps = nil
		execSQL(t, s.r.Deps, "UPDATE app_releases SET dump_size = 7")
		if err := features.Set(t.Context(), s.r.Store, "docker", true); err != nil {
			t.Fatal(err)
		}
		if err := rebuildTheStack(t.Context(), s.r, "shop", rebuildNotes{Running: []string{"shop"}}); !errors.As(err, new(noData)) {
			t.Fatal(err)
		}
		get := "fetch 2"
		if source == apigen.AppConfigSourceGit {
			get = "build 2 of c0ffee"
		}
		s.want("write b:r2", get, "start", "site b")
		s.state(2, StackActive, "live")
		if row, err := s.r.Store.GetAppRelease(t.Context(), db.GetAppReleaseParams{SiteID: s.site.ID, Number: 2}); err != nil || row.DumpSize != 0 {
			t.Errorf("the new server doesn't have the saved database: %+v %v", row, err)
		}
		if source == apigen.AppConfigSourceImage {
			images := s.agent.inputs("stack.fetch_image", "image")
			if last, _ := images[len(images)-1].(string); !strings.HasSuffix(last, "shop:1@sha256:"+strings.Repeat("d", 64)) {
				t.Errorf("the tag may mean another image by now: %s", last)
			}
		}
	}
}

func TestAppThatStartsLater(t *testing.T) {
	s := newAppServer(t, nil)
	if err := s.job(AppSetUp, AppReleaseArgs{SiteID: s.site.ID}); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance")
	s.state(0, StackPending)
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "write a:r1", "fetch 1", "write a:r1", "start a:r1", "site a", "prune 1")
	s.state(1, StackActive, "live")

	s = newAppServer(t, nil)
	s.fail["site maintenance"] = errors.New("nginx is broken")
	wantError(t, s.job(AppSetUp, AppReleaseArgs{SiteID: s.site.ID}), "nginx is broken")
	s.state(0, StackFailed)
}

// The limits of a customer must not start an app that somebody stopped.
func TestNewLimits(t *testing.T) {
	s := newAppServer(t, withDatabase)
	limits := func(mb int) error {
		return s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Limits: &apigen.Limits{MemoryMb: mb, CPUPercent: 50, Tasks: 400}})
	}
	memory := func(want int) {
		t.Helper()
		app, _ := s.r.Store.GetApp(t.Context(), s.site.ID)
		var c apigen.AppConfig
		if err := json.Unmarshal([]byte(app.Config), &c); err != nil || c.Limits.MemoryMb != want || !strings.Contains(s.stack().Limits, strconv.Itoa(want)) {
			t.Errorf("got %+v %s, want %d MB", c.Limits, s.stack().Limits, want)
		}
	}
	if err := limits(100); err != nil {
		t.Fatal(err)
	}
	s.want()
	memory(384)
	s.live()
	if err := limits(1024); err != nil {
		t.Fatal(err)
	}
	memory(1024)
	s.state(2, StackActive, "ready", "live")
	if err := s.job(AppControl, AppControlArgs{SiteID: s.site.ID, Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	s.steps = nil
	if err := limits(600); err != nil {
		t.Fatal(err)
	}
	s.want()
	memory(600)
	s.state(2, StackStopped, "ready", "live")
	if err := s.job(AppControl, AppControlArgs{SiteID: s.site.ID, Action: "start"}); err != nil {
		t.Fatal(err)
	}
}

// A build that waits stays in the queue: the places of the worker are for everybody else.
func TestOneBuildAtATime(t *testing.T) {
	d := newDeps(t)
	add := func(name, source, kind string) {
		t.Helper()
		site, err := d.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: name, Config: "{}", CreatedAt: 1})
		if err != nil {
			t.Fatal(err)
		}
		stack, err := d.Store.CreateStack(t.Context(), db.CreateStackParams{Name: name, Limits: "{}", Ports: "[]", CreatedAt: 1})
		if err != nil {
			t.Fatal(err)
		}
		app := db.App{SiteID: site.ID, StackID: stack.ID}
		if err := d.Store.CreateApp(t.Context(), db.CreateAppParams{SiteID: site.ID, StackID: stack.ID, Config: `{"source":"` + source + `"}`, CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := Enqueue(t.Context(), d.Store.Queries, d.Box, AppSpec(kind, name, app, AppReleaseArgs{SiteID: site.ID})); err != nil {
			t.Fatal(err)
		}
	}
	add("one", "git", AppUpdate)
	add("two", "git", AppCreate)
	add("three", "image", AppSource) // from an image to Git: the row is still the old one
	add("four", "git", AppUpdate)
	add("image", "image", AppUpdate)
	add("settings", "git", AppSettings)
	add("setup", "git", AppSetUp)
	add("back", "git", AppActivate)
	if _, err := Enqueue(t.Context(), d.Store.Queries, d.Box, Spec{Kind: "backup.run", Title: "backup"}); err != nil {
		t.Fatal(err)
	}
	claim := func() (job db.Job) {
		job, err := d.Store.ClaimJob(t.Context(), 1<<40)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			t.Fatal(err)
		}
		return job
	}
	first := claim()
	got := []string{first.Title}
	for job := claim(); job.ID != 0; job = claim() {
		got = append(got, job.Title)
	}
	if want := []string{"one", "image", "settings", "setup", "back", "backup"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for _, next := range []string{"two", "three", "four"} { // in their order, each when the one before is over
		if err := d.Store.FinishJob(t.Context(), db.FinishJobParams{State: "done", ID: first.ID}); err != nil {
			t.Fatal(err)
		}
		if first = claim(); first.Title != next {
			t.Errorf("got %q, want %q", first.Title, next)
		}
		if other := claim(); other.ID != 0 {
			t.Errorf("%q runs beside %q", other.Title, first.Title)
		}
	}
}

func TestComposeOfAnApp(t *testing.T) {
	config := appConfig(func(c *apigen.AppConfig) {
		withDatabase(c)
		c.Commands.Start = []string{"serve", "$HOME", "a: b\n- c"[:4], `"; rm -rf /`}
		c.Volumes = []apigen.AppVolume{{Name: "postgresql", Path: "/data"}}
	})
	env := []ops.Env{{Name: "COMPOSE_FILE", Value: "x"}, {Name: "DB_PASSWORD", Value: "mine"}, {Name: "PATH", Value: "${DB_PASSWORD}"}}
	in, err := AppPlan{Name: "shop", Ports: [2]int{20001, 20002}, Limits: config.Limits, Volumes: config.Volumes, Database: true, Password: appDBPassword,
		Versions: []AppVersion{{Image: 3, Slot: 1, Config: config, Env: env}}}.Render(true)
	if err != nil || in.Validate() != nil {
		t.Fatal(err, in.Validate())
	}
	if servicesIn(t, in.Compose) != "b:r3 database" || !slices.Equal(in.AppVolumes, []string{"data-postgresql"}) {
		t.Errorf("%v\n%s", in.AppVolumes, in.Compose)
	}
	for _, want := range []string{"127.0.0.1:20002:8080", "65532:65532", "70:70", "read_only: true", "no-new-privileges:true", "- ALL", "pull_policy: never", "internal: true",
		"$$HOME", "log_min_error_statement=panic", "log_error_verbosity=terse", "COMPOSE_FILE: ${B_COMPOSE_FILE}", "PATH: ${B_PATH}", "DB_PASSWORD: ${B_DB_PASSWORD}", "service_healthy", "mem_limit: 256m", "mem_limit: 128m"} {
		if !strings.Contains(in.Compose, want) {
			t.Errorf("%q is missing in\n%s", want, in.Compose)
		}
	}
	if strings.Contains(in.Compose, appDBPassword) || strings.Contains(in.Compose, "privileged:") && !strings.Contains(in.Compose, "no-new-privileges") {
		t.Error("the Compose file holds the password")
	}
	var names []string
	for _, e := range in.Env {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"DB_PASSWORD", "B_COMPOSE_FILE", "B_DB_PASSWORD", "B_PATH", "B_DATABASE_URL"}) {
		t.Errorf("variables: %v", names)
	}
	both := AppPlan{Name: "shop", Ports: [2]int{20001, 20002}, Limits: config.Limits,
		Versions: []AppVersion{{Image: 1, Config: appConfig(nil)}, {Image: 2, Slot: 1, Config: appConfig(nil)}}}
	if in, err = both.Render(true); err != nil || in.Limits.MemoryMB != 512+384 || in.Limits.Tasks != 500+308 {
		t.Errorf("%+v %v", in.Limits, err)
	}
}

func TestCheckApp(t *testing.T) {
	for field, change := range map[string]func(*apigen.AppConfig){
		"config.image":            func(c *apigen.AppConfig) { c.Image = "shop:1 --privileged" },
		"config.registry_user":    func(c *apigen.AppConfig) { c.RegistryUser = "me\nroot" },
		"config.folder":           func(c *apigen.AppConfig) { c.Folder = "../../etc" },
		"config.dockerfile":       func(c *apigen.AppConfig) { c.Dockerfile = "/etc/passwd" },
		"config.package":          func(c *apigen.AppConfig) { c.Package = "./cmd; id" },
		"config.health_path":      func(c *apigen.AppConfig) { c.HealthPath = "@evil.test/" },
		"config.port":             func(c *apigen.AppConfig) { c.Port = 0 },
		"config.commands.start":   func(c *apigen.AppConfig) { c.Commands.Start = []string{"a\x00b"} },
		"config.commands.migrate": func(c *apigen.AppConfig) { c.Commands.Migrate = []string{""} },
		"config.commands.backup":  func(c *apigen.AppConfig) { c.Commands.Backup = slices.Repeat([]string{"x"}, 33) },
		"config.commands.restore": func(c *apigen.AppConfig) { c.Commands.Restore = []string{"a\nb"} },
		"config.volumes":          func(c *apigen.AppConfig) { c.Volumes = []apigen.AppVolume{{Name: "x", Path: "/data:/etc"}} },
		"config.limits.memory_mb": func(c *apigen.AppConfig) { c.Database, c.Limits.MemoryMb = true, 256 },
		"config.limits.tasks":     func(c *apigen.AppConfig) { c.Limits.Tasks = 64 },
		"config":                  func(c *apigen.AppConfig) { c.Limits.CPUPercent = 1 },
	} {
		err := CheckApp("shop", appConfig(change), nil)
		if wrong, ok := errors.AsType[*AppFieldError](err); !ok || wrong.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	for field, change := range map[string]func(c *apigen.AppConfig, path string){
		"config.folder": func(c *apigen.AppConfig, path string) { c.Folder = path }, "config.dockerfile": func(c *apigen.AppConfig, path string) { c.Dockerfile = path },
		"config.package": func(c *apigen.AppConfig, path string) { c.Package = "./" + path },
	} {
		for path, fine := range map[string]bool{"--privileged": false, "cmd/-o": false, "cmd/my-app": true} {
			err := CheckApp("shop", appConfig(func(c *apigen.AppConfig) { change(c, path) }), nil)
			if wrong, ok := errors.AsType[*AppFieldError](err); fine != (err == nil) || !fine && (!ok || wrong.Field != field) {
				t.Errorf("%s %s: %v", field, path, err)
			}
		}
	}
	for _, path := range []string{"/", "data", "/tmp", "/tmp/x", "/proc", "/a/../etc", "/a/", "//a", "/$HOME", "/a b"} {
		if checkAppVolumes([]apigen.AppVolume{{Name: "x", Path: path}}) == nil {
			t.Errorf("volume at %q", path)
		}
	}
	for _, two := range [][]apigen.AppVolume{{{Name: "x", Path: "/a"}, {Name: "x", Path: "/b"}}, {{Name: "x", Path: "/a"}, {Name: "y", Path: "/a/b"}}} {
		if checkAppVolumes(two) == nil {
			t.Errorf("volumes %v", two)
		}
	}
	for name, env := range map[string][]ops.Env{
		"name": {{Name: "A=B", Value: "x"}}, "line": {{Name: "A", Value: "x\ny"}}, "twice": {{Name: "A"}, {Name: "A"}}, "database": {{Name: "DATABASE_URL", Value: "x"}},
		"long": {{Name: strings.Repeat("A", 121)}}, "many": make([]ops.Env, MaxAppEnv+1),
	} {
		if err := CheckApp("shop", appConfig(func(c *apigen.AppConfig) { c.Database = true }), env); err == nil {
			t.Errorf("variables: %s", name)
		}
	}
	if err := CheckApp("shop", appConfig(withDatabase), []ops.Env{{Name: "A", Value: "$x"}}); err != nil {
		t.Error(err)
	}
}
