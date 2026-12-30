package api

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func TestReviewer(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	path := fmt.Sprintf("/coding/workspaces/%d/reviewer", w.ID)
	review := fmt.Sprintf("/coding/workspaces/%d/git/review", w.ID)
	shop := map[string]string{"folder": "shop"}
	input := func(change map[string]any) map[string]any {
		in := map[string]any{"tool": "claude-code", "model": "sonnet", "key": "sk-ant-secret", "focus": "bugs", "minutes": 10, "budget_usd": 2, "daily": 2}
		maps.Copy(in, change)
		return in
	}
	dev.want(403, "", "GET", path, nil)
	dev.want(403, "", "POST", review, shop)
	if got := admin.want(200, "", "GET", path, nil); got["enabled"] != false || got["focus"] != got["default_focus"] || got["focus"] == "" {
		t.Errorf("%v", got)
	}
	admin.want(409, "conflict", "POST", review, shop)
	for _, bad := range []map[string]any{
		{"key": ""}, {"key": "short"}, {"key": "sk-ant secret\nx"}, {"tool": "codex"}, {"model": "gpt"}, {"model": "--settings"}, {"focus": " "}, {"focus": "a\x00b"}, {"minutes": 0}, {"minutes": 31}, {"budget_usd": 0}, {"daily": 0}, {"daily": 101},
	} {
		admin.want(422, "", "PUT", path, input(bad))
	}
	admin.want(204, "", "PUT", path, input(nil))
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
	if agent.count("coding.review") != 0 {
		t.Error("the API itself started a review")
	}
}
