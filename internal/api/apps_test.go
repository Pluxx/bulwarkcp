package api

import (
	"fmt"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const typo3Password = "Correct-horse-battery-1"

func appBody(app, name string, change func(body, config, setup map[string]any)) map[string]any {
	config := map[string]any{"kind": "php", "domains": []string{name + ".test"}, "docroot": ".", "php_version": "8.4"}
	setup := map[string]any{"title": " Shop ", "admin_user": "dana", "admin_email": "dana@example.com", "admin_password": typo3Password}
	body := map[string]any{"name": name, "certificate": false, "database": "mariadb", "app": app, "config": config, "setup": setup}
	if change != nil {
		change(body, config, setup)
	}
	return body
}

func TestCreateApp(t *testing.T) {
	a := newDataAPI(t)
	admin := a.as(auth.RoleAdmin)
	for name, test := range map[string]struct {
		field  string
		change func(body, config, setup map[string]any)
	}{
		"no setup":         {"setup.title", func(b, _, _ map[string]any) { delete(b, "setup") }},
		"no app":           {"app", func(b, _, _ map[string]any) { delete(b, "app") }},
		"unknown app":      {"app", func(b, _, _ map[string]any) { b["app"] = "joomla" }},
		"wrong object":     {"app", func(b, _, s map[string]any) { b["wordpress"] = s }},
		"postgresql":       {"database", func(b, _, _ map[string]any) { b["database"] = "postgresql" }},
		"no database":      {"database", func(b, _, _ map[string]any) { delete(b, "database") }},
		"static":           {"kind", func(_, c, _ map[string]any) { c["kind"] = "static" }},
		"old PHP":          {"php_version", func(_, c, _ map[string]any) { c["php_version"] = "8.1" }},
		"weak password":    {"setup.admin_password", func(_, _, s map[string]any) { s["admin_password"] = "correct horse battery" }},
		"uppercase name":   {"setup.admin_user", func(_, _, s map[string]any) { s["admin_user"] = "Dana" }},
		"address of admin": {"setup.admin_email", func(_, _, s map[string]any) { s["admin_email"] = "dana" }},
	} {
		if got := admin.want(422, "invalid", "POST", "/sites", appBody("typo3", "shop", test.change)); got["field"] != test.field {
			t.Errorf("%s: %v", name, got)
		}
	}
	admin.want(202, "", "POST", "/sites", appBody("typo3", "shop", nil))
	site, err := a.Store.GetSite(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	c, err := siteconf.Parse(site)
	if err != nil || c.Docroot != "public" || !c.FrontController || !c.LockCode || len(c.WritablePaths) != 4 || !strings.Contains(c.Snippet, "fileadmin") {
		t.Errorf("%+v %v", c, err)
	}
	if strings.Contains(admin.do("GET", "/audit", nil).Body.String(), typo3Password) {
		t.Error("the password is in the audit log")
	}
}

func TestCreateAppsWithoutDatabase(t *testing.T) {
	a := newDataAPI(t)
	admin := a.as(auth.RoleAdmin)
	plain := func(b, _, _ map[string]any) { delete(b, "database"); delete(b, "setup") }
	admin.want(202, "", "POST", "/sites", appBody("symfony", "api", plain))
	admin.want(202, "", "POST", "/sites", appBody("astro", "docs", func(b, c, s map[string]any) { plain(b, c, s); c["kind"] = "static" }))
	for id, want := range map[int64][]string{1: {"APP_ENV", "APP_SECRET"}, 2: {"ASTRO_TELEMETRY_DISABLED"}} {
		rows, err := a.Store.ListEnv(t.Context(), id)
		if err != nil || len(rows) != len(want) {
			t.Fatalf("site %d: %+v %v", id, rows, err)
		}
		for i, e := range rows {
			if e.Name != want[i] {
				t.Errorf("site %d: %s", id, e.Name)
			}
		}
	}
}

func TestInstallApp(t *testing.T) {
	a := newDataAPI(t)
	static, foreign := a.site("static"), a.site("foreign")
	php, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "api", Config: `{"kind":"php","domains":["api.test"],"docroot":"public","php_version":"8.4"}`})
	if err != nil {
		t.Fatal(err)
	}
	path := func(site db.Site) string { return fmt.Sprintf("/sites/%d/app", site.ID) }
	body := map[string]any{"app": "symfony", "setup": map[string]any{}}
	dev := a.as(auth.RoleDeveloper, static.ID, php.ID)
	dev.want(202, "", "POST", path(php), body)
	before, _ := a.Store.ListEnv(t.Context(), php.ID)
	dev.want(202, "", "POST", path(php), body)
	if after, _ := a.Store.ListEnv(t.Context(), php.ID); len(after) != 2 || string(after[1].ValueEnc) != string(before[1].ValueEnc) {
		t.Error("a retry replaced the secret of the site")
	}
	dev.want(409, "conflict", "POST", path(static), body)
	dev.want(404, "not_found", "POST", path(foreign), body)
	a.as(auth.RoleViewer, php.ID).want(403, "forbidden", "POST", path(php), body)
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "suspended", ID: php.ID}); err != nil {
		t.Fatal(err)
	}
	dev.want(409, "conflict", "POST", path(php), body)
}

// An agent that sets the password of an administrator would keep a way in that nobody knows of.
func TestToolsHideAppPasswords(t *testing.T) {
	for _, tool := range toolSpecs {
		if tool.Op == "InstallWordPress" || tool.Op == "InstallApp" || strings.Contains(tool.Schema, "admin_password") {
			t.Errorf("%s offers it", tool.Name)
		}
		if tool.Op != "CreateSite" {
			continue
		}
		c := siteconf.Default()
		c.Domains = []string{"a.test"}
		config := toJSON(c)
		for field, fine := range map[string]bool{"": true, `,"app":"drupal"`: false, `,"setup":{}`: false, `,"wordpress":{}`: false} {
			if _, err := parseInput(tool.Schema, []byte(`{"reason":"x","body":{"name":"a","certificate":false,"config":`+config+field+`}}`)); (err == nil) != fine {
				t.Errorf("a proposal with %q: %v", field, err)
			}
		}
	}
}
