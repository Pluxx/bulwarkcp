package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/events"
)

// A browser that was away while the old events were deleted has to load everything again.
func TestGapInTheEventsIsNoticed(t *testing.T) {
	a := newTestAPI(t)
	p, err := a.Auth.PrincipalFor(t.Context(), a.user(auth.RoleOwner).ID)
	if err != nil {
		t.Fatal(err)
	}
	a.exec("DELETE FROM events")
	for range 3 {
		if err := events.Publish(t.Context(), a.Store, events.Event{Type: "system", Data: map[string]any{}}); err != nil {
			t.Fatal(err)
		}
	}
	last, err := a.Store.LastEventID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.DeleteOldEvents(t.Context(), 1<<40); err != nil {
		t.Fatal(err)
	}
	for seen, want := range map[int64]string{last - 2: `"resync"`, last - 1: `"system"`, last: ""} {
		w := httptest.NewRecorder()
		if err := (eventStream{ctx: t.Context(), s: a.Server}).replay(w, p, &seen); err != nil {
			t.Fatal(err)
		}
		if got := w.Body.String(); !strings.Contains(got, want) || want == "" && got != "" {
			t.Errorf("after %d of %d: %q", seen, last, got)
		}
	}
}

func TestJobsOfOthersDontHideOnesOwn(t *testing.T) {
	a := newTestAPI(t)
	mine, foreign := a.site("mine"), a.site("foreign")
	p := a.as(auth.RoleCustomer, mine.ID)
	add := func(title string, site, user any) {
		a.exec("INSERT INTO jobs (kind, title, args_enc, state, site_id, user_id, actor, created_at) VALUES ('x', ?, x'', 'done', ?, ?, '', 1)", title, site, user)
	}
	add("site", mine.ID, nil)
	add("own", nil, p.user.ID)
	add("system", nil, nil)
	for range 101 {
		add("foreign", foreign.ID, p.user.ID)
	}
	titles := func(who *person, path string) string {
		t.Helper()
		raw := who.do("GET", path, nil).Body.Bytes()
		var list []apigen.Job
		if path == "/dashboard" {
			var out apigen.Dashboard
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
			list = out.Jobs
		} else if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, j := range list {
			names = append(names, j.Title)
		}
		return strings.Join(names, " ")
	}
	for path, want := range map[string]string{
		"/jobs": "own site", "/dashboard": "own site", "/jobs?state=failed": "", "/jobs?state=done&before=2": "site",
		fmt.Sprintf("/jobs?site_id=%d", mine.ID): "site", fmt.Sprintf("/jobs?site_id=%d", foreign.ID): "",
	} {
		if got := titles(p, path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	if got := titles(a.as(auth.RoleViewer), "/jobs"); got != "" {
		t.Errorf("without a site: %q", got)
	}
	if got := titles(a.as(auth.RoleAdmin), "/jobs"); strings.Count(got, "foreign") != 100 {
		t.Errorf("an admin: %q", got)
	}
}

func TestSuspensionReachesTheTrash(t *testing.T) {
	a := newTestAPI(t)
	site, flagged := a.site("own"), a.site("flagged")
	a.exec("UPDATE sites SET state = 'trashed'")
	a.exec("UPDATE sites SET suspended = 1 WHERE id = ?", flagged.ID) // by an admin, before the account was disabled
	admin, owner, p := a.as(auth.RoleAdmin), a.as(auth.RoleOwner), a.as(auth.RoleCustomer, site.ID, flagged.ID)
	path := fmt.Sprintf("/sites/%d", site.ID)
	started := func(kind string, of int64) int {
		return a.number("SELECT count(*) FROM jobs WHERE kind = ? AND site_id = ?", kind, of)
	}

	p.want(403, "", "POST", path+"/suspend", nil)
	p.want(403, "", "POST", path+"/resume", nil)
	admin.want(202, "", "POST", path+"/suspend", nil)
	admin.want(202, "", "POST", path+"/resume", nil)
	if started("site.suspend", site.ID) != 1 || started("site.resume", site.ID) != 1 {
		t.Error("a site in the trash can't be suspended and resumed")
	}

	a.exec("DELETE FROM jobs")
	user := fmt.Sprintf("/users/%d", p.user.ID)
	body := map[string]any{"role": "customer", "disabled": true, "site_ids": []int64{site.ID, flagged.ID},
		"customer": map[string]any{"sites": 2, "databases": 1, "disk_mb": 100, "memory_mb": 256, "cpu_percent": 50, "shell": false}}
	owner.want(204, "", "PUT", user, body)
	if started("site.suspend", site.ID) != 1 || started("site.suspend", flagged.ID) != 0 {
		t.Error("the site comes back online although the account is disabled")
	}
	a.exec("UPDATE sites SET suspended = 1")
	body["disabled"] = false
	owner.want(204, "", "PUT", user, body)
	if started("site.resume", site.ID) != 1 || started("site.resume", flagged.ID) != 0 {
		t.Error("enabling the account lifts exactly what disabling it did")
	}
	a.exec("DELETE FROM jobs")
	a.exec("UPDATE sites SET suspended = 0 WHERE id = ?", site.ID)
	owner.want(204, "", "DELETE", user, nil)
	if started("site.suspend", site.ID) != 1 || started("site.suspend", flagged.ID) != 0 {
		t.Error("a site without a customer comes back online")
	}
}
