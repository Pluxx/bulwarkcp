package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"bulwarkcp/internal/assistant/claudetest"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func answers(text string) claudetest.Reply {
	return claudetest.Reply{Stop: "end_turn", Blocks: []map[string]any{claudetest.Text(text)}}
}

// A model that changes one value must not damage the others, which it only knows masked.
func TestPartialChange(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	config := siteConfigInput("shop.example.com")
	config["snippet"], config["deny_ips"] = "add_header X-Contact admin@example.com;", []string{"203.0.113.9"}
	owner.want(202, "", "POST", "/sites", map[string]any{"name": "shop", "certificate": false, "config": config})
	site := int64(a.number("SELECT id FROM sites"))
	r := owner.robot("bot", `{sites: [shop], allow: {observe: "*", change: {tools: "*", approval: none}}}`)
	update := func(change map[string]any) (string, bool) {
		return r.use("update_site", map[string]any{"site_id": site, "reason": "x", "body": map[string]any{"config": change}})
	}
	if text, failed := update(map[string]any{"php": map[string]any{"memory_mb": 640}}); failed {
		t.Fatal(text)
	}
	var stored struct {
		Snippet string         `json:"snippet"`
		Deny    []string       `json:"deny_ips"`
		PHP     map[string]any `json:"php"`
	}
	read := func() string {
		var raw string
		if err := a.Store.DB.QueryRow("SELECT config FROM sites").Scan(&raw); err != nil || json.Unmarshal([]byte(raw), &stored) != nil {
			t.Fatal(raw, err)
		}
		return raw
	}
	if raw := read(); stored.Snippet != config["snippet"] || len(stored.Deny) != 1 || stored.Deny[0] != "203.0.113.9" || stored.PHP["memory_mb"] != 640.0 || stored.PHP["upload_mb"] != 64.0 {
		t.Fatalf("stored: %s", raw)
	}

	// The labels of what the agent has read work in what it writes, and nobody else's do.
	text, _ := r.use("get_site", map[string]any{"site_id": site})
	ip := placeholder.FindString(text[strings.Index(text, `"deny_ips"`):])
	if !strings.HasPrefix(ip, "[ip-") || strings.Contains(text, "203.0.113.9") {
		t.Fatalf("site: %s", text)
	}
	if text, failed := update(map[string]any{"deny_ips": []string{ip, "203.0.113.10"}}); failed {
		t.Fatal(text)
	}
	if raw := read(); len(stored.Deny) != 2 || stored.Deny[0] != "203.0.113.9" {
		t.Errorf("after a label: %s", raw)
	}
	for _, bad := range []string{"[ip-00000000]", "[secret]", "[email-1]"} {
		if text, failed := update(map[string]any{"snippet": "add_header X " + bad + ";"}); !failed || !strings.Contains(text, "placeholder") {
			t.Errorf("%s was accepted: %s", bad, text)
		}
	}
	if raw := read(); stored.Snippet != config["snippet"] {
		t.Errorf("damaged: %s", raw)
	}
	other := owner.robot("other", `{sites: [shop], allow: {change: {tools: "*", approval: none}}}`)
	if text, failed := other.use("update_site", map[string]any{"site_id": site, "body": map[string]any{"config": map[string]any{"allow_ips": []string{ip}}}}); !failed {
		t.Errorf("another agent's label worked: %s", text)
	}
}

func TestLabelsInConversation(t *testing.T) {
	a, claude, owner := assistantAPI(t,
		claudetest.Reply{Stop: "end_turn", Blocks: []map[string]any{claudetest.Note("Checking " + claudetest.AnyIP), claudetest.Text("Block " + claudetest.AnyIP + ".")}}, answers("Again "+claudetest.AnyIP))
	stream := owner.do("POST", "/ai/ask", map[string]any{"text": "Who is 203.0.113.9?"}).Body.String()
	if !strings.Contains(stream, "Block 203.0.113.9.") || !strings.Contains(stream, "event: note") || !strings.Contains(stream, "Checking 203.0.113.9") {
		t.Errorf("stream: %s", stream)
	}
	owner.do("POST", "/ai/ask", map[string]any{"text": "And 203.0.113.9 now?", "conversation_id": 1})
	sent := claude.Requests()
	labels := placeholder.FindAllString(string(sent[1]["messages"]), -1)
	if len(labels) < 3 || strings.Contains(string(sent[1]["messages"]), "203.0.113.9") {
		t.Fatalf("sent: %s", sent[1]["messages"])
	}
	for _, l := range labels {
		if l != labels[0] {
			t.Errorf("one address has the labels %v", labels)
		}
	}
	if string(sent[0]["tools"]) != string(sent[1]["tools"]) || string(sent[0]["system"]) != string(sent[1]["system"]) {
		t.Error("tools or rules changed within a conversation")
	}
	if body := owner.do("GET", "/ai/conversations/1", nil).Body.String(); !strings.Contains(body, "Block 203.0.113.9.") || strings.Contains(body, "Checking") {
		t.Errorf("stored: %s", body)
	}
	// Other tools are offered now, but the conversation goes on with those it has.
	a.enable("docker", "backups")
	owner.do("POST", "/ai/ask", map[string]any{"text": "go on", "conversation_id": 1})
	if sent = claude.Requests(); len(sent) != 3 || string(sent[2]["tools"]) != string(sent[0]["tools"]) {
		t.Errorf("%d requests, or other tools", len(sent))
	}
}

func TestLabelsInPieces(t *testing.T) {
	w := labelWriter{restore: strings.NewReplacer("[ip-1a2b3c4d]", "203.0.113.9").Replace}
	var got strings.Builder
	for _, piece := range []string{"a [ip", "-1a2b", "3c4d] b [not a label at all, just long] [x"} {
		got.WriteString(w.push(piece))
	}
	got.WriteString(w.rest())
	if got.String() != "a 203.0.113.9 b [not a label at all, just long] [x" {
		t.Errorf("%q", got.String())
	}
}

func TestAssistantFollowsItsChange(t *testing.T) {
	a, claude, owner := assistantAPI(t)
	mine := a.site("mine")
	claude.Then(
		claudetest.Reply{Stop: "tool_use", Blocks: []map[string]any{
			claudetest.ToolUse("t1", "suspend_site", map[string]any{"site_id": mine.ID, "reason": "x"}),
			claudetest.ToolUse("t2", "restart_site", map[string]any{"site_id": mine.ID, "reason": "x"}),
		}}, answers("Two wait."),
		claudetest.Reply{Stop: "tool_use", Blocks: []map[string]any{claudetest.ToolUse("t3", "get_change_set", map[string]any{"id": 1})}}, answers("Seen."))
	owner.do("POST", "/ai/ask", map[string]any{"text": "stop it"})
	owner.want(200, "", "POST", decide(1), a.decision(1, false))
	owner.do("POST", "/ai/ask", map[string]any{"text": "I said no", "conversation_id": 1})
	sent := claude.Requests()
	if last := string(sent[len(sent)-1]["messages"]); !strings.Contains(last, "rejected") {
		t.Errorf("the assistant doesn't see the decision: %s", last)
	}
	if body := owner.do("GET", "/ai/conversations/1", nil).Body.String(); !strings.Contains(body, `"change_set_ids":[1,2]`) {
		t.Errorf("stored: %s", body)
	}
}

func TestSimilarChanges(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	mine, other := a.site("mine"), a.site("other")
	r := owner.robot("bot", `{sites: ["*"], allow: {observe: "*", change: "*", destructive: "*"}, approval_minutes: 600}`)
	id := r.propose("suspend_site", map[string]any{"site_id": mine.ID, "reason": "x"})
	if left := a.number("SELECT expires_at - created_at FROM change_sets"); left != 36000 {
		t.Errorf("waits %d seconds", left)
	}
	decision := a.decision(id, true)
	decision["similar"] = true
	dev := a.as(auth.RoleDeveloper, mine.ID)
	dev.want(409, "conflict", "POST", decide(id), decision)
	owner.want(200, "", "POST", decide(id), decision)
	use := func(tool string, site int64) string {
		text, _ := r.use(tool, map[string]any{"site_id": site, "reason": "x"})
		return text
	}
	if text := use("suspend_site", mine.ID); !strings.Contains(text, "Started") {
		t.Errorf("a similar change: %s", text)
	}
	for _, c := range []struct {
		tool string
		site int64
	}{{"suspend_site", other.ID}, {"resume_site", mine.ID}} {
		if text := use(c.tool, c.site); !strings.Contains(text, "Nothing has changed yet") {
			t.Errorf("%s ran without approval: %s", c.tool, text)
		}
	}
	id = int64(a.number("SELECT max(id) FROM change_sets WHERE state = 'pending'"))
	a.exec("UPDATE change_sets SET tier = 'destructive' WHERE id = ?", id)
	decision = a.decision(id, true)
	decision["similar"], decision["confirm"] = true, "mine"
	owner.want(409, "conflict", "POST", decide(id), decision)
	a.exec("UPDATE agent_grants SET expires_at = 1")
	if text := use("suspend_site", mine.ID); !strings.Contains(text, "Nothing has changed yet") {
		t.Errorf("after the hour: %s", text)
	}
}

func TestPrivateFiles(t *testing.T) {
	for name, private := range map[string]bool{
		".env": true, "app/.env.local": true, "htdocs/wp-config.php": true, "htdocs/wp-config-backup.php": true, "a/../.git/config": true, "config/id_rsa": true, "backup.sql": true,
		"TLS/Server.KEY": true, "typo3conf/LocalConfiguration.php": true, "htdocs/index.php": false, "src/envelope.php": false, "keys/readme.txt": false, "var/log/prod.log": false,
	} {
		if privateFile(name) != private {
			t.Errorf("%s: private %v", name, !private)
		}
	}
	a := newTestAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	mine := a.site("mine")
	for name, policy := range map[string]string{"no": `{sites: ["*"], allow: {observe: "*"}}`, "yes": `{sites: ["*"], allow: {observe: "*"}, files: true}`} {
		r := owner.robot(name, policy)
		listed := strings.Contains(r.send("tools/list", nil, nil).Body.String(), `"read_file_lines"`)
		text, failed := r.use("read_file_lines", map[string]any{"site_id": mine.ID, "path": ".env"})
		if listed != (name == "yes") || !failed || strings.Contains(text, "switched off") == (name == "yes") {
			t.Errorf("%s: listed %v, %s", name, listed, text)
		}
	}
	agent := withAgent(t, a)
	agent.file = []byte("one\ntwo\n")
	r := owner.robot("links", `{sites: ["*"], allow: {observe: "*"}, files: true}`)
	read := map[string]any{"site_id": mine.ID, "path": "cfg/config"}
	for real, readable := range map[string]bool{"cfg/config": true, ".git/config": false, ".env": false} {
		agent.path = real
		if text, failed := r.use("read_file_lines", read); failed == readable || strings.Contains(text, "two") != readable {
			t.Errorf("%s behind a link: %s", real, text)
		}
	}
}

func TestOwnServer(t *testing.T) {
	a, _, owner := assistantAPI(t, answers("x"))
	own := claudetest.New(t, answers("Sure! {\"cause\":\"a\",\"risk\":\"b\",\"next_step\":\"c\"} Bye."))
	in := aiSettings(0)
	in["provider"], in["base_url"], in["model"] = "own", own.URL, "qwen3:8b"
	delete(in, "api_key")
	for address, code := range map[string]int{"http://example.com": 422, "ftp://127.0.0.1": 422, "https://me:x@ai.example": 422, "http://10.0.0.5:11434": 204, own.URL: 204} {
		in["base_url"] = address
		if w := owner.do("PUT", "/ai/settings", in); w.Code != code {
			t.Errorf("%s: %d %s", address, w.Code, w.Body)
		}
	}
	in["base_url"] = own.URL
	owner.want(204, "", "PUT", "/ai/settings", in)
	if got := owner.want(200, "", "GET", "/ai/settings", nil); got["key_set"] != false {
		t.Error("the key for Anthropic stayed for another server")
	}
	a.ai.baseURL = ""
	if got := owner.want(200, "", "POST", "/ai/explain", map[string]any{"kind": "log", "text": "x"}); got["text"] != "a\n\nb\n\nc" {
		t.Errorf("%v", got)
	}
	sent := own.Requests()[0]
	for _, field := range []string{"thinking", "fallbacks", "output_config", "cache_control"} {
		if _, ok := sent[field]; ok {
			t.Errorf("sent %s", field)
		}
	}
	if n := a.number("SELECT cost_micro FROM ai_usage"); n != 0 {
		t.Errorf("cost %d", n)
	}
}

func TestDiagnosis(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	mine := a.site("mine")
	id, err := a.Store.CreateUptimeCheck(t.Context(), db.CreateUptimeCheckParams{SiteID: &mine.ID, Url: "https://mine.example", IntervalS: 60, Enabled: 1})
	if err != nil {
		t.Fatal(err)
	}
	a.exec("UPDATE uptime_checks SET state = 'down', last_error = 'HTTP 500' WHERE id = ?", id)
	a.exec("UPDATE jobs SET state = 'failed', error = 'disk full' WHERE id = ?", a.jobWithLog(mine.ID, "x"))
	body := owner.do("GET", fmt.Sprintf("/sites/%d/diagnosis", mine.ID), nil).Body.String()
	for _, want := range []string{"The uptime check of https://mine.example fails: HTTP 500", "disk full", "can't be read at the moment"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	a.as(auth.RoleViewer).want(404, "not_found", "GET", fmt.Sprintf("/sites/%d/diagnosis", mine.ID), nil)
}
