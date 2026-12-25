package jobs

import (
	"strings"
	"testing"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func TestInstallsApp(t *testing.T) {
	r, agent := newRun(t)
	if err := features.Set(t.Context(), r.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
	site := newSite(t, r, "shop")
	setup := AppSetup{App: "typo3", Title: "Shop", User: "dana", Email: "dana@example.com", Password: chosenPassword}
	agent.on("site.app_install", func(map[string]any) (any, error) {
		if envOf(t, r, site.ID)["DB_NAME"] != "shop" {
			t.Error("installed before the database was ready")
		}
		return nil, proto.Errorf("failed", "packagist.org does not answer")
	})
	err := call(t, r, "site.create", SiteCreateArgs{SiteID: site.ID, Database: "mariadb", Setup: &setup})
	if err == nil || !strings.Contains(err.Error(), "packagist.org does not answer") {
		t.Fatalf("got %v", err)
	}
	if got, _ := r.Store.GetSite(t.Context(), site.ID); got.State != "active" || got.LastError != err.Error() || agent.count("cron.apply") != 0 {
		t.Errorf("after the failure: %+v", got)
	}

	agent.on("site.app_install", func(map[string]any) (any, error) { return map[string]any{"version": "14.3.14"}, nil })
	for range 2 {
		if err := call(t, r, "site.app", AppArgs{SiteID: site.ID, Setup: setup, Previous: site.Config, Applied: site.Config}); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := r.Store.GetSite(t.Context(), site.ID); got.LastError != "" || got.App != "typo3" || agent.count("db.create") != 1 {
		t.Errorf("after the retry: %+v, %d databases", got, agent.count("db.create"))
	}
	rows, err := r.Store.ListCronJobs(t.Context(), site.ID)
	if err != nil || len(rows) != 1 || rows[0].Enabled != 1 || !strings.Contains(rows[0].Command, "scheduler:run") {
		t.Errorf("scheduled commands: %+v %v", rows, err)
	}
	r.flush()
	if !strings.Contains(r.Result, "14.3.14") || strings.Contains(r.Result+strings.Join(r.lines, ""), chosenPassword) {
		t.Errorf("result: %s", r.Result)
	}
}

func TestAppWithoutDatabase(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "docs")
	args := AppArgs{SiteID: site.ID, Setup: AppSetup{App: "astro"}, Previous: site.Config, Applied: site.Config}
	if err := call(t, r, "site.app", args); err != nil {
		t.Fatal(err)
	}
	rows, err := r.Store.ListCronJobs(t.Context(), site.ID)
	if err != nil || len(rows) != 1 || rows[0].Enabled != 0 || agent.count("db.create") != 0 {
		t.Errorf("%+v %v", rows, err)
	}
	agent.on("site.app_install", func(map[string]any) (any, error) { return nil, proto.Errorf("conflict", "not empty") })
	applied := agent.count("site.apply")
	changed := strings.Replace(site.Config, `"kind"`, `"docroot":"dist","kind"`, 1)
	args.Applied = changed
	if err := r.Store.SetSiteConfig(t.Context(), db.SetSiteConfigParams{Config: changed, ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	if call(t, r, "site.app", args) == nil {
		t.Error("the failure is lost")
	}
	if got, _ := r.Store.GetSite(t.Context(), site.ID); got.Config != site.Config || changed == site.Config {
		t.Errorf("the site in use keeps %s", got.Config)
	}
	if agent.count("site.apply") != applied+1 { // an earlier job may have applied the settings of the app
		t.Error("the server may still have the settings of the app")
	}
	if err := SetSiteState(t.Context(), r.Deps, site.ID, "suspended", ""); err != nil {
		t.Fatal(err)
	}
	if call(t, r, "site.app", args) == nil || agent.count("site.app_install") != 3 { // with the check before the first
		t.Error("installed on a suspended site")
	}
}

func TestAdminPasswordOfApps(t *testing.T) {
	r, _ := newRun(t)
	sealed := r.Box.Seal(argsLabel, []byte(`{"site_id":1,"setup":{"app":"typo3","password":"`+chosenPassword+`"}}`))
	for kind, want := range map[string]string{"site.app": chosenPassword, "site.create": chosenPassword, "site.apply": ""} {
		if got, err := AdminPassword(r.Box, db.Job{Kind: kind, ArgsEnc: sealed}); err != nil || got != want {
			t.Errorf("%s: %q %v", kind, got, err)
		}
	}
}

func TestFailedInstallKeepsNewerSettings(t *testing.T) {
	r, _ := newRun(t)
	site := newSite(t, r, "docs")
	if changed, err := revertConfig(t.Context(), r, site.ID, "what the installation asked for", "{}"); changed || err != nil {
		t.Errorf("%v %v", changed, err)
	}
	if got, _ := r.Store.GetSite(t.Context(), site.ID); got.Config != site.Config {
		t.Errorf("the newer settings are lost: %s", got.Config)
	}
}
