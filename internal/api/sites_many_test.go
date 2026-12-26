package api

import (
	"fmt"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func (a *testAPI) phpSite(name, version, more string) db.Site {
	a.t.Helper()
	site := a.site(name)
	site.Config = fmt.Sprintf(`{"kind":"php","domains":["%s.test"],"docroot":"public","php_version":"%s"%s}`, name, version, more)
	if err := a.Store.SetSiteConfig(a.t.Context(), db.SetSiteConfigParams{Config: site.Config, ID: site.ID}); err != nil {
		a.t.Fatal(err)
	}
	return site
}

func TestChangePhpVersion(t *testing.T) {
	a := newTestAPI(t)
	old, current := a.phpSite("old", "8.3", ""), a.phpSite("current", "8.4", "")
	franken, static, hidden := a.phpSite("franken", "8.5", `,"php":{"runtime":"frankenphp"}`), a.site("static"), a.phpSite("hidden", "8.3", "")
	dev := a.as(auth.RoleDeveloper, old.ID, current.ID, franken.ID, static.ID)
	body := func(version string, ids ...int64) map[string]any {
		return map[string]any{"version": version, "site_ids": ids}
	}
	dev.want(422, "invalid", "POST", "/sites/php-version", body("8.4", old.ID, hidden.ID))
	dev.want(422, "invalid", "POST", "/sites/php-version", body("8.4;", old.ID))
	a.as(auth.RoleViewer, old.ID).want(403, "forbidden", "POST", "/sites/php-version", body("8.4", old.ID))
	if n := queued(t, a, "site.apply"); n != 0 {
		t.Fatalf("a refused request queued %d jobs", n)
	}
	got := dev.want(200, "", "POST", "/sites/php-version", body("8.4", old.ID, old.ID, current.ID, franken.ID, static.ID))
	if jobs, skipped := got["jobs"].([]any), got["skipped"].([]any); len(jobs) != 1 || len(skipped) != 3 || queued(t, a, "site.apply") != 1 {
		t.Errorf("%v", got)
	}
	site, err := a.Store.GetSite(t.Context(), old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := withPHP(site, "8.5"); err != nil || c.PhpVersion != "8.5" || c.Docroot != "public" || c.Domains[0] != "old.test" {
		t.Errorf("%+v %v", c, err)
	}
	if _, err := withPHP(site, "8.4"); err == nil {
		t.Error("the version was not stored")
	}
}

func TestAddMissingUptime(t *testing.T) {
	a := newTestAPI(t)
	a.enable("uptime")
	mine, watched, trashed := a.site("mine"), a.site("watched"), a.site("trashed")
	a.site("hidden")
	if _, err := a.Store.CreateUptimeCheck(t.Context(), db.CreateUptimeCheckParams{SiteID: &watched.ID, Kind: "http", Options: "{}", AlertAfter: 3, Url: "http://watched.test/", IntervalS: 60}); err != nil {
		t.Fatal(err)
	}
	for kind, url := range map[string]string{"file": "x.sql", "certificate": "mine.test:443", "tcp": "mine.test:443"} { // none tells whether the site answers
		if _, err := a.Store.CreateUptimeCheck(t.Context(), db.CreateUptimeCheckParams{SiteID: &mine.ID, Kind: kind, Options: "{}", AlertAfter: 3, Url: url, IntervalS: 60}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "trashed", ID: trashed.ID}); err != nil {
		t.Fatal(err)
	}
	dev := a.as(auth.RoleDeveloper, mine.ID, watched.ID, trashed.ID)
	for want := 1; want >= 0; want-- { // the second time there is nothing left to do
		if got := dev.want(200, "", "POST", "/uptime/missing", nil); len(got["added"].([]any)) != want || len(got["skipped"].([]any)) != 0 {
			t.Fatalf("%v", got)
		}
	}
	rows, err := a.Store.ListUptimeChecks(t.Context())
	if err != nil || len(rows) != 5 || rows[0].Url != "http://mine.test/" || rows[0].Enabled != 1 {
		t.Errorf("%+v %v", rows, err)
	}
}
