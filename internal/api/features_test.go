package api

import (
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func TestDatabasesCantBeSwitchedOffWhileOneIsLeft(t *testing.T) {
	a := newDataAPI(t)
	a.database(a.site("secretshop"), "secretshop")
	owner := a.as(auth.RoleOwner)
	a.as(auth.RoleAdmin).want(403, "forbidden", "PUT", "/features/databases", map[string]any{"enabled": false})
	got := owner.want(409, "in_use", "PUT", "/features/databases", map[string]any{"enabled": false})
	if m := got["message"].(string); !strings.Contains(m, "1 database") || strings.Contains(m, "secretshop") {
		t.Fatal(m)
	}
	if n := a.countRows("SELECT count(*) FROM jobs"); n != 0 {
		t.Fatalf("%d jobs", n)
	}
	a.exec("DELETE FROM databases")
	owner.want(202, "", "PUT", "/features/databases", map[string]any{"enabled": false})
}

func TestDatabaseServersDontStartWhileDatabasesAreOff(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	for _, name := range []string{"mariadb", "postgresql", "ldb"} {
		owner.want(409, "feature_off", "POST", "/system/components", map[string]any{"component": name})
	}
	owner.want(409, "feature_off", "POST", "/system/service", map[string]any{"service": "mariadb", "action": "start"})
	owner.want(202, "", "POST", "/system/service", map[string]any{"service": "mariadb", "action": "stop"})
}

func TestNoStackStartsWhileDockerIsSwitched(t *testing.T) {
	a, _ := newStackAPI(t)
	owner := a.as(auth.RoleOwner)
	row, err := a.Store.CreateStack(t.Context(), db.CreateStackParams{Name: "game", Limits: "{}", Ports: "[]", CreatedAt: 1})
	if err == nil {
		err = a.Store.SetStackState(t.Context(), db.SetStackStateParams{State: jobs.StackStopped, ID: row.ID})
	}
	if err != nil {
		t.Fatal(err)
	}
	start := func(code string) {
		t.Helper()
		owner.want(409, code, "POST", "/stacks/"+itoa(int(row.ID))+"/action", map[string]any{"action": "start"})
	}
	owner.want(202, "", "PUT", "/features/docker", map[string]any{"enabled": false})
	start("busy")
	a.exec("DELETE FROM jobs")
	if err := features.Set(t.Context(), a.Store, "docker", false); err != nil {
		t.Fatal(err)
	}
	// The request may have passed the check of the feature just before it went off.
	err = a.Store.Tx(t.Context(), func(q *db.Queries) error { return dockerSteady(t.Context(), q) })
	if err == nil {
		t.Fatal("a stack could start with Docker switched off")
	}
}

func TestSuspendedSiteRefusesDeployAndCron(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site := a.site("shop")
	p := a.as(auth.RoleAdmin)
	p.want(200, "", "PUT", sitePathOf(site, "/git"), map[string]any{"repository": "https://github.com/a/b", "ref": "main", "build": []string{}, "shared": []string{}, "keep": 3})
	cron, err := a.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: site.ID, Name: "x", Schedule: "daily", Command: `["true"]`, TimeoutS: 5, Enabled: 1, CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "suspended", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	p.want(409, "suspended", "POST", sitePathOf(site, "/git/deploy"), nil)
	p.want(409, "suspended", "POST", sitePathOf(site, "/cron/"+itoa(int(cron))+"/run"), nil)
	if _, _, err := a.queueDeploy(t.Context(), site.ID, "webhook"); err == nil { // what the webhook calls
		t.Fatal("a push deploys to a suspended site")
	}
	if n := a.countRows("SELECT count(*) FROM jobs"); n != 0 {
		t.Fatalf("%d jobs", n)
	}
}
