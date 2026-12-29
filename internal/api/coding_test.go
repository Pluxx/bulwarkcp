package api

import (
	"fmt"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func newCodingAPI(t *testing.T) (*testAPI, *systemAgent, db.CodingWorkspace) {
	a, agent := newSystemAPI(t)
	if err := features.Set(t.Context(), a.Store, codingFeature, true); err != nil {
		t.Fatal(err)
	}
	w, err := a.Store.CreateWorkspace(t.Context(), db.CreateWorkspaceParams{Name: "demo", CreatedAt: 1})
	if err == nil {
		_, err = a.Store.SetWorkspaceState(t.Context(), db.SetWorkspaceStateParams{State: jobs.WorkspaceReady, ID: w.ID})
	}
	if err != nil {
		t.Fatal(err)
	}
	return a, agent, w
}

func TestCodingWorkspaces(t *testing.T) {
	a, _, w := newCodingAPI(t)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	dev.want(403, "", "GET", "/coding", nil)
	for _, name := range []string{"", "Demo", "../x", "a b", "root;id", strings.Repeat("a", 25), "demo"} {
		admin.want(422, "", "POST", "/coding/workspaces", map[string]string{"name": name})
	}
	admin.want(202, "", "POST", "/coding/workspaces", map[string]string{"name": "second"})
	admin.want(404, "", "PUT", "/coding/tools/shell", nil)
	admin.want(404, "", "PUT", "/coding/tools/curl", nil)
	admin.want(202, "", "PUT", "/coding/tools/codex", nil)

	consoles := fmt.Sprintf("/coding/workspaces/%d/consoles", w.ID)
	for _, folder := range []string{"", "..", "../demo", "/etc", "a/../../b", "a\nb"} {
		admin.want(422, "", "POST", consoles, map[string]any{"tool": "shell", "folder": folder, "sleep_minutes": 0})
	}
	admin.want(422, "", "POST", consoles, map[string]any{"tool": "bash", "folder": ".", "sleep_minutes": 0})
	admin.want(200, "", "POST", consoles, map[string]any{"tool": "codex", "folder": "shop/", "sleep_minutes": 60})
	admin.want(422, "", "POST", consoles, map[string]any{"tool": "codex", "folder": "shop", "sleep_minutes": 60})

	admin.want(202, "", "DELETE", fmt.Sprintf("/coding/workspaces/%d", w.ID), nil)
	admin.want(409, "conflict", "POST", consoles, map[string]any{"tool": "shell", "folder": ".", "sleep_minutes": 0})
	if err := features.Set(t.Context(), a.Store, codingFeature, false); err != nil {
		t.Fatal(err)
	}
	admin.want(403, "feature_off", "GET", "/coding", nil)
}

func TestCodingOverview(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	c, err := a.Store.CreateConsole(t.Context(), db.CreateConsoleParams{WorkspaceID: w.ID, Tool: "codex", Folder: ".", SleepMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	agent.set("coding.status", ops.CodingStatusOut{TotalMB: 8000, AvailableMB: 5000, Tools: []ops.CodingTool{{ID: "codex", Version: "1.2.3"}},
		Consoles: []ops.CodingConsole{{ID: c.ID, Workspace: "demo", MemoryMB: 111}}})
	got := fmt.Sprint(a.as(auth.RoleAdmin).want(200, "", "GET", "/coding", nil))
	for _, want := range []string{"enough_memory:true", "version:1.2.3", "awake:true", "memory_mb:111", "name:demo", "max_awake:2"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is missing in %s", want, got)
		}
	}
}

func TestConsoleTerminal(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	c, err := a.Store.CreateConsole(t.Context(), db.CreateConsoleParams{WorkspaceID: w.ID, Tool: "shell", Folder: "."})
	if err != nil {
		t.Fatal(err)
	}
	admin, other := a.as(auth.RoleAdmin), a.as(auth.RoleOwner)
	path := fmt.Sprintf("/coding/consoles/%d", c.ID)
	id := admin.want(200, "", "POST", path+"/terminal", terminalSize)["id"].(string)
	if agent.count("coding.console_start") != 1 || agent.count("coding.console_view") != 1 {
		t.Errorf("%v", agent.calls)
	}
	if row, err := a.Store.GetConsole(t.Context(), c.ID); err != nil || row.Started != 1 {
		t.Errorf("the next start would begin a new conversation: %+v, %v", row, err)
	}
	other.want(404, "", "POST", path+"/terminal/"+id, map[string]string{"data": "x"})
	// Neither another console nor a site leads to it.
	admin.want(404, "", "POST", fmt.Sprintf("/coding/consoles/%d/terminal/%s", c.ID+1, id), map[string]string{"data": "x"})
	if err := features.Set(t.Context(), a.Store, "terminal", true); err != nil {
		t.Fatal(err)
	}
	admin.want(404, "", "POST", fmt.Sprintf("/sites/%d/terminal/%s", a.site("mine").ID, id), map[string]string{"data": "x"})
	admin.want(204, "", "POST", path+"/terminal/"+id, map[string]any{"data": "secret-input\n", "keep": true})
	if len(admin.list("/terminals")) != 0 {
		t.Error("a console is listed as a terminal that was put aside")
	}
	entries, err := a.Store.ListAudit(t.Context(), db.ListAuditParams{})
	if err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprint(entries); strings.Contains(text, "secret-input") || strings.Contains(text, "WriteConsole") {
		t.Error("input is in the audit log")
	}

	agent.set("coding.console_start", &proto.Error{Code: "conflict", Message: "2 consoles are awake"})
	open := openTerminals(a)
	admin.want(409, "conflict", "POST", path+"/terminal", terminalSize)
	if openTerminals(a) != open {
		t.Error("a terminal without a console stayed open")
	}
	admin.want(204, "", "DELETE", path, nil)
	admin.want(404, "", "POST", path+"/terminal", terminalSize)
}
