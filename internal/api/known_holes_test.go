package api

import (
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestKnownHoles(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	for _, site := range []db.Site{mine, other} {
		if err := a.Store.SetKnownHoles(t.Context(), db.SetKnownHolesParams{SiteID: site.ID, Packages: 3, Holes: `[{"package":"a/b","version":"1.0","severity":"high"}]`, CheckedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	admin, viewer := a.as(auth.RoleAdmin), a.as(auth.RoleViewer, mine.ID)
	if body := viewer.do("GET", "/security/holes", nil).Body.String(); !strings.Contains(body, `"mine"`) || strings.Contains(body, `"other"`) {
		t.Error(body)
	}
	viewer.want(403, "forbidden", "PUT", "/security/holes", map[string]bool{"enabled": true})
	admin.want(409, "conflict", "POST", "/security/holes", nil)
	admin.want(204, "", "PUT", "/security/holes", map[string]bool{"enabled": true})
	admin.want(202, "", "POST", "/security/holes", nil)
	if body := viewer.do("GET", "/security", nil).Body.String(); !strings.Contains(body, "known holes: mine.") {
		t.Error(body)
	}
	admin.want(204, "", "PUT", "/security/holes", map[string]bool{"enabled": false})
	if body := admin.do("GET", "/security/holes", nil).Body.String(); !strings.Contains(body, `"sites":[]`) {
		t.Error("old results stay: " + body)
	}
}

func TestWordPressIsOfferedProtection(t *testing.T) {
	a := newTestAPI(t)
	if _, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "blog", Config: `{"kind":"php","domains":["blog.test"],"docroot":".","php_version":"8.4"}`}); err != nil {
		t.Fatal(err)
	}
	admin := a.as(auth.RoleAdmin)
	admin.want(404, "not_found", "POST", "/security/wordpress/fix", nil)
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sites SET app = 'wordpress'"); err != nil {
		t.Fatal(err)
	}
	if body := admin.do("GET", "/security", nil).Body.String(); !strings.Contains(body, "Protect these sites") {
		t.Error(body)
	}
	admin.want(202, "", "POST", "/security/wordpress/fix", nil)
}
