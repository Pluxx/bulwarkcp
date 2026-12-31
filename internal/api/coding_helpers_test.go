package api

import (
	"fmt"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
)

func TestHelpers(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin := a.as(auth.RoleAdmin)
	agent.set("coding.status", ops.CodingStatusOut{Tools: []ops.CodingTool{{ID: "claude-code", Version: "2.1"}, {ID: "pi", Version: "1.12.0"}, {ID: "codex"}}})
	path := fmt.Sprintf("/coding/workspaces/%d/helpers", w.ID)
	one := func(name, tool, model, when string) map[string]any {
		return map[string]any{"name": name, "tool": tool, "model": model, "when": when}
	}
	list := func(all ...map[string]any) map[string]any {
		return map[string]any{"helpers": append([]map[string]any{}, all...)}
	}

	a.as(auth.RoleDeveloper).want(403, "", "GET", path, nil)
	if got := admin.want(200, "", "GET", path, nil); fmt.Sprint(got["helpers"], got["tools"]) != "[] [claude-code pi]" {
		t.Errorf("%v", got)
	}
	good := one("review", "claude-code", "", "Before a merge")
	nine := []map[string]any{}
	for i := range 9 {
		nine = append(nine, one(fmt.Sprintf("h%d", i), "pi", "a/b", "x"))
	}
	for _, bad := range []map[string]any{
		list(one("", "pi", "a/b", "x")), list(one("Review", "pi", "a/b", "x")), list(one("-x", "pi", "a/b", "x")), list(one("a b", "pi", "a/b", "x")), list(one(strings.Repeat("a", 31), "pi", "a/b", "x")),
		list(good, good), list(one("a", "shell", "", "x")), list(one("a", "codex", "", "x")), list(one("a", "pi", "", "x")), list(one("a", "pi", "deepseek", "x")), list(one("a", "pi", "a/b c", "x")),
		list(one("a", "claude-code", "gpt-6", "x")), list(one("a", "claude-code", "--settings", "x")), list(one("a", "claude-code", "", " ")), list(one("a", "claude-code", "", "x\ny")), list(one("a", "claude-code", "", strings.Repeat("x", 301))), list(nine...),
	} {
		admin.want(422, "", "PUT", path, bad)
	}
	if n := agent.count("coding.helpers_set"); n != 0 {
		t.Fatalf("a wrong list reached the agent %d times", n)
	}
	admin.want(204, "", "PUT", path, list(good, one("cheap", "pi", "deepseek/deepseek-flash", " Every day ")))
	if got := fmt.Sprint(admin.want(200, "", "GET", path, nil)["helpers"]); !strings.Contains(got, "name:review") || !strings.Contains(got, "when:Every day]") {
		t.Error(got)
	}
	if n := a.countRows("SELECT count(*) FROM audit WHERE detail LIKE '%review, cheap%' AND detail NOT LIKE '%Every day%'"); n != 1 {
		t.Errorf("%d entries in the audit log", n)
	}

	// What the page shows is never more than what agents can ask.
	agent.set("coding.helpers_set", &proto.Error{Code: "conflict", Message: "There is a skill of your own"})
	admin.want(409, "", "PUT", path, list())
	agent.set("coding.helpers_set", struct{}{})
	if got := admin.want(200, "", "GET", path, nil); len(got["helpers"].([]any)) != 2 {
		t.Errorf("%v", got)
	}

	// A tool that was removed stays in the list, but can't be saved again.
	agent.set("coding.status", ops.CodingStatusOut{Tools: []ops.CodingTool{{ID: "pi", Version: "1.12.0"}}})
	if got := admin.want(200, "", "GET", path, nil); len(got["helpers"].([]any)) != 2 || fmt.Sprint(got["tools"]) != "[pi]" {
		t.Errorf("%v", got)
	}
	admin.want(422, "invalid", "PUT", path, list(good))
	admin.want(204, "", "PUT", path, list())
	if row, err := a.Store.GetWorkspace(t.Context(), w.ID); err != nil || row.Helpers != "" {
		t.Errorf("%q %v", row.Helpers, err)
	}
}
