package jobs

import (
	"encoding/json"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const chosenPassword = "correct horse battery"

func call(t *testing.T, r *Run, kind string, args any) error {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return handlers[kind](t.Context(), r, raw)
}

func TestWizardInstallsWordPress(t *testing.T) {
	r, agent := newRun(t)
	if err := features.Set(t.Context(), r.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
	site := newSite(t, r, "blog")
	wordPress := WordPress{Title: "Blog", User: "dana", Email: "dana@example.com", Password: chosenPassword}
	agent.on("site.wordpress", func(map[string]any) (any, error) {
		if envOf(t, r, site.ID)["DB_NAME"] != "blog" {
			t.Error("installed before the database was ready")
		}
		return nil, proto.Errorf("failed", "wordpress.org does not answer")
	})
	err := call(t, r, "site.create", SiteCreateArgs{SiteID: site.ID, Database: "mariadb", WordPress: &wordPress})
	if err == nil || !strings.Contains(err.Error(), "wordpress.org does not answer") {
		t.Fatalf("got %v", err)
	}
	if got, _ := r.Store.GetSite(t.Context(), site.ID); got.State != "active" || got.LastError != err.Error() {
		t.Errorf("after the failure: %+v", got)
	}

	// The second attempt uses the same database.
	agent.on("site.wordpress", nil)
	if err := call(t, r, "site.wordpress", WordPressArgs{SiteID: site.ID, WordPress: wordPress}); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Store.GetSite(t.Context(), site.ID); got.LastError != "" || agent.count("db.create") != 1 {
		t.Errorf("after the retry: %+v, %d databases", got, agent.count("db.create"))
	}
	if got := agent.inputs("site.wordpress", "admin_password"); len(got) != 2 || got[1] != chosenPassword {
		t.Errorf("passwords: %v", got)
	}
	r.flush()
	if strings.Contains(r.Result+strings.Join(r.lines, ""), chosenPassword) {
		t.Error("the password is in the result or the log")
	}
}

func TestWordPressDatabase(t *testing.T) {
	r, agent := newRun(t)
	if err := features.Set(t.Context(), r.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
	args := func(site db.Site) WordPressArgs {
		return WordPressArgs{SiteID: site.ID, WordPress: WordPress{Title: "Blog", User: "dana", Email: "dana@example.com", Password: chosenPassword}}
	}
	fresh := newSite(t, r, "fresh")
	if err := call(t, r, "site.wordpress", args(fresh)); err != nil || envOf(t, r, fresh.ID)["DB_NAME"] != "fresh" {
		t.Errorf("a site without a database gets one: %v", err)
	}
	foreign := newSite(t, r, "foreign")
	if err := setEnv(t.Context(), r, foreign.ID, map[string]string{"DB_NAME": "fresh"}); err != nil {
		t.Fatal(err)
	}
	if err := call(t, r, "site.wordpress", args(foreign)); err == nil || agent.count("site.wordpress") != 1 {
		t.Errorf("used a database of another site: %v", err)
	}
	for _, state := range []string{"trashed", "suspended"} {
		if err := SetSiteState(t.Context(), r.Deps, fresh.ID, state, ""); err != nil {
			t.Fatal(err)
		}
		if call(t, r, "site.wordpress", args(fresh)) == nil || agent.count("site.wordpress") != 1 {
			t.Errorf("installed on a site that is %s", state)
		}
	}
}
