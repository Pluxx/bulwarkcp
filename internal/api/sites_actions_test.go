package api

import (
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestRunSiteAction(t *testing.T) {
	a := newTestAPI(t)
	php, static, off, hidden := a.phpSite("php", "8.4", ""), a.site("static"), a.phpSite("off", "8.4", ""), a.site("hidden")
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "suspended", ID: off.ID}); err != nil {
		t.Fatal(err)
	}
	dev := a.as(auth.RoleDeveloper, php.ID, static.ID, off.ID)
	body := func(action string, ids ...int64) map[string]any {
		return map[string]any{"action": action, "site_ids": append([]int64{}, ids...)}
	}
	dev.want(422, "invalid", "POST", "/sites/actions", body("restart", php.ID, hidden.ID))
	dev.want(422, "", "POST", "/sites/actions", body("purge", php.ID))
	dev.want(422, "", "POST", "/sites/actions", body("restart", make([]int64, maxActionSites+1)...))
	a.as(auth.RoleViewer, php.ID).want(403, "forbidden", "POST", "/sites/actions", body("restart", php.ID))
	a.as(auth.RoleCustomer, php.ID).want(403, "forbidden", "POST", "/sites/actions", body("restart", php.ID))

	check := func(action string, jobKind string, wantJobs, wantSkipped int, ids ...int64) {
		t.Helper()
		before := queued(t, a, jobKind)
		got := dev.want(200, "", "POST", "/sites/actions", body(action, ids...))
		if len(got["jobs"].([]any)) != wantJobs || len(got["skipped"].([]any)) != wantSkipped || queued(t, a, jobKind)-before != wantJobs {
			t.Errorf("%s: %v", action, got)
		}
	}
	check("restart", "site.restart", 1, 2, php.ID, php.ID, static.ID, off.ID)
	check("backup", "backup.run", 0, 2, php.ID, static.ID) // no backup plan
	check("update_wordpress", "site.wordpress_updates", 0, 2, php.ID, off.ID)
	if err := a.Store.SetSiteApp(t.Context(), db.SetSiteAppParams{App: "wordpress", ID: php.ID}); err != nil {
		t.Fatal(err)
	}
	check("update_wordpress", "site.wordpress_updates", 1, 1, php.ID, static.ID)
	check("maintenance_off", "site.apply", 0, 1, static.ID)
	check("maintenance_on", "site.apply", 1, 0, static.ID)
	check("maintenance_on", "site.apply", 0, 1, static.ID)
}
