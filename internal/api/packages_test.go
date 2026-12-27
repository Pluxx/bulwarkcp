package api

import (
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func TestComposerAPI(t *testing.T) {
	a := newTestAPI(t)
	mine, other, git, static := a.phpSite("mine", "8.4", ""), a.phpSite("other", "8.4", ""), a.phpSite("git", "8.4", ""), a.site("static")
	a.exec(`INSERT INTO git_deploys (site_id, repository, ref, webhook_enc) VALUES (?, 'https://git.test/x', 'main', x'00')`, git.ID)
	dev, viewer, customer := a.as(auth.RoleDeveloper, mine.ID, git.ID, static.ID), a.as(auth.RoleViewer, mine.ID), a.as(auth.RoleCustomer, mine.ID)
	look, install := map[string]any{"install": false}, map[string]any{"install": true, "check_path": "/shop"}

	if out := viewer.want(200, "", "GET", sitePathOf(mine, "/composer"), nil); out["found"] != false || out["checked_at"] != 0.0 || out["packages"] == nil {
		t.Error(out)
	}
	if err := a.Store.SetComposerProject(t.Context(), db.SetComposerProjectParams{SiteID: mine.ID, Folder: ".", Packages: `[{"name":"a/b","current":"1","newest":"2","latest":"3"}]`, CheckedAt: 5}); err != nil {
		t.Fatal(err)
	}
	if body := customer.do("GET", sitePathOf(mine, "/composer"), nil).Body.String(); !strings.Contains(body, `"found":true`) || !strings.Contains(body, `"newest":"2"`) {
		t.Error(body)
	}
	for _, method := range []string{"GET", "POST"} {
		dev.want(404, "not_found", method, sitePathOf(other, "/composer"), look)
		customer.want(404, "not_found", method, sitePathOf(other, "/composer"), look)
	}
	viewer.want(403, "forbidden", "POST", sitePathOf(mine, "/composer"), look)
	customer.want(202, "", "POST", sitePathOf(mine, "/composer"), install)
	dev.want(202, "", "POST", sitePathOf(git, "/composer"), look)
	dev.want(409, "conflict", "POST", sitePathOf(git, "/composer"), install)
	dev.want(409, "conflict", "POST", sitePathOf(static, "/composer"), look)
	for _, page := range []string{"//evil.test", "shop", "/a b", "/%zz", "/a\r\nHost: x"} {
		dev.want(422, "invalid", "POST", sitePathOf(mine, "/composer"), map[string]any{"install": true, "check_path": page})
	}
	a.exec(`UPDATE sites SET config = json_set(config, '$.lock_code', json('true')) WHERE id = ?`, mine.ID)
	dev.want(202, "", "POST", sitePathOf(mine, "/composer"), install) // locked for the website, not for jobs
	a.exec(`UPDATE sites SET state = 'suspended' WHERE id = ?`, mine.ID)
	dev.want(409, "conflict", "POST", sitePathOf(mine, "/composer"), look)
}

func TestWordPressExtensionsAPI(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.phpSite("mine", "8.4", ""), a.phpSite("other", "8.4", "")
	dev, viewer, customer := a.as(auth.RoleDeveloper, mine.ID), a.as(auth.RoleViewer, mine.ID), a.as(auth.RoleCustomer, mine.ID)
	extensions := sitePathOf(mine, "/wordpress/extensions")
	if err := a.Store.SetWordPressExtensions(t.Context(), db.SetWordPressExtensionsParams{
		SiteID: mine.ID, Version: "7.2", ExtensionsAt: 5, Extensions: `[{"kind":"plugin","slug":"shop","version":"1"},{"kind":"theme","slug":"shop","version":"1"}]`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetWordPressHoles(t.Context(), db.SetWordPressHolesParams{SiteID: mine.ID, HolesAt: 5, Holes: `[{"package":"plugin/shop","version":"1"},{"package":"plugin/shop","version":"0.9"}]`}); err != nil {
		t.Fatal(err)
	}
	if body := viewer.do("GET", extensions, nil).Body.String(); strings.Count(body, `"holes":1`) != 1 || strings.Count(body, `"holes":0`) != 1 {
		t.Error(body)
	}
	change := func(action, kind, slug string) map[string]any {
		return map[string]any{"action": action, "kind": kind, "slug": slug}
	}
	viewer.want(403, "forbidden", "POST", extensions, change("look", "plugin", "shop"))
	for _, p := range []*person{dev, customer} {
		p.want(404, "not_found", "GET", sitePathOf(other, "/wordpress/extensions"), nil)
		p.want(404, "not_found", "POST", sitePathOf(other, "/wordpress/extensions"), change("delete", "plugin", "shop"))
	}
	for _, bad := range []map[string]any{
		{"action": "activate"}, {"action": "activate", "kind": "plugin"}, change("activate", "plugin", "../x"), change("activate", "plugin", "-x"), change("activate", "core", "x"),
		change("activate", "theme", "shop"), change("deactivate", "theme", "shop"), change("install", "plugin", "shop"),
	} {
		dev.want(422, "invalid", "POST", extensions, bad)
	}
	dev.want(202, "", "POST", extensions, map[string]any{"action": "look"})
	a.unconfirm()
	dev.want(202, "", "POST", extensions, change("deactivate", "plugin", "shop"))
	if res := dev.do("POST", extensions, change("delete", "plugin", "shop")); res.Code < 400 || !strings.Contains(res.Body.String(), "reauth") {
		t.Errorf("deletes without a confirmation: %d %s", res.Code, res.Body)
	}
	a.exec(`UPDATE sites SET state = 'suspended' WHERE id = ?`, mine.ID)
	dev.want(409, "conflict", "POST", extensions, change("deactivate", "plugin", "shop"))
}

func TestWordPressHolesAPI(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.phpSite("mine", "8.4", ""), a.phpSite("other", "8.4", "")
	const path = "/security/wordpress-holes"
	fill := func() {
		for _, site := range []db.Site{mine, other} {
			if err := a.Store.SetWordPressExtensions(t.Context(), db.SetWordPressExtensionsParams{SiteID: site.ID, Version: "7.2", ExtensionsAt: 5, Extensions: `[{"kind":"plugin","slug":"shop","version":"1"}]`}); err != nil {
				t.Fatal(err)
			}
			if err := a.Store.SetWordPressHoles(t.Context(), db.SetWordPressHolesParams{SiteID: site.ID, HolesAt: 5, Holes: `[{"package":"plugin/shop","version":"1","severity":"high"}]`}); err != nil {
				t.Fatal(err)
			}
		}
	}
	fill()
	a.exec(`INSERT INTO settings (key, value) VALUES ('wordpress_holes_notices', '[{"notice":"Copyright Someone"}]')`)
	admin, viewer := a.as(auth.RoleAdmin), a.as(auth.RoleViewer, mine.ID)
	if body := viewer.do("GET", path, nil).Body.String(); !strings.Contains(body, `"mine"`) || strings.Contains(body, `"other"`) || !strings.Contains(body, `"packages":2`) || !strings.Contains(body, "Copyright Someone") {
		t.Error(body)
	}
	a.as(auth.RoleCustomer, mine.ID).want(403, "forbidden", "GET", path, nil)
	a.as(auth.RoleDeveloper).want(403, "forbidden", "PUT", path, map[string]any{"enabled": false})
	set := func(status int, code string, body map[string]any) {
		t.Helper()
		admin.want(status, code, "PUT", path, body)
	}
	state := func(enabled, key bool) string {
		t.Helper()
		body := admin.do("GET", path, nil).Body.String()
		if strings.Contains(body, "the-key") {
			t.Error("returns the key")
		}
		for text, want := range map[string]bool{`"enabled":true`: enabled, `"key_set":true`: key} {
			if strings.Contains(body, text) != want {
				t.Errorf("%s: %s", text, body)
			}
		}
		return body
	}

	set(422, "invalid", map[string]any{"enabled": true})
	set(422, "invalid", map[string]any{"enabled": true, "key": ""})
	set(422, "invalid", map[string]any{"enabled": true, "key": "a\r\nX-Other: b"})
	admin.want(409, "conflict", "POST", path, nil)
	state(false, false)
	set(204, "", map[string]any{"enabled": true, "key": " the-key "})
	state(true, true)
	if key, err := jobs.WordfenceKey(t.Context(), a.deps()); err != nil || key != "the-key" {
		t.Errorf("%q %v", key, err)
	}
	if n := a.countRows("SELECT count(*) FROM audit WHERE detail LIKE '%the-key%'"); n != 0 {
		t.Error("the audit log holds the key")
	}
	admin.want(202, "", "POST", path, nil)
	set(204, "", map[string]any{"enabled": false})
	if body := state(false, true); !strings.Contains(body, `"sites":[]`) || strings.Contains(body, "Someone") {
		t.Error("old results stay: " + body)
	}
	set(204, "", map[string]any{"enabled": true}) // with the stored key
	fill()
	if body := admin.do("GET", "/security", nil).Body.String(); !strings.Contains(body, "a plugin or a theme: mine, other.") {
		t.Error("the security page doesn't name the sites: " + body)
	}
	set(204, "", map[string]any{"enabled": false, "key": ""})
	if body := state(false, false); !strings.Contains(body, `"sites":[]`) {
		t.Error("old results stay: " + body)
	}
	a.unconfirm()
	if res := admin.do("PUT", path, map[string]any{"enabled": false}); res.Code < 400 {
		t.Error("changes it without a confirmation")
	}
}
