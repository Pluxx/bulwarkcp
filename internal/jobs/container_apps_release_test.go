package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/store/db"
)

const emptied = "run database rm -rf -- /var/lib/postgresql/18"

func (s *appServer) update() error { return s.job(AppUpdate, AppReleaseArgs{SiteID: s.site.ID}) }

func (s *appServer) wanted(change func(*apigen.AppConfig)) *AppWanted {
	return &AppWanted{Config: appConfig(change), Env: []ops.Env{{Name: "TOKEN", Value: appSecretNext}}, Registry: appRegistryKey}
}

func TestUpdateWithoutData(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.want("fetch 2", "start a:r1 b:r2", "site b", "start b:r2", "prune 1 2")
	s.state(2, StackActive, "ready", "live")
	if s.app.Slot != 1 || strings.Contains(s.stack().Compose, "app-a") {
		t.Errorf("slot %d, %s", s.app.Slot, s.stack().Compose)
	}
	s.imageID = "sha256:newest"
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.want("fetch 3", "start a:r3 b:r2", "site a", "start a:r3", "prune 1 2 3")
}

// A database alone is no reason for a pause: the new release starts beside the old one. Nothing of the database changes for a failure.
func TestUpdateBesideTheDatabase(t *testing.T) {
	s := newAppServer(t, func(c *apigen.AppConfig) { c.Database = true })
	s.live()
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.want("fetch 2", "start a:r1 b:r2 database", "site b", "start b:r2 database", "prune 1 2")
	s.sick[0] = true
	s.imageID = "sha256:newest"
	wantError(t, s.update(), "Release 2 is back")
	s.want("fetch 3", "start a:r3 b:r2 database", "start b:r2 database", "site b", "prune 1 2")

	s.sick[0] = false
	more := s.wanted(func(c *apigen.AppConfig) { c.Database, c.Limits.MemoryMb = true, 2048 }) // the database gets more memory, so it restarts
	if err := s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: more}); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "start database", "dump 2", "write a:r2 database", "start a:r2 database", "site a", "prune 1 2 4")
}

func TestRemovedVolumeIsKnown(t *testing.T) {
	s := newAppServer(t, func(c *apigen.AppConfig) { c.Volumes = []apigen.AppVolume{{Name: "files", Path: "/data"}} })
	s.live()
	if err := s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: s.wanted(nil)}); err != nil {
		t.Fatal(err)
	}
	if names, err := AppVolumes(t.Context(), s.r.Store.Queries, s.site.ID); err != nil || !slices.Equal(names, []string{"files"}) {
		t.Errorf("%v %v", names, err)
	}
}

func TestNothingNewToUpdate(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	s.imageID = "sha256:new"
	if err := s.update(); err != nil || !strings.Contains(s.r.Result, "already") {
		t.Fatal(err, s.r.Result)
	}
	s.want("fetch 2", "prune 1")
	s.state(1, StackActive, "live")
}

func TestUpdateWithData(t *testing.T) {
	s := newAppServer(t, withDatabase)
	if err := s.job(AppCreate, AppReleaseArgs{SiteID: s.site.ID}); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "write a:r1 database", "fetch 1", "write database", "stop", "pull", emptied, "start database",
		"write a:r1 database", "run a /app migrate", "start a:r1 database", "site a", "prune 1")
	s.imageID = "sha256:newer"
	planStack(t, s.r, s.stack())
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.want("fetch 2", "site maintenance", "backup", "start database", "dump 1",
		"write b:r2 database", "run b /app migrate", "start b:r2 database", "site b", "prune 1 2")
	s.state(2, StackActive, "ready", "live")
	row, _ := s.r.Store.GetAppRelease(t.Context(), db.GetAppReleaseParams{SiteID: s.site.ID, Number: 1})
	if row.DumpSize != 7 {
		t.Errorf("dump: %+v", row)
	}
}

// A customer can read the error and the log of the job.
func TestFailedBackupNamesNoStorage(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.live()
	planStack(t, s.r, s.stack())
	s.fail["backup"] = errors.New(`unable to open config file: Head "https://backup.test/x/config"`)
	err := s.update()
	wantError(t, err, "Release 2 did not go live", "the backup before the update failed")
	lines, logErr := s.r.Store.JobLog(t.Context(), s.r.Job.ID)
	stack := s.stack()
	if text := fmt.Sprint(err, lines, stack.LastError); logErr != nil || strings.Contains(text, "backup.test") {
		t.Errorf("%s %v", text, logErr)
	}
}

// Every step of an update can fail. The old release comes back with what belongs to it, and the dump only if the new one may have
// changed the database.
func TestFailedUpdateGoesBack(t *testing.T) {
	back := []string{"start a:r1 database", "site a", "prune 1"}
	withDump := append([]string{"start database", "load 1"}, back...)
	begun := []string{"fetch 2", "site maintenance", "start database", "dump 1", "write b:r2 database", "run b /app migrate", "start b:r2 database"}
	for _, c := range []struct {
		name  string
		steps []string
		after []string
	}{
		{"fetch 2", begun[:1], []string{"prune 1"}},
		{"site maintenance", begun[:2], back},
		{"start database", begun[:3], back},
		{"dump 1", begun[:4], back},
		{"write b:r2 database", begun[:5], withDump},
		{"run b /app migrate", begun[:6], withDump},
		{"start b:r2 database", begun, withDump},
	} {
		for _, canceled := range []bool{false, true} {
			t.Run(c.name, func(t *testing.T) {
				s := newAppServer(t, withDatabase)
				s.live()
				var err error
				if canceled {
					err = s.canceledAt(c.name, AppUpdate, AppReleaseArgs{SiteID: s.site.ID})
					wantError(t, err, "canceled", "Release 2 did not go live")
				} else {
					s.fail[c.name] = errors.New("disk full, " + appSecret)
					s.during[c.steps[len(c.steps)-1]] = func() {}
					if c.name == "start database" { // only the first time
						s.fail = map[string]error{}
						s.during[c.name] = func() { s.mu.Lock(); s.noDB = true; s.mu.Unlock() }
						s.during["start a:r1 database"] = func() { s.mu.Lock(); s.noDB = false; s.mu.Unlock() }
					}
					err = s.update()
					wantError(t, err, "Release 2 did not go live")
				}
				s.want(append(slices.Clone(c.steps), c.after...)...)
				s.state(1, StackActive, "live", "failed")
				s.noSecrets(err)
				if s.app.DatabaseReady != 1 || s.app.Slot != 0 {
					t.Errorf("%+v", s.app)
				}
			})
		}
	}
}

func TestFailedMigrationAndHealthCheck(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.live()
	s.fail["run b /app migrate"] = exitCode(3)
	err := s.update()
	wantError(t, err, "exit code 3", "Release 1 is back")
	s.state(1, StackActive, "live", "failed")
	s.noSecrets(err)

	delete(s.fail, "run b /app migrate")
	s.sick[1] = true
	s.steps = nil
	wanted := s.wanted(func(c *apigen.AppConfig) { withDatabase(c); c.UploadMb = 999 })
	err = s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Wanted: wanted, Reuse: true})
	wantError(t, err, "status 500")
	s.want("site maintenance", "start database", "dump 1", "write b:r1 database", "run b /app migrate", "start b:r1 database",
		"start database", "load 1", "start a:r1 database", "site a", "prune 1")
	s.noSecrets(err)
	env, _ := OpenAppEnv(s.r.Box, s.site.ID, s.app.EnvEnc)
	site, _ := s.r.Store.GetSite(t.Context(), s.site.ID)
	if env[0].Value != appSecret || strings.Contains(s.app.Config, "999") || strings.Contains(site.Config, "999") {
		t.Errorf("the settings of the failed release stayed: %v %s", env, s.app.Config)
	}
}

func TestFailedHealthCheckBesideTheOldRelease(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	s.sick[1] = true
	err := s.update()
	wantError(t, err, "status 500", "Release 1 is back")
	s.want("fetch 2", "start a:r1 b:r2", "start a:r1", "site a", "prune 1")
	s.state(1, StackActive, "live", "failed")
}

func TestSiteRefusesTheNewRelease(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	s.fail["site b"] = errors.New("nginx: disk full")
	err := s.update()
	wantError(t, err, "nginx: disk full", "Release 1 is back")
	s.want("fetch 2", "start a:r1 b:r2", "site b", "start a:r1", "site a", "prune 1")
	s.state(1, StackActive, "live", "failed")
	if s.app.Slot != 0 || strings.Contains(s.stack().Compose, "app-b") {
		t.Errorf("%+v", s.app)
	}
}

func TestOldReleaseDoesNotComeBack(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.live()
	s.fail["run b /app migrate"], s.fail["load 1"] = errors.New("no"), errors.New("unreadable")
	err := s.update()
	wantError(t, err, "failed, too", "unreadable")
	s.want("fetch 2", "site maintenance", "start database", "dump 1", "write b:r2 database", "run b /app migrate", "start database", "load 1", "site maintenance", "prune 1")
	s.state(1, StackFailed, "live", "failed")
}

// The folder of a database that was cut off while it was made would keep it broken for good.
func TestFirstReleaseFails(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.noDB = true
	err := s.job(AppCreate, AppReleaseArgs{SiteID: s.site.ID})
	wantError(t, err, "the database did not start")
	s.want("site maintenance", "write a:r1 database", "fetch 1", "write database", "stop", "pull", emptied, "start database", "delete", "site maintenance")
	s.state(0, StackFailed, "failed")
	s.noSecrets(err)

	// The next try begins from nothing, and its migration fails. The database was healthy, so its data stays.
	s.noDB = false
	s.fail["run a /app migrate"] = exitCode(1)
	wantError(t, s.update(), "exit code 1")
	s.want("site maintenance", "write a:r2 database", "fetch 2", "write database", "stop", "pull", emptied, "start database", "write a:r2 database", "run a /app migrate", "stop", "site maintenance")
	s.state(0, StackFailed, "failed", "failed")

	delete(s.fail, "run a /app migrate")
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "write a:r3 database", "fetch 3", "start database", "write a:r3 database", "run a /app migrate", "start a:r3 database", "site a", "prune 3")
	s.state(3, StackActive, "failed", "failed", "live")
}

func TestWipeThatFailsStopsTheRelease(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.fail[emptied] = exitCode(1)
	wantError(t, s.job(AppCreate, AppReleaseArgs{SiteID: s.site.ID}), "empty the folder of the database")
	s.want("site maintenance", "write a:r1 database", "fetch 1", "write database", "stop", "pull", emptied, "delete", "site maintenance")
}

func TestVolumeOutlivesAFailedRelease(t *testing.T) {
	s := newAppServer(t, func(c *apigen.AppConfig) { c.Volumes = []apigen.AppVolume{{Name: "files", Path: "/data"}} })
	s.live()
	s.fail["start b:r2"] = errors.New("no memory")
	wantError(t, s.update(), "no memory")
	s.want("fetch 2", "site maintenance", "stop", "write b:r2", "start b:r2", "start a:r1", "site a", "prune 1")
	for _, volumes := range s.agent.inputs("stack.apply", "app_volumes") {
		if list, _ := volumes.([]any); len(list) != 1 || list[0] != "data-files" {
			t.Errorf("volumes: %v", volumes)
		}
	}
	if s.agent.count("stack.delete") != 0 || s.agent.count("stack.dump") != 0 {
		t.Error("the volume of a live app was deleted")
	}
}

// A database that was healthy once is never emptied, whatever happens to it later.
func TestDatabaseThatBreaksLater(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.live()
	s.noDB = true
	wantError(t, s.update(), "the database did not start")
	if s.agent.count("stack.run") != 2 || s.agent.count("stack.delete") != 0 { // emptied once before its first start, then migrated
		t.Error("the data of the database was deleted")
	}
}

func TestStoppedAppIsUpdated(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	if err := s.job(AppControl, AppControlArgs{SiteID: s.site.ID, Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "stop")
	s.sick[1] = true
	wantError(t, s.update(), "status 500")
	s.want("fetch 2", "site maintenance", "stop", "write b:r2", "start b:r2", "stop", "write a:r1", "site maintenance", "prune 1")
	s.state(1, StackStopped, "live", "failed")
}

func TestSettingsOfAnApp(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	args := AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: s.wanted(func(c *apigen.AppConfig) { c.UploadMb, c.Streaming = 999, true })}
	if err := s.job(AppSettings, args); err != nil {
		t.Fatal(err)
	}
	s.want("start a:r1 b:r1", "site b", "start b:r1", "prune 1 2")
	s.state(2, StackActive, "ready", "live")
	site, _ := s.r.Store.GetSite(t.Context(), s.site.ID)
	env, _ := OpenAppEnv(s.r.Box, s.site.ID, s.app.EnvEnc)
	if !strings.Contains(site.Config, `"upload_mb":999`) || !strings.Contains(s.app.Config, "999") || env[0].Value != appSecretNext {
		t.Errorf("%s %s %v", site.Config, s.app.Config, env)
	}

	// Back to the release from before, with its own settings.
	if err := s.job(AppActivate, AppReleaseArgs{SiteID: s.site.ID, Activate: 1, OwnEnv: true}); err != nil {
		t.Fatal(err)
	}
	s.want("start a:r1 b:r1", "site a", "start a:r1", "prune 1 2")
	s.state(1, StackActive, "live", "ready")
	if env, _ = OpenAppEnv(s.r.Box, s.site.ID, s.app.EnvEnc); env[0].Value != appSecret {
		t.Errorf("%v", env)
	}
}

func TestGoingBackWithTheDatabase(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.live()
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.steps = nil
	if err := s.job(AppActivate, AppReleaseArgs{SiteID: s.site.ID, Activate: 1, LoadDump: true}); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "start database", "dump 2", "load 1", "write a:r1 database", "start a:r1 database", "site a", "prune 1 2")
	s.state(1, StackActive, "live", "ready")

	s.sick[1] = true
	wantError(t, s.job(AppActivate, AppReleaseArgs{SiteID: s.site.ID, Activate: 2}), "Release 1 is back")
	s.want("site maintenance", "start database", "dump 3", "write b:r2 database", "start b:r2 database", "start database", "load 3", "start a:r1 database", "site a", "prune 1 2")
	s.state(1, StackActive, "live", "ready") // the older one is as good as it was
}

// migrated has release 2 live, and the database from before its migration saved as that of release 1. Then it goes back to 1 as it is.
func migrated(t *testing.T) *appServer {
	t.Helper()
	s := newAppServer(t, withDatabase)
	s.live()
	if err := errors.Join(s.update(), s.job(AppActivate, AppReleaseArgs{SiteID: s.site.ID, Activate: 1})); err != nil {
		t.Fatal(err)
	}
	s.state(1, StackActive, "live", "ready")
	s.steps = nil
	return s
}

// Whoever switches between releases must not lose the database from before a migration.
func TestSwitchingKeepsSavedDatabases(t *testing.T) {
	s := migrated(t)
	forward := AppReleaseArgs{SiteID: s.site.ID, Activate: 2}
	switched := []string{"site maintenance", "start database", "dump 3", "write b:r2 database", "start b:r2 database"}
	if err := s.job(AppActivate, forward); err != nil {
		t.Fatal(err)
	}
	s.want(append(slices.Clone(switched), "site b", "prune 1 2")...) // the prune deletes number 3
	if err := s.job(AppActivate, AppReleaseArgs{SiteID: s.site.ID, Activate: 1, LoadDump: true}); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "start database", "dump 2", "load 1", "write a:r1 database", "start a:r1 database", "site a", "prune 1 2") // today's data stays available
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.want("fetch 4", "site maintenance", "start database", "dump 1", "write b:r4 database", "run b /app migrate", "start b:r4 database", "site b", "prune 1 2 4")
	s.state(4, StackActive, "ready", "ready", "live")

	back := []string{"start database", "load 3", "start a:r1 database", "site a", "prune 1 2"}
	s = migrated(t)
	wantError(t, s.canceledAt("start b:r2 database", AppActivate, forward), "canceled", "Release 1 is back")
	s.want(append(slices.Clone(switched), back...)...)

	s = migrated(t)
	s.killedAt("start b:r2 database", AppActivate, forward)
	wantError(t, s.recovered(), "the panel was restarted", "Release 1 is back")
	s.want(back...)
	s.state(1, StackActive, "live", "ready")

	s = migrated(t)
	s.fail["start b:r2 database"], s.fail["load 3"] = errors.New("no"), errors.New("unreadable")
	wantError(t, s.job(AppActivate, forward), "failed, too")
	s.want(append(slices.Clone(switched), "start database", "load 3", "site maintenance")...) // the copy is still there
}

// Every build can write to the cache, and so change what later ones make of good code.
func TestCacheOfBuilds(t *testing.T) {
	s := newAppServer(t, func(c *apigen.AppConfig) { c.Source, c.Image = apigen.AppConfigSourceGit, "" })
	built := func(what string, fresh bool, job func() error) {
		t.Helper()
		s.steps, s.imageID = nil, "sha256:"+what
		err := job()
		if failed := strings.HasPrefix(what, "failed"); failed != (err != nil) {
			t.Fatal(what, err)
		}
		at := slices.IndexFunc(s.steps, func(step string) bool { return strings.Contains(step, "build ") })
		if at < 0 || strings.HasPrefix(s.steps[at], "fresh ") != fresh {
			t.Errorf("%s: %v", what, s.steps)
		}
	}
	settings := func(change func(*apigen.AppConfig)) func() error {
		wanted := s.wanted(func(c *apigen.AppConfig) {
			c.Source, c.Image = apigen.AppConfigSourceGit, ""
			change(c)
		})
		return func() error {
			return s.job(AppSource, AppReleaseArgs{SiteID: s.site.ID, Wanted: wanted})
		}
	}
	forget := func(number int64) {
		t.Helper()
		if err := s.job(AppForget, AppForgetArgs{SiteID: s.site.ID, Number: number}); err != nil {
			t.Fatal(err)
		}
	}
	built("first", true, func() error { return s.job(AppCreate, AppReleaseArgs{SiteID: s.site.ID}) })
	built("second", false, s.update)
	built("asked", true, func() error { return s.job(AppUpdate, AppReleaseArgs{SiteID: s.site.ID, Fresh: true}) })
	forget(2) // its build went with the old cache
	built("after an older one", false, s.update)
	built("with the cache", false, s.update)
	forget(4) // release 5 was built with what this one left
	built("after a bad one", true, s.update)
	built("as usual", false, s.update)
	built("folder", true, settings(func(c *apigen.AppConfig) { c.Folder = "shop" }))
	built("same folder", false, settings(func(c *apigen.AppConfig) { c.Folder, c.Package = "shop", "./cmd/shop" }))
	built("own Dockerfile", true, settings(func(c *apigen.AppConfig) { c.Folder, c.Dockerfile = "shop", "Dockerfile" }))
	execSQL(t, s.r.Deps, "UPDATE git_deploys SET ref = 'next'")
	built("branch", true, s.update)
	execSQL(t, s.r.Deps, "UPDATE git_deploys SET repository = 'git@example.com:other/shop.git'")
	s.fail["fresh build 12 of next"], s.fail["build 14 of next"] = errors.New("exit 1"), errors.New("exit 1")
	built("failed in another repository", true, s.update)
	built("after a failed fresh one", true, s.update) // perhaps the old cache was still there
	built("failed with the cache", false, s.update)
	built("after a failed one", false, s.update)
	forget(14) // a failed build has written to the cache, too
	built("after a bad one that failed", true, s.update)
}

// The registry may be out of reach while the server has the image already. If it has not, the error says both.
func TestImageOfTheDatabase(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.fail["pull"] = errors.New("registry out of reach")
	s.live()

	s = newAppServer(t, withDatabase)
	s.fail["pull"], s.fail[emptied] = errors.New("registry out of reach"), exitCode(125)
	wantError(t, s.job(AppCreate, AppReleaseArgs{SiteID: s.site.ID}), "exit code 125", "registry out of reach")
}

func TestDatabaseComesAndGoes(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	if err := s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: s.wanted(func(c *apigen.AppConfig) { c.Database = true })}); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "stop", "write database", "stop", "pull", emptied, "start database", "write b:r1 database", "start b:r1 database", "site b", "prune 1 2")
	s.state(2, StackActive, "ready", "live")
	first := s.app.DatabaseEnc
	if s.app.DatabaseReady != 1 || len(first) == 0 {
		t.Fatalf("%+v", s.app)
	}
	off := AppReleaseArgs{SiteID: s.site.ID, Reuse: true, DeleteDatabase: true, Wanted: s.wanted(nil)}
	s.fail[emptied] = exitCode(1)
	wantError(t, s.job(AppSettings, off), "release 3 is live, but the deletion of its database is not finished")
	s.state(3, StackActive, "ready", "live") // nobody can go back to the one with the database
	if s.app.DatabaseDoomed != 1 {
		t.Error("nobody knows that the data is still there")
	}
	s.steps = nil
	wantError(t, s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: s.wanted(func(c *apigen.AppConfig) { c.Database = true })}), "must be deleted first")
	s.want("write a:r1 database", "pull", emptied, "start a:r1", "prune 1 3 and all dumps")
	s.state(3, StackActive, "ready", "live")
	delete(s.fail, emptied)
	if err := s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: s.wanted(func(c *apigen.AppConfig) { c.Database = true })}); err != nil {
		t.Fatal(err)
	}
	s.want("write a:r1 database", "pull", emptied, "start a:r1", "prune 1 3 and all dumps", // the old data goes first
		"site maintenance", "stop", "write database", "stop", "pull", emptied, "start database", "write b:r1 database", "start b:r1 database", "site b", "prune 1 3 4")
	if err := s.job(AppSettings, off); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "stop", "write a:r1", "start a:r1", "site a", "write a:r1 database", "pull", emptied, "start a:r1", "prune 1 3 5 and all dumps")
	if rows, _ := s.r.Store.ListAppReleases(t.Context(), s.site.ID); slices.ContainsFunc(rows, func(r db.AppRelease) bool { return r.DumpSize != 0 }) {
		t.Error("a release still offers its dump")
	}
	s.state(5, StackActive, "ready", "ready", "live")
	if s.app.DatabaseReady != 0 || s.app.DatabaseDoomed != 0 || string(s.app.DatabaseEnc) == "" {
		t.Errorf("%+v", s.app)
	}
}

// Whatever the app does next finishes the deletion of a database. A failed copy counts as much as the data.
func TestDeletionOfADatabaseIsTriedAgain(t *testing.T) {
	for _, step := range []string{emptied, "prune 1 2 without dump 1 and all dumps"} {
		s := newAppServer(t, withDatabase)
		s.live()
		s.fail[step] = errors.New("disk full, " + appSecret)
		err := s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Reuse: true, DeleteDatabase: true, Wanted: s.wanted(nil)})
		wantError(t, err, "release 2 is live, but")
		s.noSecrets(err)
		s.steps = nil
		control := func() error {
			return s.job(AppControl, AppControlArgs{SiteID: s.site.ID, Action: "restart"})
		}
		if err := control(); err != nil {
			t.Fatal(err)
		}
		retry := []string{"write b:r1 database", "pull", emptied, "start b:r1", "prune 1 2 without dump 1 and all dumps"}
		s.want(append([]string{"write b:r1", "restart", "site b"}, retry...)...)
		s.fail = map[string]error{}
		planStack(t, s.r, s.stack())
		if err := s.job("stack.backup", StackBackupArgs{StackID: s.app.StackID}); err != nil {
			t.Fatal(err)
		}
		s.want(append(slices.Clone(retry), "backup")...) // or the data would be in it
		if err := control(); err != nil {
			t.Fatal(err)
		}
		s.want("write b:r1", "restart", "site b")
		s.state(2, StackActive, "live")
	}
}

// Before the first release nothing but the folder of the database is there. The next database must not find it.
func TestDatabaseOfAnAppWithoutARelease(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.fail["run a /app migrate"] = exitCode(3)
	wantError(t, s.job(AppCreate, AppReleaseArgs{SiteID: s.site.ID}), "exit code 3")
	s.state(0, StackFailed, "failed")
	for _, change := range []func(*apigen.AppConfig){nil, func(c *apigen.AppConfig) { c.Database = true }} {
		if err := s.r.Store.Tx(t.Context(), func(q *db.Queries) error { return StoreAppSettings(t.Context(), q, s.r.Box, s.app, *s.wanted(change)) }); err != nil {
			t.Fatal(err)
		}
		s.state(0, StackFailed, "failed")
		if s.app.DatabaseDoomed != 1 || s.app.DatabaseReady != 1 {
			t.Errorf("%+v", s.app)
		}
	}
	s.steps = nil
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.want("site maintenance", "write a:r2 database", "fetch 2", "write database", "stop", "pull", emptied, "start database", "write a:r2 database", "start a:r2 database", "site a", "prune 2")
	s.state(2, StackActive, "failed", "live")
	if s.app.DatabaseDoomed != 0 || s.app.DatabaseReady != 1 {
		t.Errorf("%+v", s.app)
	}
}

// People may protect a site while a release is made, or while it goes back.
func TestChangesOfTheSiteMeanwhileStay(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	during := func(domain string) func() {
		return func() {
			execSQL(t, s.r.Deps, "UPDATE sites SET config = json_set(config, '$.domains[1]', ?) WHERE id = ?", domain, s.site.ID)
		}
	}
	stays := func(domain, upload string) {
		t.Helper()
		site, err := s.r.Store.GetSite(t.Context(), s.site.ID)
		if err != nil || !strings.Contains(site.Config, domain) || !strings.Contains(site.Config, `"upload_mb":`+upload) {
			t.Errorf("%s %v", site.Config, err)
		}
	}
	more := AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: s.wanted(func(c *apigen.AppConfig) { c.UploadMb = 999 })}
	s.fail["site b"] = errors.New("nginx: disk full")
	s.during["start a:r1 b:r1"], s.during["site b"] = during("one.test"), during("two.test")
	wantError(t, s.job(AppSettings, more), "Release 1 is back")
	stays("two.test", "256")
	delete(s.fail, "site b")
	s.during["start a:r1 b:r1"] = during("three.test")
	if err := s.job(AppSettings, more); err != nil {
		t.Fatal(err)
	}
	stays("three.test", "999")
}

func TestSecretsOfAnOlderRelease(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	newer := s.wanted(func(c *apigen.AppConfig) { c.Image = "registry.example.com/me/shop:2" })
	if err := s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: newer}); err != nil { // Reuse is wrong for another image
		t.Fatal(err)
	}
	s.want("fetch 2", "start a:r1 b:r2", "site b", "start b:r2", "prune 1 2")
	token := func(want string) {
		t.Helper()
		s.app, _ = s.r.Store.GetApp(t.Context(), s.site.ID)
		if env, err := OpenAppEnv(s.r.Box, s.site.ID, s.app.EnvEnc); err != nil || len(env) != 1 || env[0].Value != want {
			t.Errorf("%v %v", env, err)
		}
	}
	if err := s.job(AppActivate, AppReleaseArgs{SiteID: s.site.ID, Activate: 1}); err != nil {
		t.Fatal(err)
	}
	token(appSecretNext) // the secret was changed since
	if len(s.app.RegistryEnc) != 0 {
		t.Error("the password of the newer registry would go to the older one")
	}
	s.steps = nil
	wantError(t, s.update(), "password of the registry is missing")
	s.want("prune 1 2")
	if err := s.job(AppActivate, AppReleaseArgs{SiteID: s.site.ID, Activate: 2, OwnEnv: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.job(AppActivate, AppReleaseArgs{SiteID: s.site.ID, Activate: 1, OwnEnv: true}); err != nil {
		t.Fatal(err)
	}
	token(appSecret)
}

func TestForgetRelease(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.live()
	if err := errors.Join(s.update(), s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: s.wanted(withDatabase)})); err != nil {
		t.Fatal(err)
	}
	s.steps = nil
	forget := func(number int64) error {
		return s.job(AppForget, AppForgetArgs{SiteID: s.site.ID, Number: number})
	}
	wantError(t, forget(3), "is live")
	s.want()
	s.fail["prune 2 3"] = errors.New("disk full, " + appSecret)
	err := forget(1)
	wantError(t, err, "can't be used any more")
	s.noSecrets(err)
	s.state(3, StackActive, "ready", "live")
	delete(s.fail, "prune 2 3")
	if err := forget(1); err != nil { // again
		t.Fatal(err)
	}
	s.want("prune 2 3", "prune 2 3")
	const withoutDump = "prune 2 3 without dump 2" // release 3 has its image, but its database is nobody's
	s.fail[withoutDump] = errors.New("disk full")
	wantError(t, forget(2), "can't be used any more")
	delete(s.fail, withoutDump)
	if err := forget(2); err != nil || !strings.Contains(s.r.Result, "Another release uses its image") {
		t.Fatal(err, s.r.Result)
	}
	s.want(withoutDump, withoutDump)
	s.state(3, StackActive, "live")
}

func TestPushForAStoppedApp(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	if err := s.job(AppControl, AppControlArgs{SiteID: s.site.ID, Action: "stop"}); err != nil {
		t.Fatal(err)
	}
	s.steps, s.r.Job.UserID, s.r.Job.Actor = nil, nil, "webhook"
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	s.want()
	s.state(1, StackStopped, "live")
}

func TestOnlyTheLastReleasesStay(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	for i := range 7 {
		s.imageID = strings.Repeat("x", i+1)
		if err := s.update(); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.steps[len(s.steps)-1]; got != "prune 4 5 6 7 8" {
		t.Errorf("at the end: %s", got)
	}
	s.state(8, StackActive, "ready", "ready", "ready", "ready", "live")
	for range 5 { // all with the image of release 8
		if err := s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Reuse: true, Wanted: s.wanted(nil)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.steps[len(s.steps)-1]; got != "prune 8 9 10 11 12 13 without dump 8" {
		t.Errorf("at the end: %s", got)
	}
}

func TestBuildFromGit(t *testing.T) {
	s := newAppServer(t, func(c *apigen.AppConfig) { c.Source, c.Image = apigen.AppConfigSourceGit, "" })
	s.live()
	s.r.Job.UserID, s.r.Job.Actor = nil, "webhook"
	s.fail["build 2 of main"] = errors.New("exit 1 in " + appSecret)
	err := s.update()
	wantError(t, err, "could not be built")
	s.noSecrets(err)
	alerts, _ := s.r.Store.ListAlerts(t.Context(), 1<<40)
	if len(alerts) != 1 || alerts[0].Key != DeployAlertKey(s.site.ID) {
		t.Fatalf("alerts: %+v", alerts)
	}
	delete(s.fail, "build 2 of main")
	if err := s.update(); err != nil {
		t.Fatal(err)
	}
	if alerts, _ = s.r.Store.ListAlerts(t.Context(), 1<<40); len(alerts) != 0 {
		t.Errorf("the alert stays: %+v", alerts)
	}
	d, _ := s.r.Store.GetGitDeploy(t.Context(), s.site.ID)
	if d.LastCommit != "c0ffee" || d.LastDeployAt == 0 {
		t.Errorf("%+v", d)
	}
}

// killedAt leaves a job as the end of the worker does: running, with the progress of that moment, and the server in between.
func (s *appServer) killedAt(step, kind string, args AppReleaseArgs) {
	s.t.Helper()
	id := enqueued(s.t, s.r, AppSpec(kind, "Update", s.app, args))
	execSQL(s.t, s.r.Deps, "UPDATE jobs SET state = 'running' WHERE id = ?", id)
	job, err := s.r.Store.GetJob(s.t.Context(), id)
	if err != nil {
		s.t.Fatal(err)
	}
	s.r.Job = job
	s.during[step] = func() { panic("killed") }
	// The step panics inside of the agent's answer, so the state is copied right there instead.
	var progress []byte
	var app db.App
	var stack db.Stack
	var releases []db.AppRelease
	s.during[step] = func() {
		j, _ := s.r.Store.GetJob(s.t.Context(), id)
		progress, stack = j.ArgsEnc, s.stack()
		app, _ = s.r.Store.GetApp(s.t.Context(), s.site.ID)
		releases, _ = s.r.Store.ListAppReleases(s.t.Context(), s.site.ID)
	}
	_ = s.job(kind, args)
	ctx, q := s.t.Context(), s.r.Store.Queries
	err = errors.Join(
		q.SetAppRelease(ctx, db.SetAppReleaseParams{Release: app.Release, Slot: app.Slot, SiteID: app.SiteID}),
		q.SetAppConfig(ctx, db.SetAppConfigParams{Config: app.Config, EnvEnc: app.EnvEnc, RegistryEnc: app.RegistryEnc, DatabaseEnc: app.DatabaseEnc, SiteID: app.SiteID}),
		q.SetAppDatabaseReady(ctx, db.SetAppDatabaseReadyParams{DatabaseReady: app.DatabaseReady, SiteID: app.SiteID}), StoreStack(ctx, q, s.r.Box, stack))
	execSQL(s.t, s.r.Deps, "DELETE FROM app_releases")
	for _, row := range releases {
		execSQL(s.t, s.r.Deps, "INSERT INTO app_releases (site_id, number, image_number, state, config, env_enc, dump_size, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, 1)",
			row.SiteID, row.Number, row.ImageNumber, row.State, row.Config, row.EnvEnc, row.DumpSize)
	}
	if err != nil {
		s.t.Fatal(err)
	}
	execSQL(s.t, s.r.Deps, "UPDATE jobs SET args_enc = ?, state = 'running' WHERE id = ?", progress, id)
	s.steps, s.fail = nil, map[string]error{}
	enqueued(s.t, s.r, AppSpec(AppUpdate, "Update again", s.app, AppReleaseArgs{SiteID: s.site.ID}))
	if err := pickUpInterrupted(ctx, s.r.Deps); err != nil {
		s.t.Fatal(err)
	}
	next, err := q.ClaimJob(ctx, 1<<40)
	if err != nil || next.ID != id || next.Kind != appRecover {
		s.t.Fatalf("another job goes first: %+v %v", next, err)
	}
	s.r.Job = next
}

func (s *appServer) recovered() error {
	raw, err := s.r.Box.Open(argsLabel, s.r.Job.ArgsEnc)
	if err != nil {
		s.t.Fatal(err)
	}
	return handlers[s.r.Job.Kind](s.t.Context(), s.r, raw)
}

func TestKilledWorker(t *testing.T) {
	back := []string{"start a:r1 database", "site a", "prune 1"}
	withDump := append([]string{"start database", "load 1"}, back...)
	for _, c := range []struct {
		at      string
		want    []string
		release int64
		states  []string
	}{
		{"fetch 2", back, 1, []string{"live", "failed"}},
		{"site maintenance", back, 1, []string{"live", "failed"}},
		{"dump 1", back, 1, []string{"live", "failed"}},
		{"run b /app migrate", withDump, 1, []string{"live", "failed"}},
		{"start b:r2 database", withDump, 1, []string{"live", "failed"}},
		{"site b", []string{"site b", "start b:r2 database", "prune 1 2"}, 2, []string{"ready", "live"}},
	} {
		t.Run(c.at, func(t *testing.T) {
			s := newAppServer(t, withDatabase)
			s.live()
			s.killedAt(c.at, AppUpdate, AppReleaseArgs{SiteID: s.site.ID})
			err := s.recovered()
			if c.release == 1 {
				wantError(t, err, "the panel was restarted", "Release 1 is back")
			} else if err != nil {
				t.Error(err)
			}
			s.want(c.want...)
			s.state(c.release, StackActive, c.states...)
		})
	}
}

func TestKilledDuringTheFirstRelease(t *testing.T) {
	s := newAppServer(t, withDatabase)
	s.killedAt("start database", AppCreate, AppReleaseArgs{SiteID: s.site.ID})
	wantError(t, s.recovered(), "the panel was restarted")
	s.want("delete", "site maintenance")
	s.state(0, StackFailed, "failed")

	// The mark is there before anything can write to the database.
	s = newAppServer(t, withDatabase)
	s.killedAt("run a /app migrate", AppCreate, AppReleaseArgs{SiteID: s.site.ID})
	wantError(t, s.recovered(), "the panel was restarted")
	s.want("stop", "site maintenance")
}

func TestRecoveryGivesUp(t *testing.T) {
	s := newAppServer(t, nil)
	id := enqueued(t, s.r, AppSpec(AppUpdate, "Update", s.app, AppReleaseArgs{SiteID: s.site.ID, Tries: maxAppTries}))
	execSQL(t, s.r.Deps, "UPDATE jobs SET state = 'running' WHERE id = ?", id)
	if err := pickUpInterrupted(t.Context(), s.r.Deps); err != nil {
		t.Fatal(err)
	}
	if job, _ := s.r.Store.GetJob(t.Context(), id); job.State != "running" || s.stack().State != StackFailed {
		t.Errorf("job %s, stack %s", job.State, s.stack().State)
	}
}

// An open release would look like an update that never ends.
func TestNoReleaseStaysOpen(t *testing.T) {
	for name, full := range map[string][2]string{
		"volumes":  {"INSERT ON settings", "NEW.key LIKE 'app.volumes%'"},
		"progress": {"UPDATE OF args_enc ON jobs", "true"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newAppServer(t, func(c *apigen.AppConfig) { c.Volumes = []apigen.AppVolume{{Name: "files", Path: "/data"}} })
			s.live()
			id := enqueued(t, s.r, AppSpec(AppUpdate, "Update", s.app, AppReleaseArgs{SiteID: s.site.ID}))
			execSQL(t, s.r.Deps, "UPDATE jobs SET state = 'running' WHERE id = ?", id)
			job, err := s.r.Store.GetJob(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			s.r.Job = job
			execSQL(t, s.r.Deps, "DELETE FROM settings WHERE key LIKE 'app.volumes%'")
			defer diskFull(t, s.r.Deps, full[0], full[1])()
			wantError(t, s.update(), "nothing was changed", "disk is full")
			s.want()
			s.state(1, StackActive, "live", "failed")
		})
	}
	s := newAppServer(t, nil)
	s.live()
	s.imageID = "sha256:new" // the same as that of the first
	free := diskFull(t, s.r.Deps, "DELETE ON app_releases", "true")
	wantError(t, s.update(), "disk is full")
	free()
	s.state(1, StackActive, "live", "failed")

	open := func(s *appServer) {
		s.live()
		execSQL(t, s.r.Deps, "INSERT INTO app_releases (site_id, number, image_number, state, config, created_at) VALUES (?, 2, 2, 'working', '{}', 1)", s.site.ID)
	}
	for tries, state := range map[int]string{0: StackActive, maxAppTries: StackActive} { // the worker ended before it could note the number
		s := newAppServer(t, nil)
		open(s)
		id := enqueued(t, s.r, AppSpec(AppUpdate, "Update", s.app, AppReleaseArgs{SiteID: s.site.ID, Tries: tries}))
		execSQL(t, s.r.Deps, "UPDATE jobs SET state = 'running' WHERE id = ?", id)
		if err := pickUpInterrupted(t.Context(), s.r.Deps); err != nil {
			t.Fatal(err)
		}
		if tries == 0 {
			wantError(t, s.job(appRecover, AppReleaseArgs{SiteID: s.site.ID, Tries: 1}), "before this change began")
		}
		s.want()
		s.state(1, state, "live", "failed")
	}
}

func TestRepositoryOfTheLiveRelease(t *testing.T) {
	s := newAppServer(t, func(c *apigen.AppConfig) { c.Source, c.Image = apigen.AppConfigSourceGit, "" })
	branch := func(name string) { execSQL(t, s.r.Deps, "UPDATE git_deploys SET ref = ?", name) }
	changed := func(want bool) {
		t.Helper()
		if got, err := RepositoryChanged(t.Context(), s.r.Store.Queries, s.site.ID); err != nil || got != want {
			t.Errorf("got %t %v, want %t", got, err, want)
		}
	}
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		s.imageID += "r" // each build is another image
	}
	changed(false) // nothing is known yet
	do(s.job(AppCreate, AppReleaseArgs{SiteID: s.site.ID}))
	changed(false)
	branch("next")
	changed(true)
	do(s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Limits: &apigen.Limits{MemoryMb: 600, CPUPercent: 100, Tasks: 400}}))
	changed(true) // new limits build nothing
	s.fail["fresh build 3 of next"] = errors.New("exit 1")
	wantError(t, s.update(), "could not be built")
	changed(true)
	do(s.update())
	changed(false)
	do(s.job(AppActivate, AppReleaseArgs{SiteID: s.site.ID, Activate: 1}))
	changed(false) // somebody preferred the old code to that of the branch, so new settings must not bring it back
	branch("main")
	changed(true)
	s.fail["site a"], s.fail["site b"] = errors.New("nginx is broken"), errors.New("nginx is broken")
	if err := s.update(); err == nil {
		t.Fatal("the release went live")
	}
	changed(true) // it was live for a moment only
	clear(s.fail)
	s.imageID = "sha256:same"
	do(s.update())
	branch("copy")
	s.imageID = "sha256:same"
	do(s.update())
	if s.r.Result != "The newest version runs already." {
		t.Errorf("result: %q", s.r.Result)
	}
	changed(false)
	do(s.job(AppSettings, AppReleaseArgs{SiteID: s.site.ID, Wanted: s.wanted(func(c *apigen.AppConfig) { c.Source, c.Image = apigen.AppConfigSourceImage, "ghcr.io/me/shop:1" })}))
	branch("later")
	changed(false) // it runs an image
}

func TestStoredReleaseSurvivesAFullDisk(t *testing.T) {
	s := newAppServer(t, nil)
	s.live()
	free := diskFull(t, s.r.Deps, "UPDATE OF release ON apps", "NEW.release = 2")
	defer free()
	wantError(t, s.update(), "disk is full", "Release 1 is back")
	s.state(1, StackActive, "live", "failed")
	var config apigen.AppConfig
	if err := json.Unmarshal([]byte(s.app.Config), &config); err != nil || config.Image == "" {
		t.Error(err, config)
	}
}
