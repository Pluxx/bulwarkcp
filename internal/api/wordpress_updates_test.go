package api

import (
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestWordPressUpdates(t *testing.T) {
	a := newTestAPI(t)
	site, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "blog", Config: `{"kind":"php","domains":["blog.test"],"docroot":"."}`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sites SET app = 'wordpress'"); err != nil {
		t.Fatal(err)
	}
	other := a.site("other")
	dev, viewer := a.as(auth.RoleDeveloper, site.ID, other.ID), a.as(auth.RoleViewer, site.ID)
	if body := viewer.do("GET", sitePathOf(site, "/wordpress"), nil).Body.String(); !strings.Contains(body, `"updates":[]`) {
		t.Error(body)
	}
	viewer.want(403, "forbidden", "POST", sitePathOf(site, "/wordpress/updates"), map[string]string{"install": "all"})
	viewer.want(403, "forbidden", "PUT", sitePathOf(site, "/wordpress"), map[string]bool{"auto_update": true})
	dev.want(202, "", "POST", sitePathOf(site, "/wordpress/updates"), map[string]string{"install": "minor"})
	dev.want(422, "invalid", "POST", sitePathOf(site, "/wordpress/updates"), map[string]string{"install": "x"})
	dev.want(409, "conflict", "PUT", sitePathOf(other, "/wordpress"), map[string]bool{"auto_update": true})
	if body := dev.do("PUT", sitePathOf(site, "/wordpress"), map[string]bool{"auto_update": true}).Body.String(); !strings.Contains(body, `"auto_update":true`) {
		t.Error(body)
	}
}

func TestProtocolSettings(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	settings := map[string]any{"require_2fa": true, "acme_email": "", "acme_staging": false, "hostname": "", "panel_ips": []string{}, "auto_security_updates": true, "report": "off"}
	queued := func() (n int) {
		t.Helper()
		rows, err := a.Store.ListJobs(t.Context(), db.ListJobsParams{})
		if err != nil {
			t.Fatal(err)
		}
		return len(slices.DeleteFunc(rows, func(j db.Job) bool { return j.Kind != "nginx.protocols" }))
	}
	if owner.want(200, "", "PUT", "/settings", settings); queued() != 0 {
		t.Fatal("nginx restarts without a change")
	}
	settings["http3"], settings["auto_restart_hour"] = false, 3
	if owner.want(200, "", "PUT", "/settings", settings); queued() != 1 {
		t.Fatal("HTTP/3 stays on")
	}
	delete(settings, "http3")
	delete(settings, "auto_restart_hour")
	owner.do("PUT", "/settings", settings) // an older client keeps what it doesn't know
	if body := owner.do("GET", "/settings", nil).Body.String(); queued() != 1 || !strings.Contains(body, `"http3":false`) || !strings.Contains(body, `"auto_restart_hour":3`) {
		t.Fatal(body)
	}
	settings["auto_restart_hour"] = 24
	owner.want(422, "invalid", "PUT", "/settings", settings)
}
