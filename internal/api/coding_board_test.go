package api

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/issues"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func id(row map[string]any) int64 { return int64(row["id"].(float64)) }

func TestBoardCards(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	board, cards := fmt.Sprintf("/coding/workspaces/%d/board", w.ID), fmt.Sprintf("/coding/workspaces/%d/cards", w.ID)
	input := func(change map[string]any) map[string]any {
		in := map[string]any{"title": "Fix the cart", "text": "It adds up\r\nwrong", "tool": "claude-code", "folder": "shop"}
		maps.Copy(in, change)
		return in
	}
	dev.want(403, "", "GET", board, nil)
	dev.want(403, "", "POST", cards, input(nil))
	if got := admin.want(200, "", "GET", board, nil); got["enabled"] != false {
		t.Error("the board is on by default")
	}
	admin.want(409, "conflict", "POST", cards, input(nil))
	admin.want(204, "", "PUT", board, map[string]any{"enabled": true})
	for _, bad := range []map[string]any{
		{"title": " "}, {"title": "a\nb"}, {"title": strings.Repeat("a", 201)}, {"text": "a\x1bb"}, {"text": strings.Repeat("ä", 9_501)}, {"tool": "shell"}, {"tool": "x"}, {"folder": ""}, {"folder": "../x"}, {"folder": "/etc"},
	} {
		admin.want(422, "", "POST", cards, input(bad))
	}

	awake := []ops.CodingConsole{}
	agent.set("coding.status", func(map[string]any) any { return ops.CodingStatusOut{Consoles: awake} })
	var refuse any
	started, tasks := true, []string{}
	agent.set("coding.console_start", func(in map[string]any) any {
		if in["resume"] == true {
			t.Error("a card went on with an old conversation")
		}
		tasks = append(tasks, fmt.Sprint(in["task"]))
		if refuse != nil {
			return refuse
		}
		return ops.CodingConsoleStartOut{Started: started}
	})
	stops := func() int { return agent.count("coding.console_stop") }
	card := func(n int64) string { return fmt.Sprintf("/coding/cards/%d", n) }
	state := func(n int64) string {
		t.Helper()
		return admin.want(200, "", "GET", card(n), nil)["card"].(map[string]any)["state"].(string)
	}

	one := id(admin.want(201, "", "POST", cards, input(nil)))
	inside := id(admin.want(201, "", "POST", cards, input(map[string]any{"folder": "shop/theme/", "title": "/clear", "tool": "codex"})))
	seen := admin.want(200, "", "GET", card(one), nil)
	if seen["task"] != "Task: Fix the cart\n\nIt adds up\nwrong" {
		t.Errorf("%q", seen["task"])
	}
	if got := fmt.Sprint(admin.want(200, "", "GET", board, nil)["cards"]); strings.Contains(got, "adds up") {
		t.Error("the list has the texts")
	}
	v1, v2 := map[string]any{"version": 1}, map[string]any{"version": 2}
	change := input(map[string]any{"text": "other", "version": 1})
	admin.want(204, "", "PUT", card(one), change)
	admin.want(409, "changed", "PUT", card(one), change)
	admin.want(409, "changed", "POST", card(one)+"/start", v1) // not what was shown
	dev.want(403, "", "POST", card(one)+"/start", v2)

	// A console whose own first task waits stays for that one.
	waits := id(admin.want(200, "", "POST", fmt.Sprintf("/coding/workspaces/%d/consoles", w.ID), map[string]any{"tool": "claude-code", "folder": "shop", "sleep_minutes": 60, "task": "Upgrade"}))
	admin.want(409, "conflict", "POST", card(one)+"/start", v2)
	admin.want(204, "", "DELETE", fmt.Sprintf("/coding/consoles/%d", waits), nil)
	stopsBefore := stops()

	// Certain that nothing runs: the card comes back.
	refuse = &proto.Error{Code: "conflict", Message: "2 consoles are awake"}
	started = false
	admin.want(409, "", "POST", card(one)+"/start", v2)
	refuse = nil
	admin.want(409, "conflict", "POST", card(one)+"/start", v2) // awake meanwhile
	if state(one) != "todo" {
		t.Fatal(state(one))
	}
	started = true
	console := int64(admin.want(200, "", "POST", card(one)+"/start", v2)["console_id"].(float64))
	if got := tasks[len(tasks)-1]; got != "Task: Fix the cart\n\nother" {
		t.Errorf("%q", got)
	}
	n := len(tasks)
	admin.want(409, "changed", "POST", card(one)+"/start", v2)
	admin.want(409, "conflict", "POST", card(inside)+"/start", v1) // the folder is taken
	admin.want(409, "changed", "PUT", card(one), input(map[string]any{"version": 2}))
	admin.want(409, "conflict", "DELETE", card(one), nil)
	if len(tasks) != n {
		t.Error("something started")
	}

	admin.want(204, "", "POST", card(one)+"/finish", nil)
	if stops() != stopsBefore+1 || state(one) != "done" {
		t.Error(stops(), state(one))
	}
	awake = []ops.CodingConsole{{ID: console}} // opened again by a person
	admin.want(409, "conflict", "POST", card(inside)+"/start", v1)
	awake = nil
	admin.want(200, "", "POST", card(inside)+"/start", v1)
	if got := tasks[len(tasks)-1]; !strings.HasPrefix(got, "Task: /clear") {
		t.Errorf("%q", got)
	}
	admin.want(204, "", "POST", card(inside)+"/reopen", nil)
	if stops() != stopsBefore+2 || state(inside) != "todo" {
		t.Error(stops(), state(inside))
	}

	// Put back while the agent still starts: nothing goes on that no card shows.
	before := stops()
	agent.set("coding.console_start", func(map[string]any) any {
		if _, err := a.Store.EndCard(t.Context(), db.EndCardParams{State: "todo", ID: inside}); err != nil {
			t.Error(err)
		}
		return ops.CodingConsoleStartOut{Started: true}
	})
	admin.want(409, "changed", "POST", card(inside)+"/start", v1)
	if stops() != before+1 || state(inside) != "todo" {
		t.Error(stops(), state(inside))
	}
	agent.set("coding.console_start", func(map[string]any) any { return refuse })

	// No answer: it may run, so the card stays with its console.
	refuse = io.ErrUnexpectedEOF
	started = false
	admin.want(500, "", "POST", card(inside)+"/start", v1)
	if state(inside) != "started" {
		t.Error(state(inside))
	}
	admin.want(204, "", "DELETE", card(one), nil)
	admin.want(204, "", "PUT", board, map[string]any{"enabled": false})
	admin.want(409, "conflict", "GET", card(inside), nil)
	if got := admin.want(200, "", "GET", board, nil); len(got["cards"].([]any)) != 0 {
		t.Error("the board is off and shows cards")
	}
}

type issueServer func(*http.Request) (*http.Response, error)

func (f issueServer) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBoardSources(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin := a.as(auth.RoleAdmin)
	if err := a.Store.SetBoard(t.Context(), db.SetBoardParams{Board: 1, ID: w.ID}); err != nil {
		t.Fatal(err)
	}
	keys, code := []string{}, 200
	a.Issues = &issues.Client{HTTP: &http.Client{Transport: issueServer(func(r *http.Request) (*http.Response, error) {
		keys = append(keys, r.URL.Host+" "+r.Header.Get("PRIVATE-TOKEN"))
		one := map[string]any{"iid": 7, "title": "Cart", "state": "opened", "description": "wrong <!-- hi -->", "author": map[string]any{"username": "kim"}}
		var body any = one
		if strings.HasSuffix(r.URL.Path, "/issues") {
			body = []any{one}
		}
		raw, _ := json.Marshal(body)
		if strings.HasSuffix(r.URL.Path, "/8") {
			return &http.Response{StatusCode: 404, Body: http.NoBody, Header: http.Header{}}, nil
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(string(raw))), Header: http.Header{}}, nil
	})}}
	path := fmt.Sprintf("/coding/workspaces/%d/sources", w.ID)
	input := func(change map[string]any) map[string]any {
		in := map[string]any{"kind": "gitlab", "host": "git.example.com", "project": "shop/website", "folder": "shop", "key": "glpat-secret"}
		maps.Copy(in, change)
		return in
	}
	for _, bad := range []map[string]any{{"kind": "x"}, {"host": "https://a.example"}, {"host": "localhost"}, {"project": "a"}, {"project": "a/../b"}, {"folder": ".."}, {"key": "a b"}} {
		admin.want(422, "", "POST", path, input(bad))
	}
	a.as(auth.RoleDeveloper).want(403, "", "POST", path, input(nil))
	got := admin.want(201, "", "POST", path, input(nil))
	if got["has_key"] != true || strings.Contains(fmt.Sprint(got), "secret") {
		t.Error(got)
	}
	admin.want(422, "", "POST", path, input(nil)) // twice
	source := fmt.Sprintf("/coding/sources/%d", id(got))
	if len(keys) != 0 {
		t.Error("connecting asked the server")
	}
	first := admin.want(200, "", "POST", source+"/issues", nil)["issues"].([]any)[0].(map[string]any)
	if first["card_id"] != float64(0) || keys[0] != "git.example.com glpat-secret" {
		t.Error(first, keys)
	}
	added := admin.want(200, "", "POST", source+"/cards", map[string]any{"numbers": []int{7, 7, 8, 9}, "tool": "pi"})
	if added["added"] != float64(1) || added["problem"] == "" || len(keys) != 4 { // stopped at 8
		t.Error(added, keys)
	}
	card := int64(admin.want(200, "", "POST", source+"/issues", nil)["issues"].([]any)[0].(map[string]any)["card_id"].(float64))
	row := admin.want(200, "", "GET", fmt.Sprintf("/coding/cards/%d", card), nil)
	if c := row["card"].(map[string]any); c["hidden"] != true || c["folder"] != "shop" || !strings.HasSuffix(row["task"].(string), "\n\nhttps://git.example.com/shop/website/-/issues/7") {
		t.Error(row)
	}
	admin.want(422, "", "POST", source+"/cards", map[string]any{"numbers": []int{}, "tool": "pi"})
	admin.want(422, "", "POST", source+"/cards", map[string]any{"numbers": []int{1}, "tool": "shell"})
	code = 401
	admin.want(409, "source", "POST", source+"/issues", nil)

	proposal := fmt.Sprintf("/coding/cards/%d/proposal", card)
	for branch, want := range map[string]string{
		"fix/cart": "https://git.example.com/shop/website/-/merge_requests/new?merge_request%5Bsource_branch%5D=fix%2Fcart", "main": "", "": "", "a&b=c": "", "a/../../b": "", "https://evil.example": "",
	} {
		agent.set("coding.git_status", ops.CodingGitStatusOut{Branch: branch})
		if got := admin.want(200, "", "GET", proposal, nil)["url"]; got != want {
			t.Errorf("%s: %v", branch, got)
		}
	}
	entries, err := a.Store.ListAudit(t.Context(), db.ListAuditParams{})
	if err != nil || strings.Contains(fmt.Sprint(entries), "glpat") {
		t.Error("the key is in the audit log", err)
	}
	// Another folder has another repository; a branch of its own has the same.
	link := func(n int64) any {
		t.Helper()
		return admin.want(200, "", "GET", fmt.Sprintf("/coding/cards/%d/proposal", n), nil)["url"]
	}
	const cart, search = "merge_request%5Bsource_branch%5D=fix%2Fcart", "merge_request%5Bsource_branch%5D=fix%2Fsearch"
	at := func(branch string) { agent.set("coding.git_status", ops.CodingGitStatusOut{Branch: branch}) }
	at("fix/cart")
	move := map[string]any{"version": 1, "title": "Cart", "text": "", "tool": "pi", "folder": "shop-fix"}
	admin.want(204, "", "PUT", fmt.Sprintf("/coding/cards/%d", card), move)
	if got := fmt.Sprint(link(card)); !strings.HasSuffix(got, cart) {
		t.Error(got)
	}
	// The branch of a finished one stays, and a connection made anew counts.
	admin.want(204, "", "POST", fmt.Sprintf("/coding/cards/%d/finish", card), nil)
	at("fix/search")
	admin.want(204, "", "DELETE", source, nil)
	if link(card) != "" {
		t.Error("a link without a connection")
	}
	admin.want(201, "", "POST", path, input(nil))
	if got := fmt.Sprint(link(card)); !strings.HasSuffix(got, cart) {
		t.Error(got)
	}
	own := id(admin.want(201, "", "POST", fmt.Sprintf("/coding/workspaces/%d/cards", w.ID), map[string]any{"title": "x", "text": "", "tool": "pi", "folder": "shop"}))
	if got := fmt.Sprint(link(own)); !strings.HasSuffix(got, search) {
		t.Error(got)
	}
	move["folder"] = "api"
	admin.want(204, "", "PUT", fmt.Sprintf("/coding/cards/%d", own), move)
	if link(own) != "" {
		t.Error("the link leads to the repository of another folder")
	}
	admin.want(404, "", "POST", source+"/issues", nil)

	// Written before its repository was connected, then moved to a branch of its own, then to a project with a similar name.
	early := id(admin.want(201, "", "POST", fmt.Sprintf("/coding/workspaces/%d/cards", w.ID), map[string]any{"title": "x", "text": "", "tool": "pi", "folder": "blog"}))
	admin.want(201, "", "POST", path, input(map[string]any{"project": "shop/blog", "folder": "blog"}))
	admin.want(201, "", "POST", path, input(map[string]any{"project": "shop/blog-admin", "folder": "blog-admin"}))
	for version, c := range [][2]string{{"blog-voucher", "/shop/blog/"}, {"blog", "/shop/blog/"}, {"blog-admin", "/shop/blog-admin/"}} {
		move["folder"], move["version"] = c[0], version+1
		admin.want(204, "", "PUT", fmt.Sprintf("/coding/cards/%d", early), move)
		if got := fmt.Sprint(link(early)); !strings.Contains(got, c[1]) {
			t.Errorf("%s: %s", c[0], got)
		}
	}
}

func TestKeysOfSourcesBelongToTheirServer(t *testing.T) {
	a, _, w := newCodingAPI(t)
	row := db.CodingSource{WorkspaceID: w.ID, Host: "git.example.com", Project: "a/b"}
	sealed := a.Box.Seal(jobs.SourceLabel(row), []byte("secret"))
	row.Host = "evil.example"
	if _, err := a.Box.Open(jobs.SourceLabel(row), sealed); err == nil {
		t.Error("the key opened for another server")
	}
}
