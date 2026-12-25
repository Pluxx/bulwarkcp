package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/assistant"
	"bulwarkcp/internal/assistant/claudetest"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/policy"
	"bulwarkcp/internal/store/db"
)

func tool(t *testing.T, name string) toolSpec {
	t.Helper()
	spec, ok := findTool(name)
	if !ok {
		t.Fatalf("no tool %s", name)
	}
	return spec
}

func TestBatchIsRefused(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	a.site("mine")
	r := a.as(auth.RoleOwner).robot("bot", askingPolicy)
	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_sites","arguments":{}}}`
	req := httptest.NewRequest("POST", "http://localhost:8443/api/mcp", strings.NewReader("["+call+","+call+"]"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+r.token)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, req)
	if n := a.number("SELECT count(*) FROM tool_calls"); w.Code != 400 || n != 0 {
		t.Errorf("status %d, %d calls", w.Code, n)
	}
}

// The door checks before a request, and every call checks again: a pause can come in between.
func TestEveryCallChecksThePause(t *testing.T) {
	for name, stop := range map[string]func(*testAPI, *robot){
		"paused":        func(a *testAPI, r *robot) { a.exec("UPDATE ai_agents SET paused = 1 WHERE id = ?", r.id) },
		"all paused":    func(a *testAPI, _ *robot) { a.exec("INSERT INTO settings (key, value) VALUES ('agents_paused', '1')") },
		"feature off":   func(a *testAPI, _ *robot) { a.exec("UPDATE settings SET value = '0' WHERE key = 'feature.agents'") },
		"token deleted": func(a *testAPI, _ *robot) { a.exec("DELETE FROM api_tokens") },
		"token expired": func(a *testAPI, _ *robot) { a.exec("UPDATE api_tokens SET expires_at = 1") },
	} {
		a := newTestAPI(t)
		a.enable("agents")
		a.site("mine")
		r := a.as(auth.RoleOwner).robot("bot", askingPolicy)
		req := httptest.NewRequest("POST", "http://localhost:8443/api/mcp", nil)
		req.Header.Set("Authorization", "Bearer "+r.token)
		c, err := a.mcpCaller(httptest.NewRecorder(), req)
		if err != nil {
			t.Fatal(err)
		}
		if res := a.callTool(t.Context(), c, "list_sites", nil); res.Error {
			t.Fatalf("%s: %s", name, res.Text)
		}
		stop(a, r)
		if res := a.callTool(t.Context(), c, "list_sites", nil); res.outcome != "denied" {
			t.Errorf("%s: the call went through", name)
		}
	}
}

func TestToolTiers(t *testing.T) {
	if _, ok := findTool("check_dns"); ok {
		t.Error("check_dns sends names out of the server")
	}
	if tier := tool(t, "run_cron").tier(); tier != policy.Change {
		t.Errorf("run_cron: %s", tier)
	}
	for _, c := range []struct {
		tool, action string
		want         policy.Tier
	}{
		{"control_service", "restart", policy.Reversible}, {"control_service", "reload", policy.Reversible}, {"control_service", "stop", policy.Change}, {"control_service", "start", policy.Change},
		{"control_stack", "restart", policy.Reversible}, {"control_stack", "stop", policy.Change}, {"control_stack", "update", policy.Change}, {"control_stack", "", policy.Change},
	} {
		if got := tool(t, c.tool).tierFor(map[string]any{"body": map[string]any{"action": c.action}}); got != c.want {
			t.Errorf("%s %s: %s", c.tool, c.action, got)
		}
	}

	a := newTestAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	call := func(action string) map[string]any {
		return map[string]any{"reason": "x", "body": map[string]any{"service": "nginx", "action": action}}
	}
	r := owner.robot("free", `{sites: ["*"], allow: {reversible: {tools: "*", approval: none}, change: [control_service]}}`)
	if text, failed := r.use("control_service", call("reload")); failed || !strings.Contains(text, "Started") {
		t.Errorf("reload: %s", text)
	}
	id := r.propose("control_service", call("stop"))
	if n := a.number("SELECT count(*) FROM change_sets WHERE id = ? AND tier = 'change'", id); n != 1 {
		t.Error("the approver doesn't see the higher tier")
	}
	if got := owner.want(200, "", "POST", decide(id), a.decision(id, true)); got["state"] == "pending" {
		t.Errorf("%v", got)
	}
	owner.robot("mild", `{sites: ["*"], allow: {reversible: "*"}}`).refused("control_service", call("stop"), "doesn't allow this action")
}

func TestOpenPortsNeedIdentity(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents", "docker")
	owner := a.as(auth.RoleOwner)
	r := owner.robot("bot", `{sites: ["*"], allow: {observe: "*", change: {tools: "*", approval: none}}}`)
	stack := func(name string, port int, open bool) map[string]any {
		return map[string]any{"reason": "x", "body": map[string]any{
			"name": name, "limits": map[string]any{"memory_mb": 512, "cpu_percent": 100, "tasks": 128},
			"compose": "services:\n  web:\n    image: nginx:1.29\n    ports: [\"" + fmt.Sprint(port) + ":80\"]\n",
			"ports":   []map[string]any{{"port": port, "container_port": 80, "protocol": "tcp", "open": open, "http": false}},
		}}
	}
	if text, failed := r.use("create_stack", stack("closed", 8090, false)); failed || !strings.Contains(text, "Started") {
		t.Fatalf("closed port: %s", text)
	}
	id := r.propose("create_stack", stack("open", 8091, true)) // although the policy lets changes run
	if list := owner.do("GET", "/change-sets?state=pending", nil).Body.String(); !strings.Contains(list, "opens in the firewall: 8091/tcp for everyone") {
		t.Errorf("the approver doesn't see the port: %s", list)
	}
	a.exec("UPDATE sessions SET reauth_at = 1")
	owner.want(403, "reauth_required", "POST", decide(id), a.decision(id, true))
	if n := a.number("SELECT count(*) FROM stacks WHERE name = 'open'"); n != 0 {
		t.Fatal("the stack was created")
	}
	a.exec("UPDATE sessions SET reauth_at = ?", time.Now().Unix())
	owner.want(200, "", "POST", decide(id), a.decision(id, true))
	if n := a.number("SELECT count(*) FROM stacks WHERE name = 'open'"); n != 1 {
		t.Error("the approval did nothing")
	}

	// An app from the catalog opens its ports when the input doesn't mention them.
	list, err := catalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, recipe := range list {
		if recipe.ID != "minecraft-java" {
			continue
		}
		opens, err := a.openPorts(map[string]any{"body": map[string]any{"name": "mc", "recipe": recipe.ID, "ports": []any{},
			"fields": map[string]any{"eula": "true"}, "limits": map[string]any{"memory_mb": 4096, "cpu_percent": 200, "tasks": 512}}}, nil)
		if err != nil || len(opens) == 0 {
			t.Errorf("%v, %v", opens, err)
		}
	}
}

func TestStaleProposal(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	owner.want(202, "", "POST", "/sites", map[string]any{"name": "shop", "certificate": false, "config": siteConfigInput("shop.example.com")})
	site := int64(a.number("SELECT id FROM sites"))
	r := owner.robot("bot", `{sites: [shop], allow: {observe: "*", change: "*"}}`)
	config := siteConfigInput("shop.example.com")
	config["hsts"] = true
	id := r.propose("update_site", map[string]any{"site_id": site, "reason": "x", "body": map[string]any{"config": config}})
	fix := siteConfigInput("shop.example.com")
	fix["maintenance"] = true
	owner.want(202, "", "PUT", fmt.Sprintf("/sites/%d", site), map[string]any{"config": fix})
	owner.want(409, "changed_since", "POST", decide(id), a.decision(id, true))
	if n := a.number(`SELECT count(*) FROM sites WHERE config LIKE '%"maintenance":true%' AND config LIKE '%"hsts":false%'`); n != 1 {
		t.Error("the approval took back what a person changed")
	}

	cron := func(command string) map[string]any {
		return map[string]any{"name": "Nightly", "schedule": "daily", "command": []string{"php", command}, "timeout_s": 60, "enabled": true}
	}
	path := fmt.Sprintf("/sites/%d/cron", site)
	owner.want(202, "", "POST", path, cron("a.php"))
	job := a.number("SELECT id FROM cron_jobs")
	run := r.propose("run_cron", map[string]any{"site_id": site, "id": job, "reason": "x"})
	list := owner.do("GET", "/change-sets?state=pending", nil).Body.String()
	if !strings.Contains(list, `(scheduled command \"Nightly\") [\"php\",\"a.php\"]`) || !strings.Contains(list, "(shop)") {
		t.Errorf("the approver sees only IDs: %s", list)
	}
	update := r.propose("update_cron", map[string]any{"site_id": site, "id": job, "reason": "x", "body": cron("b.php")})
	list = owner.do("GET", "/change-sets?state=pending", nil).Body.String()
	if !strings.Contains(list, `- command: [\"php\",\"a.php\"]\n+ command: [\"php\",\"b.php\"]`) || strings.Contains(list, "+ schedule") {
		t.Errorf("the approver doesn't see what changes: %s", list)
	}
	owner.want(202, "", "PUT", fmt.Sprintf("%s/%d", path, job), cron("c.php"))
	owner.want(409, "changed_since", "POST", decide(run), a.decision(run, true))
	owner.want(409, "changed_since", "POST", decide(update), a.decision(update, true))
	a.exec("DELETE FROM cron_jobs")
	owner.want(409, "changed_since", "POST", decide(run), a.decision(run, true))
}

func TestDecisionNamesWhatWasShown(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	owner, mine := a.as(auth.RoleOwner), a.site("mine")
	r := owner.robot("bot", `{sites: ["*"], allow: {change: "*"}}`)
	id := r.propose("suspend_site", map[string]any{"site_id": mine.ID, "reason": "x"})
	digest := func() any { return a.decision(id, true)["digest"] }
	shown := digest()
	owner.want(409, "changed", "POST", decide(id), map[string]any{"approve": true, "comment": ""})
	for _, wrong := range []string{"", "x", strings.Repeat("0", 64)} {
		owner.want(409, "changed", "POST", decide(id), map[string]any{"approve": true, "comment": "", "digest": wrong})
	}
	a.exec("UPDATE change_sets SET reason = 'another' WHERE id = ?", id)
	owner.want(409, "changed", "POST", decide(id), map[string]any{"approve": true, "comment": "", "digest": shown})
	owner.want(200, "", "POST", decide(id), map[string]any{"approve": true, "comment": "", "digest": digest()})

	a.exec("DELETE FROM change_sets")
	if next := r.propose("suspend_site", map[string]any{"site_id": mine.ID, "reason": "x"}); next <= id {
		t.Errorf("the ID %d is used again after %d", next, id)
	}
}

func TestAgentsDontSeeTheOwnersJobs(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	a.site("mine")
	dev := a.as(auth.RoleDeveloper, 1)
	owner := a.as(auth.RoleOwner)
	job := func(user int64) int64 {
		id, err := jobs.Enqueue(t.Context(), a.Store.Queries, a.Box, jobs.Spec{Kind: "system.upgrade", Title: "Install updates", Actor: "x", UserID: &user})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	mine, theirs := job(dev.user.ID), job(owner.user.ID)
	dev.want(200, "", "GET", fmt.Sprintf("/jobs/%d", mine), nil)
	r := owner.robot("bot", `{sites: [mine], allow: {observe: "*"}}`)
	r.refused("get_job", map[string]any{"id": theirs}, "no access")
	if text, _ := r.use("list_jobs", nil); strings.Contains(text, "Install updates") {
		t.Errorf("jobs: %s", text)
	}
	if text, failed := owner.robot("all", `{sites: ["*"], allow: {observe: "*"}}`).use("get_job", map[string]any{"id": theirs}); failed {
		t.Errorf("an agent for the whole server: %s", text)
	}
}

func TestSwitchingOffStopsAnswers(t *testing.T) {
	look := claudetest.Reply{Stop: "tool_use", Blocks: []map[string]any{claudetest.ToolUse("a", "list_sites", map[string]any{})}}
	for name, off := range map[string]func(*testAPI){
		"feature": func(a *testAPI) { _ = features.Set(t.Context(), a.Store, "assistant", false) },
		"consent": func(a *testAPI) { a.exec("UPDATE settings SET value = '0' WHERE key = 'ai.consent'") },
		"key":     func(a *testAPI) { a.exec("UPDATE settings SET value = '' WHERE key = 'ai.key'") },
	} {
		a, claude, owner := assistantAPI(t, look)
		front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			off(a) // while the first model call runs
			claude.ServeHTTP(w, r)
		}))
		a.ai.baseURL = front.URL
		stream := owner.do("POST", "/ai/ask", map[string]any{"text": "what runs here?"}).Body.String()
		front.Close()
		if n, calls := len(claude.Requests()), a.number("SELECT count(*) FROM tool_calls"); n != 1 || calls != 0 || !strings.Contains(stream, "switched_off") {
			t.Errorf("%s: %d model calls, %d tool calls: %s", name, n, calls, stream)
		}
	}
}

func TestStoppingAgentsCancelsTheirWork(t *testing.T) {
	stops := map[string]func(*testAPI, *person, *robot){
		"pause": func(_ *testAPI, p *person, _ *robot) { p.want(204, "", "POST", "/agents/pause", nil) },
		"off": func(_ *testAPI, p *person, _ *robot) {
			p.want(202, "", "PUT", "/features/agents", map[string]any{"enabled": false})
		},
		"delete": func(_ *testAPI, p *person, r *robot) { p.want(204, "", "DELETE", fmt.Sprintf("/agents/%d", r.id), nil) },
		"noisy": func(_ *testAPI, _ *person, r *robot) {
			for range maxDenied {
				r.use("nope", nil)
			}
		},
	}
	for name, stop := range stops {
		a := newTestAPI(t)
		a.enable("agents")
		owner, first, second := a.as(auth.RoleOwner), a.site("first"), a.site("second")
		r := owner.robot("bot", `{sites: ["*"], allow: {observe: "*", reversible: "*", change: "*"}}`)
		r.use("restart_site", map[string]any{"site_id": first.ID, "reason": "x"})
		r.use("restart_site", map[string]any{"site_id": second.ID, "reason": "x"})
		a.exec("UPDATE jobs SET state = 'running' WHERE site_id = ?", first.ID)
		id := r.propose("suspend_site", map[string]any{"site_id": first.ID, "reason": "x"})
		person := a.jobWithLog(first.ID, "started by a person")
		stop(a, owner, r)
		if n := a.number("SELECT count(*) FROM jobs WHERE state = 'running' AND cancel = 1 AND site_id = ?", first.ID); n != 1 {
			t.Errorf("%s: the running job goes on", name)
		}
		if n := a.number("SELECT count(*) FROM jobs WHERE state = 'canceled' AND finished_at > 0 AND site_id = ?", second.ID); n != 1 {
			t.Errorf("%s: the waiting job stays", name)
		}
		if n := a.number("SELECT count(*) FROM jobs WHERE state = 'queued' AND id = ?", person); n != 1 {
			t.Errorf("%s: a person's job was canceled", name)
		}
		if n := a.number("SELECT count(*) FROM change_sets WHERE state = 'pending' AND id = ?", id); n != 0 {
			t.Errorf("%s: the proposal still waits", name)
		}
	}
}

func TestSwitchingAgentsOnAgainNeedsAPerson(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	a.site("mine")
	owner := a.as(auth.RoleOwner)
	r := owner.robot("bot", askingPolicy)
	owner.want(202, "", "PUT", "/features/agents", map[string]any{"enabled": false})
	if w := r.send("tools/list", nil, nil); w.Code != 404 {
		t.Errorf("off: %d", w.Code) // before the job ran
	}
	a.enable("agents")
	if w := r.send("tools/list", nil, nil); w.Code != 401 {
		t.Errorf("the old token works again: %d", w.Code)
	}
	owner.want(409, "agent_paused", "POST", fmt.Sprintf("/agents/%d/token", r.id), nil)
	owner.want(204, "", "POST", fmt.Sprintf("/agents/%d/resume", r.id), nil)
	owner.want(200, "", "POST", fmt.Sprintf("/agents/%d/token", r.id), nil)
}

func TestLateJobOfAStoppedAgent(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	mine := a.site("mine")
	r := a.as(auth.RoleOwner).robot("bot", askingPolicy)
	job := a.jobWithLog(mine.ID, "x")
	if err := a.stopLateJob(t.Context(), &r.id, &job); err != nil || a.number("SELECT count(*) FROM jobs WHERE state = 'queued'") != 1 {
		t.Fatalf("the job of a working agent was canceled: %v", err)
	}
	a.exec("UPDATE ai_agents SET paused = 1")
	if err := a.stopLateJob(t.Context(), &r.id, &job); err != nil || a.number("SELECT count(*) FROM jobs WHERE state = 'canceled'") != 1 {
		t.Errorf("the job goes on: %v", err)
	}
}

func TestAssistantCantFloodApprovals(t *testing.T) {
	blocks := []map[string]any{}
	for i := range 12 {
		blocks = append(blocks, claudetest.ToolUse(fmt.Sprint("t", i), "restart_site", map[string]any{"site_id": 1, "reason": "x"}))
	}
	a, _, _ := assistantAPI(t, claudetest.Reply{Stop: "tool_use", Blocks: blocks}, claudetest.Reply{Stop: "end_turn", Blocks: []map[string]any{claudetest.Text("ok")}})
	mine := a.site("mine")
	dev := a.as(auth.RoleDeveloper, mine.ID)
	dev.do("POST", "/ai/ask", map[string]any{"text": "why is it slow?"})
	count := func() (waiting, alerts int) {
		return a.number("SELECT count(*) FROM change_sets WHERE state = 'pending'"), a.number("SELECT count(*) FROM alerts WHERE resolved_at = 0")
	}
	if waiting, alerts := count(); waiting != maxWaiting || alerts != 1 {
		t.Fatalf("%d proposals, %d alerts", waiting, alerts)
	}
	for id := 1; id <= maxWaiting; id++ {
		dev.want(200, "", "POST", decide(int64(id)), a.decision(int64(id), false))
		if _, alerts := count(); (alerts == 0) != (id == maxWaiting) {
			t.Errorf("%d alerts after %d decisions", alerts, id)
		}
	}
}

func TestTextLimits(t *testing.T) {
	answer := claudetest.Reply{Stop: "end_turn", Blocks: []map[string]any{claudetest.Text(`{"cause":"c","risk":"r","next_step":"n","value":"daily","explanation":"x"}`)}}
	a, claude, _ := assistantAPI(t, answer)
	low := a.as(auth.RoleDeveloper)
	long, fits := strings.Repeat("ä", maxQuestion+1), strings.Repeat("ä", maxQuestion)
	low.want(422, "invalid", "POST", "/ai/ask", map[string]any{"text": long})
	low.want(422, "invalid", "POST", "/ai/ask", map[string]any{"text": "x", "context": strings.Repeat("x", maxContext+1)})
	low.want(422, "invalid", "POST", "/ai/explain", map[string]any{"kind": "log", "text": long})
	low.want(422, "invalid", "POST", "/ai/draft", map[string]any{"kind": "cron", "text": long})
	if n := len(claude.Requests()) + a.number("SELECT count(*) FROM ai_conversations"); n != 0 {
		t.Errorf("%d requests and conversations", n)
	}
	low.want(200, "", "POST", "/ai/explain", map[string]any{"kind": "log", "text": fits})
}

func TestConversationSize(t *testing.T) {
	a, claude, owner := assistantAPI(t, claudetest.Reply{Stop: "end_turn", Blocks: []map[string]any{claudetest.Text(strings.Repeat("answer ", assistant.MaxHistory/7))}})
	owner.do("POST", "/ai/ask", map[string]any{"text": "x"})
	var size int
	if size = a.number("SELECT length(messages_enc) FROM ai_conversations"); size > 3*assistant.MaxHistory/2 {
		t.Errorf("%d bytes stored", size)
	}
	owner.want(502, "conversation_full", "POST", "/ai/ask", map[string]any{"text": "and now?", "conversation_id": 1})
	if after := a.number("SELECT length(messages_enc) FROM ai_conversations"); after != size || len(claude.Requests()) != 1 {
		t.Errorf("it went on: %d bytes, %d requests", after, len(claude.Requests()))
	}
	if body := owner.do("GET", "/ai/conversations/1", nil).Body.String(); !strings.Contains(body, "answer answer") {
		t.Error("the answer can't be read any more")
	}
}

func TestBudgetShare(t *testing.T) {
	a, claude, owner := assistantAPI(t, claudetest.Reply{Stop: "end_turn", Blocks: []map[string]any{claudetest.Text("hi")}})
	dev := a.as(auth.RoleDeveloper)
	for _, p := range []*person{owner, dev} {
		if err := a.Store.AddAiUsage(t.Context(), db.AddAiUsageParams{Month: jobs.AIMonth(), UserID: p.user.ID, CostMicro: 1000 * 10_000 / budgetShare}); err != nil {
			t.Fatal(err)
		}
	}
	dev.want(502, "budget_used", "POST", "/ai/ask", map[string]any{"text": "x"})
	if n := len(claude.Requests()) + a.number("SELECT count(*) FROM ai_conversations"); n != 0 {
		t.Errorf("%d requests and conversations", n)
	}
	if stream := owner.do("POST", "/ai/ask", map[string]any{"text": "x"}).Body.String(); !strings.Contains(stream, "event: done") {
		t.Errorf("owner: %s", stream)
	}
}

func TestDiffCantBeForged(t *testing.T) {
	got := lineDiff(nil, map[string]any{"body": map[string]any{
		"fields": map[string]any{"x\n+ body.ports: []": "v", "ports: []": "w", "rcon_password": "secret1"},
		"env":    []any{map[string]any{"name": "DB_PASSWORD", "value": "secret2"}, map[string]any{"name": "MODE", "value": "a\u2028+ b: c"}},
	}})
	want := "+ body.env[0].DB_PASSWORD: [value of DB_PASSWORD hidden, 7 characters]\n+ body.env[1].MODE: \"a\\u2028+ b: c\"\n" +
		"+ body.fields.\"ports: []\": w\n+ body.fields.\"x\\n+ body.ports: []\": v\n+ body.fields.rcon_password: [value of rcon_password hidden, 7 characters]\n"
	if got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}
