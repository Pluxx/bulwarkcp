package api

import (
	"testing"
	"time"

	"bulwarkcp/internal/auth"
)

func TestMuteAccess(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	owner, dev, viewer := a.as(auth.RoleOwner), a.as(auth.RoleDeveloper, mine.ID), a.as(auth.RoleViewer, mine.ID)
	sitePath := func(id int64) string { return "/sites/" + itoa(int(id)) + "/alert-mute" }

	dev.want(403, "forbidden", "PUT", "/alerts/mute", map[string]any{"hours": 1})
	viewer.want(403, "forbidden", "PUT", sitePath(mine.ID), map[string]any{"hours": 1})
	dev.want(404, "", "PUT", sitePath(other.ID), map[string]any{"hours": 1})
	owner.want(422, "invalid", "PUT", sitePath(other.ID), map[string]any{"hours": 1000})
	dev.want(204, "", "PUT", sitePath(mine.ID), map[string]any{"hours": 8})
	owner.want(204, "", "PUT", sitePath(other.ID), map[string]any{"hours": 1})

	got := dev.want(200, "", "GET", "/alerts/mute", nil)
	sites := got["sites"].([]any)
	if got["until"] != 0.0 || len(sites) != 1 || sites[0].(map[string]any)["site_id"] != float64(mine.ID) {
		t.Fatalf("a developer sees: %v", got)
	}
	if until := sites[0].(map[string]any)["until"].(float64); until < float64(time.Now().Add(7*time.Hour).Unix()) {
		t.Errorf("until %v", until)
	}
	dev.want(204, "", "PUT", sitePath(mine.ID), map[string]any{"hours": 0})
	if sites := dev.want(200, "", "GET", "/alerts/mute", nil)["sites"].([]any); len(sites) != 0 {
		t.Errorf("after the end: %v", sites)
	}
}

func TestNewAdminPagesAreForAdmins(t *testing.T) {
	a := newTestAPI(t)
	dev, admin := a.as(auth.RoleDeveloper), a.as(auth.RoleAdmin)
	for _, path := range []string{"/disk-forecast", "/domain-expiry"} {
		dev.want(403, "forbidden", "GET", path, nil)
		if w := admin.do("GET", path, nil); w.Code != 200 {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	dev.want(403, "forbidden", "PUT", "/domain-expiry", map[string]any{"enabled": true})
	admin.want(204, "", "PUT", "/domain-expiry", map[string]any{"enabled": true})
	if got := admin.want(200, "", "GET", "/domain-expiry", nil); got["enabled"] != true {
		t.Errorf("%v", got)
	}
}
