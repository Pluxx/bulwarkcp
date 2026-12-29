package api

import (
	"fmt"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestSiteNotesAndFavourites(t *testing.T) {
	a := newTestAPI(t)
	own, foreign := a.site("own"), a.site("foreign")
	dev, customer, viewer := a.as(auth.RoleDeveloper, own.ID), a.as(auth.RoleCustomer, own.ID), a.as(auth.RoleViewer, own.ID)
	path := fmt.Sprintf("/sites/%d/notes", own.ID)
	body := func(note string, tags ...string) map[string]any {
		return map[string]any{"note": note, "tags": append([]string{}, tags...)}
	}
	got := dev.want(200, "", "PUT", path, body(" Line one\r\nline\x07 two\u202e ", "Live", "live", "übung_2"))
	if got["note"] != "Line one\nline two" || fmt.Sprint(got["tags"]) != "[live übung_2]" {
		t.Errorf("%q %v", got["note"], got["tags"])
	}
	if got := viewer.want(200, "", "GET", path, nil); got["note"] != "Line one\nline two" {
		t.Errorf("%v", got)
	}
	viewer.want(403, "forbidden", "PUT", path, body("x"))
	customer.want(200, "", "PUT", path, body("by the customer", "shop"))
	for _, refused := range []map[string]any{
		body(strings.Repeat("a", maxNoteLength+1)), body("", "two words"), body("", "<b>"), body("", strings.Repeat("a", 25)),
		body("", "a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"),
	} {
		if w := dev.do("PUT", path, refused); w.Code != 422 {
			t.Errorf("%v: %d %s", refused, w.Code, w.Body)
		}
	}
	for _, p := range []*person{dev, customer, viewer} {
		p.want(404, "", "GET", fmt.Sprintf("/sites/%d/notes", foreign.ID), nil)
		p.want(404, "", "PUT", fmt.Sprintf("/sites/%d/favourite", foreign.ID), map[string]any{"favourite": true})
	}

	viewer.want(204, "", "PUT", fmt.Sprintf("/sites/%d/favourite", own.ID), map[string]any{"favourite": true})
	list := func(p *person) string { return p.do("GET", "/sites", nil).Body.String() }
	if got := list(viewer); !strings.Contains(got, `"favourite":true`) || !strings.Contains(got, `"tags":["shop"]`) || strings.Contains(got, "foreign") {
		t.Errorf("%s", got)
	}
	if strings.Contains(list(dev), `"favourite"`) {
		t.Error("a favourite of somebody else")
	}
	viewer.want(204, "", "PUT", fmt.Sprintf("/sites/%d/favourite", own.ID), map[string]any{"favourite": false})
	if strings.Contains(list(viewer), `"favourite"`) {
		t.Error("the favourite stayed")
	}

	a.as(auth.RoleAdmin).want(200, "", "PUT", fmt.Sprintf("/sites/%d/notes", foreign.ID), body("secret", "hidden"))
	for q, want := range map[string]bool{"shop": true, "customer": true, "hidden": false, "secret": false} {
		if got := strings.Contains(customer.do("GET", "/search?q="+q, nil).Body.String(), `"/sites/`); got != want {
			t.Errorf("search %q: %v", q, got)
		}
	}
}

func TestStackNotes(t *testing.T) {
	a := newTestAPI(t)
	a.enable("docker")
	stack, err := a.Store.CreateStack(t.Context(), db.CreateStackParams{Name: "game", Compose: "services: {}", Limits: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	admin := a.as(auth.RoleAdmin)
	path := fmt.Sprintf("/stacks/%d", stack.ID)
	admin.want(200, "", "PUT", path+"/notes", map[string]any{"note": "behind the router", "tags": []string{"fun"}})
	admin.want(204, "", "PUT", path+"/favourite", map[string]any{"favourite": true})
	if got := admin.do("GET", "/stacks", nil).Body.String(); !strings.Contains(got, `"favourite":true`) || !strings.Contains(got, `"tags":["fun"]`) {
		t.Errorf("%s", got)
	}
	if got := admin.do("GET", "/search?q=router", nil).Body.String(); !strings.Contains(got, `"/docker/`) {
		t.Errorf("search: %s", got)
	}
	admin.want(404, "", "GET", "/stacks/999/notes", nil)
	a.as(auth.RoleDeveloper).want(403, "forbidden", "GET", path+"/notes", nil)
	a.as(auth.RoleCustomer).want(403, "forbidden", "PUT", path+"/favourite", map[string]any{"favourite": true})
}
