package api

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func TestReviewer(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	agent.set("coding.status", ops.CodingStatusOut{Tools: []ops.CodingTool{{ID: "claude-code", Version: "2.1"}, {ID: "pi", Version: "1.12.0"}, {ID: "opencode", Version: "2.7.0"}, {ID: "codex"}}})
	path := fmt.Sprintf("/coding/workspaces/%d/reviewer", w.ID)
	review := fmt.Sprintf("/coding/workspaces/%d/git/review", w.ID)
	shop := map[string]string{"folder": "shop"}
	input := func(changes ...map[string]any) map[string]any {
		in := map[string]any{"tool": "claude-code", "provider": "", "model": "sonnet", "key": "sk-ant-secret", "focus": "bugs", "minutes": 10, "budget_usd": 2, "daily": 2}
		for _, change := range changes {
			maps.Copy(in, change)
		}
		return in
	}
	dev.want(403, "", "GET", path, nil)
	dev.want(403, "", "POST", review, shop)
	if got := admin.want(200, "", "GET", path, nil); got["enabled"] != false || got["focus"] != got["default_focus"] || got["focus"] == "" {
		t.Errorf("%v", got)
	}
	admin.want(409, "conflict", "POST", review, shop)
	for _, bad := range []map[string]any{
		{"key": ""}, {"key": "short"}, {"key": "sk-ant secret\nx"}, {"tool": "codex", "model": "gpt-6.2-sol"}, {"tool": "shell"}, {"provider": "openai"}, {"tool": "pi", "model": "x"}, {"tool": "pi", "provider": "evil", "model": "x"}, {"model": "gpt"}, {"model": "claude-x\ny"}, {"model": "--settings"}, {"focus": " "}, {"focus": "a\x00b"}, {"minutes": 0}, {"minutes": 31}, {"budget_usd": 0}, {"daily": 0}, {"daily": 101},
	} {
		admin.want(422, "", "PUT", path, input(bad))
	}
	admin.want(204, "", "PUT", path, input())
	admin.want(204, "", "PUT", path, input(map[string]any{"key": "", "model": "opus"})) // the stored key stays
	got := admin.want(200, "", "GET", path, nil)
	if got["enabled"] != true || got["model"] != "opus" || strings.Contains(fmt.Sprint(got), "secret") {
		t.Errorf("%v", got)
	}
	row, err := a.Store.GetReviewer(t.Context(), w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if key, err := a.Box.Open(jobs.ReviewerLabel(w.ID), row.KeyEnc); err != nil || string(key) != "sk-ant-secret" {
		t.Errorf("%q, %v", key, err)
	}

	// A key never goes to another company.
	for _, other := range []map[string]any{{"tool": "pi", "provider": "anthropic", "model": "claude-x"}, {"tool": "opencode", "provider": "openai", "model": "gpt-6"}} {
		admin.want(422, "invalid", "PUT", path, input(other, map[string]any{"key": ""}))
	}
	admin.want(204, "", "PUT", path, input(map[string]any{"tool": "pi", "provider": "openai", "model": "gpt-6", "key": "sk-openai-secret"}))
	admin.want(422, "invalid", "PUT", path, input(map[string]any{"tool": "pi", "provider": "deepseek", "model": "gpt-6", "key": ""}))
	admin.want(422, "invalid", "PUT", path, input(map[string]any{"tool": "opencode", "provider": "openai", "model": "gpt-6", "key": ""}))
	admin.want(204, "", "PUT", path, input(map[string]any{"tool": "pi", "provider": "openai", "model": "vendor/new:free", "key": ""}))
	if got := admin.want(200, "", "GET", path, nil); got["tool"] != "pi" || got["provider"] != "openai" || got["model"] != "vendor/new:free" {
		t.Errorf("%v", got)
	}

	for _, folder := range []string{"", "..", "../x", "/etc", "a\nb"} {
		admin.want(422, "", "POST", review, map[string]string{"folder": folder})
	}
	start := func() int64 { t.Helper(); return int64(admin.want(202, "", "POST", review, shop)["job_id"].(float64)) }
	finish := func(id int64) {
		t.Helper()
		if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE jobs SET state = 'done' WHERE id = ?", id); err != nil {
			t.Fatal(err)
		}
	}
	first := start()
	admin.want(409, "conflict", "POST", review, map[string]string{"folder": "other"}) // one at a time
	if got := admin.want(200, "", "GET", review+"?folder=shop", nil); got["job_id"] != float64(first) || got["at"] != float64(0) {
		t.Errorf("%v", got)
	}
	if got := admin.want(200, "", "GET", review+"?folder=other", nil); got["job_id"] != float64(0) {
		t.Errorf("%v", got)
	}
	finish(first)
	second := start()
	finish(second)
	admin.want(409, "limit", "POST", review, shop)
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE coding_reviewers SET day = '2020-01-01'"); err != nil {
		t.Fatal(err)
	}
	third := start() // a new day
	if got := admin.want(200, "", "GET", path, nil); got["used_today"] != float64(1) || got["busy"] != true {
		t.Errorf("%v", got)
	}

	if err := a.Store.SaveReview(t.Context(), db.SaveReviewParams{WorkspaceID: w.ID, Folder: "shop", Model: "opus", At: 5, Files: 2, Findings: `[{"file":"a.go","line":3,"severity":"serious","problem":"<b>x"}]`}); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(admin.want(200, "", "GET", review+"?folder=shop", nil)); !strings.Contains(got, "file:a.go") || !strings.Contains(got, "at:5") {
		t.Error(got)
	}

	admin.want(204, "", "DELETE", path, nil)
	if job, err := a.Store.GetJob(t.Context(), third); err != nil || job.State != "canceled" {
		t.Errorf("%s, %v", job.State, err)
	}
	if _, err := a.Store.GetReviewer(t.Context(), w.ID); err == nil {
		t.Error("the key is still there")
	}
	if got := admin.want(200, "", "GET", review+"?folder=shop", nil); got["at"] != float64(0) {
		t.Error("the answer is still there")
	}
	entries, err := a.Store.ListAudit(t.Context(), db.ListAuditParams{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprint(entries), "sk-ant") {
		t.Error("the key is in the audit log")
	}
	if strings.Contains(fmt.Sprint(entries), "sk-openai") {
		t.Error("the second key is in the audit log")
	}
	if agent.count("coding.review") != 0 {
		t.Error("the API itself started a review")
	}
}

func TestReviewerChoices(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin := a.as(auth.RoleAdmin)
	path := fmt.Sprintf("/coding/workspaces/%d/reviewer", w.ID)
	agent.set("coding.status", ops.CodingStatusOut{Tools: []ops.CodingTool{{ID: "claude-code"}, {ID: "codex", Version: "0.180.0"}}})
	got := admin.want(200, "", "GET", path, nil)
	if got["tool"] != "codex" || got["model"] != "gpt-6.2-sol" || got["provider"] != "" {
		t.Errorf("the default isn't an installed tool: %v", got)
	}
	tools := got["tools"].([]any)
	if len(tools) != len(coding.Reviewers) {
		t.Fatalf("%v", tools)
	}
	for _, one := range tools {
		c := one.(map[string]any)
		if c["installed"] != (c["tool"] == "codex") || c["providers"] == nil || c["models"] == nil || (c["vendor"] == "") != (len(c["providers"].([]any)) > 0) {
			t.Errorf("%v", c)
		}
	}
}
