package api

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/issues"
	"bulwarkcp/internal/store/db"
)

func TestStudio(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin := a.as(auth.RoleAdmin)
	now := time.Now().Unix()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := a.Store.DB.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	console := func(tool, folder string) int64 {
		t.Helper()
		c, err := a.Store.CreateConsole(t.Context(), db.CreateConsoleParams{WorkspaceID: w.ID, Tool: tool, Folder: folder})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	card := func(title, state string, consoleID, at int64) {
		t.Helper()
		exec("INSERT INTO coding_cards (workspace_id, title, text, tool, folder, state, console_id, started_at, done_at, created_at) VALUES (?, ?, 'secret text', 'pi', 'shop', ?, ?, ?, ?, 1)", w.ID, title, state, consoleID, at, at)
	}
	asks, works, quiet, free, rang, old := console("claude-code", "a"), console("codex", "b"), console("pi", "c"), console("shell", "."), console("pi", "d"), console("pi", "e")
	card("asks", "started", asks, now-10)
	card("works", "started", works, now-20)
	card("quiet", "started", quiet, now-30)
	card("gone", "started", 9999, now-40) // its console was deleted
	card("done", "done", old, now-50)
	card("long done", "done", 0, now-2*86400)
	card("not started", "todo", 0, 0)
	exec("UPDATE coding_consoles SET signaled_at = ? WHERE id = ?", now-60, rang)
	exec("UPDATE coding_consoles SET signaled_at = ? WHERE id = ?", now-2*86400, old)
	agent.set("coding.status", ops.CodingStatusOut{Consoles: []ops.CodingConsole{
		{ID: asks, WaitingAt: now - 5, ActiveAt: now - 5}, {ID: works, ActiveAt: now, StartedAt: now - 100}, {ID: quiet, ActiveAt: now - 600}, {ID: free, ActiveAt: now, StartedAt: now - 10},
	}})
	list := func() (out []string) {
		t.Helper()
		got := admin.want(200, "", "GET", "/coding/studio", nil)
		if strings.Contains(fmt.Sprint(got), "secret") {
			t.Error("texts in the studio", got)
		}
		for _, one := range got["items"].([]any) {
			i := one.(map[string]any)
			out = append(out, fmt.Sprintf("%v %v %v %v", i["state"], i["kind"], i["title"], i["findings"]))
		}
		return out
	}
	// The board is off: its cards stay away, and their consoles are ordinary ones.
	if got := strings.Join(list(), "|"); strings.Contains(got, "card") || !strings.HasPrefix(got, "waits console  0|ended console  0|quiet console  0|works console") {
		t.Error(got)
	}
	exec("UPDATE coding_workspaces SET board = 1")
	want := "waits card asks 0|ended card gone 0|ended console  0|quiet card quiet 0|works console  0|works card works 0|done card done 0"
	if got := strings.Join(list(), "|"); got != want {
		t.Error(got)
	}

	exec("INSERT INTO jobs (id, kind, title, args_enc, state, actor, created_at, finished_at) VALUES (500, 'coding.review', 'x', x'', 'done', 'x', ?, ?)", now-9, now-1)
	exec("INSERT INTO coding_reviewers (workspace_id, tool, model, key_enc, focus, minutes, budget_usd, daily, job_id, job_folder) VALUES (?, 'claude-code', 'opus', x'', 'x', 1, 1, 1, 500, 'shop')", w.ID)
	if err := a.Store.SaveReview(t.Context(), db.SaveReviewParams{WorkspaceID: w.ID, Folder: "shop", Tool: "claude-code", At: now, Findings: `[{"problem":"secret"},{"problem":"secret"}]`}); err != nil {
		t.Fatal(err)
	}
	if got := list(); got[len(got)-2] != "done review  2" {
		t.Error(got)
	}
	exec("UPDATE jobs SET state = 'failed'")
	if got := list(); got[1] != "failed review  0" {
		t.Error(got)
	}
	exec("UPDATE jobs SET state = 'running'")
	if got := strings.Join(list(), "|"); !strings.Contains(got, "works review") {
		t.Error(got)
	}
	exec("UPDATE jobs SET state = 'done', finished_at = ?", now-2*86400)
	if got := strings.Join(list(), "|"); strings.Contains(got, "review") {
		t.Error(got)
	}

	for range studioMost {
		card("more", "done", 0, now-100)
	}
	if got := list(); len(got) != studioMost || got[0] != "waits card asks 0" {
		t.Error(len(got), got[0])
	}
	a.as(auth.RoleDeveloper).want(403, "", "GET", "/coding/studio", nil)
	agent.set("coding.status", &proto.Error{Code: "failed", Message: "no"})
	if studio, coding := admin.do("GET", "/coding/studio", nil).Code, admin.do("GET", "/coding", nil).Code; studio != coding || studio == 200 {
		t.Error(studio, coding)
	}
}

func TestTrelloSource(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin := a.as(auth.RoleAdmin)
	if err := a.Store.SetBoard(t.Context(), db.SetBoardParams{Board: 1, ID: w.ID}); err != nil {
		t.Fatal(err)
	}
	a.Issues = &issues.Client{HTTP: &http.Client{Transport: issueServer(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.trello.com" || strings.Contains(r.URL.String(), "secret") {
			t.Error(r.URL)
		}
		body := `{"idShort":3,"name":"Cart","desc":"wrong","idBoard":"b1"}`
		if strings.HasSuffix(r.URL.Path, "/visible") {
			body = `[{"idShort":3,"name":"Cart","shortLink":"card0003","idBoard":"b1"}]`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}}
	path := fmt.Sprintf("/coding/workspaces/%d/sources", w.ID)
	input := map[string]any{"kind": "trello", "host": "evil.example", "project": "https://trello.com/b/AbCd1234/shop", "folder": "shop", "key": "apikey:secret-token"}
	for _, key := range []string{"", "apikey"} {
		input["key"] = key
		admin.want(422, "", "POST", path, input)
	}
	input["key"] = "apikey:secret-token"
	got := admin.want(201, "", "POST", path, input)
	if got["host"] != "trello.com" || got["project"] != "AbCd1234" || strings.Contains(fmt.Sprint(got), "secret") {
		t.Error(got)
	}
	source := fmt.Sprintf("/coding/sources/%d", id(got))
	if added := admin.want(200, "", "POST", source+"/cards", map[string]any{"numbers": []int{3}, "tool": "pi"}); added["added"] != float64(1) {
		t.Fatal(added)
	}
	agent.set("coding.git_status", ops.CodingGitStatusOut{Branch: "fix/cart"})
	cards, err := a.Store.ListCards(t.Context(), w.ID)
	if err != nil {
		t.Fatal(err)
	}
	proposal := fmt.Sprintf("/coding/cards/%d/proposal", cards[0].ID)
	if got := admin.want(200, "", "GET", proposal, nil); got["url"] != "" {
		t.Error("a pull request at Trello", got)
	}
	// A repository in the same folder gives the link, also for a branch folder of the card.
	admin.want(201, "", "POST", path, map[string]any{"kind": "github", "host": "github.com", "project": "shop/website", "folder": "shop"})
	const want = "https://github.com/shop/website/compare/fix/cart?expand=1"
	if got := admin.want(200, "", "GET", proposal, nil); got["url"] != want {
		t.Error(got)
	}
	admin.want(204, "", "PUT", fmt.Sprintf("/coding/cards/%d", cards[0].ID), map[string]any{"version": 1, "title": "Cart", "text": "", "tool": "pi", "folder": "shop-fix"})
	if got := admin.want(200, "", "GET", proposal, nil); got["url"] != want {
		t.Error(got)
	}
	own := id(admin.want(201, "", "POST", fmt.Sprintf("/coding/workspaces/%d/cards", w.ID), map[string]any{"title": "x", "text": "", "tool": "pi", "folder": "shop"}))
	if c, err := a.Store.GetCard(t.Context(), own); err != nil || c.SourceID == id(got) {
		t.Error("the board came before the repository", c.SourceID, err)
	}
}
