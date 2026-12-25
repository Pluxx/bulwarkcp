package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func TestCreateWordPress(t *testing.T) {
	a := newDataAPI(t)
	admin := a.as(auth.RoleAdmin)
	input := func(change func(body, config, setup map[string]any)) map[string]any {
		config := map[string]any{"kind": "php", "domains": []string{"blog.test"}, "docroot": ".", "php_version": "8.4"}
		setup := map[string]any{"title": " Blog ", "admin_user": "dana", "admin_email": "dana@example.com", "admin_password": testPassword}
		body := map[string]any{"name": "blog", "certificate": false, "database": "mariadb", "app": "wordpress", "config": config, "wordpress": setup}
		if change != nil {
			change(body, config, setup)
		}
		return body
	}
	for field, change := range map[string]func(body, config, setup map[string]any){
		"wordpress":                func(b, _, _ map[string]any) { delete(b, "wordpress") },
		"database":                 func(b, _, _ map[string]any) { b["database"] = "postgresql" },
		"kind":                     func(_, c, _ map[string]any) { c["kind"] = "static" },
		"docroot":                  func(_, c, _ map[string]any) { c["docroot"] = "current/public" },
		"domains":                  func(_, c, _ map[string]any) { c["domains"] = []string{"*.blog.test"} },
		"lock_code":                func(_, c, _ map[string]any) { c["lock_code"] = true },
		"app":                      func(b, _, _ map[string]any) { delete(b, "app") },
		"wordpress.title":          func(_, _, s map[string]any) { s["title"] = " " },
		"wordpress.admin_user":     func(_, _, s map[string]any) { s["admin_user"] = "a'b" },
		"wordpress.admin_email":    func(_, _, s map[string]any) { s["admin_email"] = "dana" },
		"wordpress.admin_password": func(_, _, s map[string]any) { s["admin_password"] = "short" },
	} {
		if got := admin.want(422, "invalid", "POST", "/sites", input(change)); got["field"] != field {
			t.Errorf("%s: %v", field, got)
		}
	}
	without := input(func(b, _, _ map[string]any) { delete(b, "database") })
	if got := admin.want(422, "invalid", "POST", "/sites", without); got["field"] != "database" {
		t.Errorf("without a database: %v", got)
	}
	admin.want(202, "", "POST", "/sites", input(nil))

	site, err := a.Store.GetSite(t.Context(), 1)
	if err != nil || !strings.Contains(site.Config, `"front_controller":true`) {
		t.Errorf("%s %v", site.Config, err)
	}
	job, err := a.Store.GetJob(t.Context(), 1)
	if err != nil || strings.Contains(string(job.ArgsEnc), testPassword) {
		t.Errorf("the password is stored in the clear: %v", err)
	}
	audit, _ := json.Marshal(admin.do("GET", "/audit", nil).Body.String())
	if strings.Contains(string(audit), testPassword) {
		t.Error("the password is in the audit log")
	}
	if err := features.Set(t.Context(), a.Store, "databases", false); err != nil {
		t.Fatal(err)
	}
	off := input(func(b, c, _ map[string]any) { b["name"], c["domains"] = "two", []string{"two.test"} })
	if got := admin.want(422, "invalid", "POST", "/sites", off); got["field"] != "database" {
		t.Errorf("without the feature: %v", got)
	}
}

func TestInstallWordPress(t *testing.T) {
	a := newDataAPI(t)
	static, foreign := a.site("static"), a.site("foreign")
	php, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "blog", Config: `{"kind":"php","domains":["blog.test"],"docroot":"public","php_version":"8.4"}`})
	if err != nil {
		t.Fatal(err)
	}
	path := func(site db.Site) string { return fmt.Sprintf("/sites/%d/wordpress", site.ID) }
	setup := map[string]any{"title": "Blog", "admin_user": "dana", "admin_email": "dana@example.com", "admin_password": testPassword}
	dev := a.as(auth.RoleDeveloper, static.ID, php.ID)
	dev.want(202, "", "POST", path(php), setup)
	dev.want(409, "conflict", "POST", path(static), setup)
	dev.want(404, "not_found", "POST", path(foreign), setup)
	a.as(auth.RoleViewer, php.ID).want(403, "forbidden", "POST", path(php), setup)
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "suspended", ID: php.ID}); err != nil {
		t.Fatal(err)
	}
	dev.want(409, "conflict", "POST", path(php), setup)
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "active", ID: php.ID}); err != nil {
		t.Fatal(err)
	}
	setup["admin_password"] = " " + testPassword
	if got := dev.want(422, "invalid", "POST", path(php), setup); got["field"] != "admin_password" {
		t.Errorf("%v", got)
	}
}
