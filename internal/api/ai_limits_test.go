package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/assistant"
	"bulwarkcp/internal/assistant/packtest"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/policy"
	"bulwarkcp/internal/siteconf"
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
	req := httptest.NewRequest(http.MethodPost, "http://localhost:8443/api/mcp", strings.NewReader("["+call+","+call+"]"))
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
		req := httptest.NewRequest(http.MethodPost, "http://localhost:8443/api/mcp", nil)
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
	r.propose("create_stack", stack("closed", 8090, false))    // a Compose file of its own decides what runs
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
		spec, err := a.proposedStack(map[string]any{"body": map[string]any{"name": "mc", "recipe": recipe.ID, "ports": []any{},
			"fields": map[string]any{"eula": "true"}, "limits": map[string]any{"memory_mb": 4096, "cpu_percent": 200, "tasks": 512}}}, nil)
		if opens := openPorts(spec); err != nil || len(opens) == 0 {
			t.Errorf("%v, %v", opens, err)
		}
	}
}

// A new Compose file can print the stored variables, so a person with a confirmed identity decides about each.
func TestAgentCantReadStackSecrets(t *testing.T) {
	a, _ := newStackAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	for i, name := range []string{"web", "other"} {
		input := customStack(name, strings.Replace(testCompose, "8080", fmt.Sprint(8080+i), 1))
		input["env"] = []map[string]string{{"name": "TOKEN", "value": "s3cret-value"}}
		owner.want(202, "", "POST", "/stacks", input)
	}
	a.work()
	r := owner.robot("free", `{sites: ["*"], allow: {observe: "*", change: {tools: "*", approval: none}}}`)
	rewrite := func(image string) map[string]any {
		return map[string]any{"id": 1, "reason": "x", "body": map[string]any{"compose": strings.Replace(testCompose, "nginx:1.29", image, 1)}}
	}
	id := r.propose("update_stack", rewrite("nginx:1.30")) // although the policy lets changes run
	if list := owner.do("GET", "/change-sets?state=pending", nil).Body.String(); !strings.Contains(list, "can read the stored values of: TOKEN") || strings.Contains(list, "s3cret") {
		t.Errorf("the approver sees: %s", list)
	}
	a.exec("UPDATE sessions SET reauth_at = 1")
	owner.want(403, "reauth_required", "POST", decide(id), a.decision(id, true))
	a.exec("UPDATE sessions SET reauth_at = unixepoch()")
	similar := a.decision(id, true)
	similar["similar"] = true
	owner.want(409, "conflict", "POST", decide(id), similar) // each one alone
	delete(similar, "similar")
	if got := owner.want(200, "", "POST", decide(id), similar); got["state"] != "applied" {
		t.Fatalf("%v", got)
	}
	if n := a.number("SELECT count(*) FROM stacks WHERE id = 1 AND compose LIKE '%nginx:1.30%'"); n != 1 {
		t.Error("the approval did nothing")
	}
	a.work()
	r.propose("update_stack", rewrite("nginx:1.31"))
}

func TestSteeringVariablesNeedAPerson(t *testing.T) {
	env := func(pairs ...string) (list []ops.Env) {
		for i := 0; i < len(pairs); i += 2 {
			list = append(list, ops.Env{Name: pairs[i], Value: pairs[i+1]})
		}
		return list
	}
	old := env("TAG", "1", "OTHER", "x")
	for _, c := range []struct {
		compose string
		env     []ops.Env
		want    bool
	}{
		{"image: a:$TAG", old, false},
		{"image: a:$TAG", env("TAG", "2", "OTHER", "x"), true},
		{"image: a:${TAG:-3}", env("OTHER", "x"), true},
		{"image: a:$TAG", env("TAG", "1", "OTHER", "y"), false},
		{"image: a:$TAG", env("TAG", "1", "OTHER", "x", "COMPOSE_PROFILES", "debug"), true},
		{"env_file: .env", env("TAG", "1", "OTHER", "y"), true},
	} {
		if got := steersCompose(c.compose, c.env, old); got != c.want {
			t.Errorf("%s with %v: %v", c.compose, c.env, got)
		}
	}

	a, _ := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	stack := func(token, tag string) map[string]any {
		in := customStack("web", strings.Replace(testCompose, "nginx:1.29", "nginx:${TAG}", 1))
		in["env"] = []map[string]string{{"name": "TOKEN", "value": token}, {"name": "TAG", "value": tag}}
		return in
	}
	p.want(202, "", "POST", "/stacks", stack("s3cret-value", "1.29"))
	a.work()
	a.exec("UPDATE sessions SET reauth_at = 1")
	p.want(403, "reauth_required", "PUT", "/stacks/1", stack("", "1.30"))
	p.want(202, "", "PUT", "/stacks/1", stack("s3cret-value", "1.30")) // knows it already
}

// Nothing above a tool call recovers when an agent makes it.
func TestPanicInAToolIsAnError(t *testing.T) {
	a := newTestAPI(t)
	res := a.callTool(t.Context(), toolCaller{}, "get_job", nil)
	if !res.Error || res.Text != "Something went wrong in the panel." {
		t.Errorf("%+v", res)
	}
}

func TestGrantsEndWithTheirRules(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	owner, mine := a.as(auth.RoleOwner), a.site("mine")
	r := owner.robot("bot", askingPolicy)
	grant := func(policy string) int {
		t.Helper()
		err := a.storeGrant(t.Context(), agentGrant{policy: policy, AgentID: r.id, Tool: "x", SiteID: mine.ID, GrantedBy: owner.user.ID, ExpiresAt: time.Now().Add(similar).Unix()})
		if err != nil {
			t.Fatal(err)
		}
		return a.number("SELECT count(*) FROM agent_grants")
	}
	if n := grant("{}"); n != 0 {
		t.Error("allowed under another policy")
	}
	a.exec("UPDATE ai_agents SET paused = 1")
	if n := grant(askingPolicy); n != 0 {
		t.Error("allowed for a paused agent")
	}
	a.exec("UPDATE ai_agents SET paused = 0")
	if n := grant(askingPolicy); n != 1 {
		t.Error("not allowed at all")
	}
	owner.want(204, "", "POST", fmt.Sprintf("/agents/%d/resume", r.id), nil)
	if n := a.number("SELECT count(*) FROM agent_grants"); n != 0 {
		t.Error("came back with the agent")
	}
}

func TestCertificateGrantNamesItsDomains(t *testing.T) {
	a := newTestAPI(t)
	key := func(account any, names ...any) string {
		t.Helper()
		k, site, err := a.similarTo(t.Context(), tool(t, "request_certificate"), map[string]any{"site_id": json.Number("1"), "body": map[string]any{"domains": names, "challenge": "dns-01", "dns_account_id": account, "site_id": json.Number("1")}})
		if err != nil || site != 1 {
			t.Fatal(k, site, err)
		}
		return k
	}
	one := json.Number("1")
	if key(one, "a.test", "B.test") != key(one, "b.test", "a.test") {
		t.Error("the order counts")
	}
	if key(one, "a.test") == key(one, "a.test", "b.test") || key(one, "a.test") == key(json.Number("2"), "a.test") || key(one, "a.test b.test") == key(one, "a.test", "b.test") {
		t.Error("another certificate counts as the same")
	}
}

func TestSimilarMeansTheSameTarget(t *testing.T) {
	a, _ := newStackAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	for i, name := range []string{"web", "other"} {
		owner.want(202, "", "POST", "/stacks", customStack(name, strings.Replace(testCompose, "8080", fmt.Sprint(8080+i), 1)))
	}
	a.work()
	r := owner.robot("bot", `{sites: ["*"], allow: {observe: "*", reversible: "*", change: "*"}}`)
	allow := func(id int64, status int, code string) {
		t.Helper()
		decision := a.decision(id, true)
		decision["similar"] = true
		owner.want(status, code, "POST", decide(id), decision)
	}
	stack := func(id int) map[string]any {
		return map[string]any{"id": id, "reason": "x", "body": map[string]any{"action": "stop"}}
	}
	service := func(name string) map[string]any {
		return map[string]any{"reason": "x", "body": map[string]any{"service": name, "action": "stop"}}
	}
	allow(r.propose("control_stack", stack(1)), 200, "")
	a.work()
	allow(r.propose("control_service", service("nginx")), 200, "")
	for tool, input := range map[string]map[string]any{"control_stack": stack(1), "control_service": service("nginx")} {
		if text, failed := r.use(tool, input); failed || !strings.Contains(text, "Started") {
			t.Errorf("the same %s: %s", tool, text)
		}
	}
	r.propose("control_stack", stack(2))
	r.propose("control_service", service("mariadb"))
	a.exec("UPDATE stacks SET created_at = created_at + 5 WHERE id = 1") // deleted, and another one got its ID
	r.propose("control_stack", stack(1))

	id := r.propose("upgrade_packages", map[string]any{"reason": "x", "body": map[string]any{"security_only": true}})
	allow(id, 409, "conflict")
	if n := a.number("SELECT count(*) FROM change_sets WHERE id = ? AND state = 'pending'", id); n != 1 {
		t.Error("the refused decision used up the proposal")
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
	look := packtest.Reply{Blocks: []packtest.Block{packtest.ToolUse("a", "list_sites", map[string]any{})}}
	for name, off := range map[string]func(*testAPI){
		"feature": func(a *testAPI) { _ = features.Set(t.Context(), a.Store, "assistant", false) },
		"consent": func(a *testAPI) { a.exec("DELETE FROM ai_consents") },
		"key":     func(a *testAPI) { a.exec("UPDATE ai_providers SET key_enc = x''") },
	} {
		a, claude, owner := assistantAPI(t)
		look.Before = func() { off(a) } // while the first model call runs
		claude.Then(look)
		stream := owner.do("POST", "/ai/ask", map[string]any{"text": "what runs here?"}).Body.String()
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
	a.exec("UPDATE jobs SET kind = 'site.restart' WHERE id = ?", job)
	if err := a.stopLateJob(t.Context(), &r.id, &job); err != nil || a.number("SELECT count(*) FROM jobs WHERE state = 'canceled'") != 1 {
		t.Errorf("the job goes on: %v", err)
	}
	a.exec("UPDATE jobs SET state = 'queued', finished_at = 0, kind = 'cron.apply' WHERE id = ?", job)
	if err := a.stopLateJob(t.Context(), &r.id, &job); err != nil || a.number("SELECT count(*) FROM jobs WHERE state = 'queued' AND cancel = 1") != 1 {
		t.Errorf("a stored change isn't taken back: %v", err)
	}
	a.exec("UPDATE jobs SET cancel = 0, kind = 'site.suspend' WHERE id = ?", job)
	if err := a.stopLateJob(t.Context(), &r.id, &job); err != nil || a.number("SELECT count(*) FROM jobs WHERE state = 'queued' AND cancel = 0") != 1 {
		t.Errorf("a change that is stored already was stopped: %v", err)
	}
}

func TestAssistantCantFloodApprovals(t *testing.T) {
	blocks := []packtest.Block{}
	for i := range 12 {
		blocks = append(blocks, packtest.ToolUse(fmt.Sprint("t", i), "restart_site", map[string]any{"site_id": 1, "reason": "x"}))
	}
	a, _, _ := assistantAPI(t, packtest.Reply{Blocks: blocks}, packtest.Reply{Blocks: []packtest.Block{packtest.Text("ok")}})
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
	answer := packtest.Reply{Blocks: []packtest.Block{packtest.Text(`{"cause":"c","risk":"r","next_step":"n"}`)}}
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
	a, claude, owner := assistantAPI(t, packtest.Reply{Blocks: []packtest.Block{packtest.Text(strings.Repeat("answer ", assistant.MaxHistory/7))}})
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
	a, claude, owner := assistantAPI(t, packtest.Reply{Blocks: []packtest.Block{packtest.Text("hi")}})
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
	want := "+ body.env[0].DB_PASSWORD: secret2\n+ body.env[1].MODE: \"a\\u2028+ b: c\"\n" +
		"+ body.fields.\"ports: []\": w\n+ body.fields.\"x\\n+ body.ports: []\": v\n+ body.fields.rcon_password: secret1\n"
	if got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

// A command of the model's choice can read and print the variables of its site.
func TestOwnCommandsNeedAPerson(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	owner, site := a.as(auth.RoleOwner), a.site("shop")
	r := owner.robot("free", `{sites: ["*"], allow: {observe: "*", change: {tools: "*", approval: none}}}`)
	command := func(file string) map[string]any {
		return map[string]any{"name": "Nightly", "schedule": "daily", "command": []string{"php", file}, "timeout_s": 60, "enabled": true}
	}
	create := map[string]any{"site_id": site.ID, "reason": "x", "body": command("a.php")}
	id := r.propose("create_cron", create)

	similar := a.decision(id, true)
	similar["similar"] = true
	owner.want(409, "conflict", "POST", decide(id), similar)
	a.exec("UPDATE sessions SET reauth_at = 0")
	owner.want(403, "reauth_required", "POST", decide(id), a.decision(id, true))
	if n := a.number("SELECT count(*) FROM cron_jobs") + a.number("SELECT count(*) FROM agent_grants"); n != 0 {
		t.Fatal("something was stored without a confirmed identity")
	}
	a.exec("UPDATE sessions SET reauth_at = unixepoch()")
	owner.want(200, "", "POST", decide(id), a.decision(id, true))

	job := a.number("SELECT id FROM cron_jobs")
	r.propose("update_cron", map[string]any{"site_id": site.ID, "id": job, "reason": "x", "body": command("b.php")})
	r.propose("create_cron", create) // an earlier approval changes nothing
	if text, failed := r.use("run_cron", map[string]any{"site_id": site.ID, "id": job, "reason": "x"}); failed || !strings.Contains(text, "Started") {
		t.Errorf("an unchanged command: %s", text)
	}
}

// Somebody saves the same settings between the check of a proposal and its change.
func TestChangeComparesWithinItsTransaction(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	owner.want(202, "", "POST", "/sites", map[string]any{"name": "shop", "certificate": false, "config": siteConfigInput("shop.example.com")})
	siteID := int64(a.number("SELECT id FROM sites"))
	site, err := a.Store.GetSite(t.Context(), siteID)
	if err != nil {
		t.Fatal(err)
	}
	same := func(site db.Site) (apigen.SiteConfig, error) { return siteconf.Parse(site) }
	p, err := a.Auth.PrincipalFor(t.Context(), owner.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	ctx := withBase(context.WithValue(t.Context(), ctxKey{}, &request{who: p, detail: map[string]any{}}), target{state: site.Config}.base())
	if _, err := a.changeConfig(ctx, siteID, same); err != nil {
		t.Fatalf("unchanged: %v", err)
	}
	a.exec(`UPDATE sites SET config = replace(config, '"maintenance":false', '"maintenance":true')`)
	if _, err := a.changeConfig(ctx, siteID, same); !errors.Is(err, errChangedSince) {
		t.Errorf("a changed site: %v", err)
	}

	id, err := a.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: siteID, Name: "n", Schedule: "daily", Command: `["true"]`, TimeoutS: 60, Enabled: 1})
	if err != nil {
		t.Fatal(err)
	}
	row, err := a.Store.GetCronJob(t.Context(), db.GetCronJobParams{ID: id, SiteID: siteID})
	if err != nil {
		t.Fatal(err)
	}
	ctx = withBase(ctx, target{state: row}.base())
	a.exec(`UPDATE cron_jobs SET command = '["false"]'`)
	_, err = a.UpdateCron(ctx, apigen.UpdateCronRequestObject{SiteID: siteID, ID: id, Body: &apigen.CronInput{Name: "n", Schedule: "daily", Command: []string{"php", "x"}, TimeoutS: 60, Enabled: true}})
	if !errors.Is(err, errChangedSince) {
		t.Errorf("a changed command: %v", err)
	}
	if _, err := a.RunCron(ctx, apigen.RunCronRequestObject{SiteID: siteID, ID: id}); !errors.Is(err, errChangedSince) {
		t.Errorf("another command than the approved one runs: %v", err)
	}
	run, _ := findTool("run_cron") // the base reaches the handler through the router as well
	ids := map[string]any{"site_id": json.Number(fmt.Sprint(siteID)), "id": json.Number(fmt.Sprint(id))}
	if _, err := a.runTool(ctx, p, from(ctx), run, ids, map[string]any{}); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Errorf("through the router: %v", err)
	}
	if n := a.number(`SELECT count(*) FROM cron_jobs WHERE command = '["false"]'`); n != 1 {
		t.Error("the later change is lost")
	}
}

// The command of an app reaches as far as a scheduled one.
func TestOwnProgramsNeedAPerson(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	owner := a.as(auth.RoleOwner)
	app := siteConfigInput("shop.example.com")
	app["kind"], app["command"], app["port"] = "app", []string{"node", "server.js"}, 3000
	owner.want(202, "", "POST", "/sites", map[string]any{"name": "shop", "certificate": false, "config": app})
	owner.want(202, "", "POST", "/sites", map[string]any{"name": "plain", "certificate": false, "config": siteConfigInput("plain.example.com")})
	shop, plain := int64(a.number("SELECT id FROM sites WHERE name = 'shop'")), int64(a.number("SELECT id FROM sites WHERE name = 'plain'"))
	r := owner.robot("free", `{sites: ["*"], allow: {observe: "*", change: {tools: "*", approval: none}}}`)
	update := func(site int64, change map[string]any) map[string]any {
		return map[string]any{"site_id": site, "reason": "x", "body": map[string]any{"config": change}}
	}
	env := func(name string) map[string]any {
		return map[string]any{"site_id": shop, "reason": "x", "body": map[string]any{"name": name, "value": "x"}}
	}
	id := r.propose("update_site", update(shop, map[string]any{"command": []string{"node", "-e", "1"}}))
	r.propose("update_site", update(shop, map[string]any{"kind": "static", "command": []string{}, "port": 0}))
	r.propose("update_site", update(plain, map[string]any{"kind": "app", "command": []string{"node", "-e", "1"}, "port": 3001}))
	r.propose("update_site", update(plain, map[string]any{"kind": "php"}))
	worker := func(command ...string) map[string]any {
		return map[string]any{"workers": []any{map[string]any{"name": "w", "command": command, "count": 1, "memory_mb": 128}}}
	}
	r.propose("update_site", update(plain, worker("sh", "-c", "env")))
	r.propose("set_env", env("NODE_OPTIONS"))
	r.propose("set_env", env("npm_config_script_shell"))

	similar := a.decision(id, true)
	similar["similar"] = true
	owner.want(409, "conflict", "POST", decide(id), similar)
	a.exec("UPDATE sessions SET reauth_at = 0")
	owner.want(403, "reauth_required", "POST", decide(id), a.decision(id, true))
	if n := a.number(`SELECT count(*) FROM sites WHERE config LIKE '%"-e"%'`) + a.number("SELECT count(*) FROM agent_grants") + a.number("SELECT count(*) FROM site_env"); n != 0 {
		t.Fatal("something was stored without a confirmed identity")
	}

	// Everything else follows the policy, also when the unchanged command is sent along.
	for tool, args := range map[string]map[string]any{"update_site": update(shop, map[string]any{"hsts": true, "kind": "app", "command": []string{"node", "server.js"}}), "set_env": env("NODE_ENV")} {
		if text, failed := r.use(tool, args); failed || !strings.Contains(text, "Started") {
			t.Errorf("%s: %s", tool, text)
		}
	}
	a.exec("UPDATE sessions SET reauth_at = unixepoch()")
	id = r.propose("update_site", update(shop, map[string]any{"command": []string{"node", "-e", "2"}}))
	owner.want(200, "", "POST", decide(id), a.decision(id, true))
	if n := a.number(`SELECT count(*) FROM sites WHERE config LIKE '%"-e","2"%'`); n != 1 {
		t.Error("the approved command isn't stored")
	}

	// An approval for an hour doesn't reach commands.
	asks := owner.robot("asks", `{sites: ["*"], allow: {change: "*"}}`)
	id = asks.propose("update_site", update(plain, map[string]any{"hsts": true}))
	similar = a.decision(id, true)
	similar["similar"] = true
	owner.want(200, "", "POST", decide(id), similar)
	if text, failed := asks.use("update_site", update(plain, map[string]any{"hsts": false})); failed || !strings.Contains(text, "Started") {
		t.Errorf("a similar change: %s", text)
	}
	asks.propose("update_site", update(plain, map[string]any{"kind": "app", "command": []string{"node", "-e", "3"}, "port": 3002}))
}

func TestOwnProgram(t *testing.T) {
	config := func(kind string, command ...any) map[string]any {
		return map[string]any{"body": map[string]any{"config": map[string]any{"kind": kind, "command": command}}}
	}
	workers := func(commands ...string) map[string]any {
		list := []any{}
		for _, command := range commands {
			list = append(list, map[string]any{"name": "w", "command": []any{command}})
		}
		return map[string]any{"kind": "php", "workers": list}
	}
	with := func(config map[string]any) map[string]any {
		return map[string]any{"body": map[string]any{"config": config}}
	}
	if !ownProgram("create_site", with(workers("a")), nil) || !ownProgram("update_site", with(workers("a", "b")), workers("a")) {
		t.Error("a new worker needs no person")
	}
	if ownProgram("update_site", with(workers("a")), workers("a", "b")) || ownProgram("update_site", with(workers()), workers("a")) {
		t.Error("a worker less needs a person")
	}
	for name, c := range map[string]struct {
		tool string
		args map[string]any
		want bool
	}{
		"a new app": {"create_site", config("app", "node"), true}, "a hidden command": {"create_site", config("php", "node"), true}, "a new PHP site": {"create_site", config("php"), false}, "a proxy": {"create_site", config("proxy"), true},
		"an HTTP proxy": {"set_env", map[string]any{"body": map[string]any{"name": "https_proxy"}}, true}, "a home": {"set_env", map[string]any{"body": map[string]any{"name": "HOME"}}, true},
		"running": {"run_cron", nil, false}, "deploying": {"deploy_site", nil, false},
		"git": {"set_env", map[string]any{"body": map[string]any{"name": "GIT_SSH_COMMAND"}}, true}, "preload": {"set_env", map[string]any{"body": map[string]any{"name": "LD_PRELOAD"}}, true}, "java": {"set_env", map[string]any{"body": map[string]any{"name": "JAVA_TOOL_OPTIONS"}}, true},
		"python": {"set_env", map[string]any{"body": map[string]any{"name": "PYTHONPATH"}}, true}, "a key": {"set_env", map[string]any{"body": map[string]any{"name": "GEMINI_API_KEY"}}, false}, "a path": {"set_env", map[string]any{"body": map[string]any{"name": "UPLOAD_PATH"}}, false},
	} {
		if got := ownProgram(c.tool, c.args, nil); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
