package api

import (
	"encoding/json"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
)

func TestRepair(t *testing.T) {
	a, agent := newStackAPI(t)
	agent.answer("system.check", ops.SystemCheckOut{Findings: []ops.Finding{{Area: "service", Name: "nginx", Problem: "stopped", Fixable: true}}})
	admin := a.as(auth.RoleAdmin)
	for _, role := range []auth.Role{auth.RoleViewer, auth.RoleDeveloper, auth.RoleCustomer} {
		p := a.as(role, a.site("of-"+string(role)).ID)
		p.want(403, "forbidden", "GET", "/repair", nil)
		p.want(403, "forbidden", "POST", "/repair", map[string]any{"fix": false})
	}
	report := func() (out apigen.RepairReport) {
		if err := json.Unmarshal(admin.do("GET", "/repair", nil).Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if p := report(); p.CheckedAt != 0 || p.Findings == nil {
		t.Errorf("before the first look: %+v", p)
	}
	admin.want(409, "look_first", "POST", "/repair", map[string]any{"fix": true})

	a.unconfirm()
	admin.want(403, "reauth_required", "POST", "/repair", map[string]any{"fix": true})
	admin.want(202, "", "POST", "/repair", map[string]any{"fix": false})
	admin.want(409, "busy", "POST", "/repair", map[string]any{"fix": false})
	a.work()
	if p := report(); p.CheckedAt == 0 || p.Fixed || len(p.Findings) != 1 || p.Findings[0].State != apigen.RepairFindingStateOpen {
		t.Errorf("after the look: %+v", p)
	}
	admin.want(403, "reauth_required", "POST", "/repair", map[string]any{"fix": true})

	confirmed := a.as(auth.RoleOwner)
	a.exec("UPDATE settings SET value = json_set(value, '$.checked_at', unixepoch() - 660) WHERE key = 'repair'")
	confirmed.want(409, "look_first", "POST", "/repair", map[string]any{"fix": true})
	a.exec("UPDATE settings SET value = json_set(value, '$.checked_at', unixepoch() - 60) WHERE key = 'repair'")
	a.exec("INSERT INTO jobs (kind, title, args_enc, actor, state, created_at) VALUES ('repair.site', 'x', x'', 'x', 'queued', 1)")
	confirmed.want(409, "busy", "POST", "/repair", map[string]any{"fix": true})
	a.exec("DELETE FROM jobs WHERE kind = 'repair.site'")
	confirmed.want(202, "", "POST", "/repair", map[string]any{"fix": true})
	a.work()
	if p := report(); !p.Fixed {
		t.Errorf("after the repair: %+v", p)
	}
	confirmed.want(409, "look_first", "POST", "/repair", map[string]any{"fix": true}) // that list came from a repair
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'repair'"); n != 2 {
		t.Errorf("%d jobs", n)
	}
}

func TestStackImages(t *testing.T) {
	a, agent := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	admin.want(202, "", "POST", "/stacks", customStack("web", testCompose))
	admin.want(409, "busy", "POST", "/stacks/1/images", nil)
	a.work()
	viewer := a.as(auth.RoleViewer)
	for method, path := range map[string]string{"GET": "/stacks/1/images", "POST": "/stacks/1/images/update"} {
		viewer.want(403, "forbidden", method, path, nil)
		admin.want(404, "not_found", method, strings.Replace(path, "1", "9", 1), nil)
	}
	viewer.want(403, "forbidden", "POST", "/stacks/1/images", nil)

	newer := func() bool {
		var list []apigen.Stack
		var one struct{ apigen.Stack }
		if err := json.Unmarshal(admin.do("GET", "/stacks", nil).Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(admin.do("GET", "/stacks/1", nil).Body.Bytes(), &one); err != nil {
			t.Fatal(err)
		}
		if deref(list[0].NewerImages) != deref(one.NewerImages) {
			t.Error("the list and the stack disagree")
		}
		return deref(one.NewerImages)
	}
	if newer() {
		t.Error("newer images before anybody looked")
	}
	for state, want := range map[string]bool{"newer": true, "unknown": false} {
		agent.answer("stack.images", ops.StackImagesOut{Images: []ops.ImageState{{Image: "a:1", State: "current"}, {Image: "b:1", State: state}}})
		admin.want(202, "", "POST", "/stacks/1/images", nil)
		a.work()
		var out apigen.StackImages
		if err := json.Unmarshal(admin.do("GET", "/stacks/1/images", nil).Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.CheckedAt == 0 || len(out.Images) != 2 || string(out.Images[1].State) != state || newer() != want {
			t.Errorf("%s: %+v", state, out)
		}
	}
	admin.want(202, "", "POST", "/stacks/1/images/update", nil)
	a.work()
	if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'stack.update' AND state = 'done'"); n != 1 {
		t.Errorf("%d updates", n)
	}
	for state, code := range map[string]string{jobs.StackStopped: "stopped", jobs.StackFailed: "not_started", jobs.StackPending: "not_started"} {
		a.exec("UPDATE stacks SET state = ?", state)
		admin.want(409, code, "POST", "/stacks/1/images", nil)
		admin.want(409, code, "POST", "/stacks/1/images/update", nil)
	}
}
