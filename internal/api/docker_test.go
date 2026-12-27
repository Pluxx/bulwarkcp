package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// dockerAgent answers the stack operations and remembers what it was asked.
type dockerAgent struct {
	mu    sync.Mutex
	calls []proto.Request
	// fail says for which requests the operation fails.
	fail func(proto.Request) bool
	out  []string
	more map[string]any // answers to other operations
}

func (d *dockerAgent) answer(op string, out any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.more == nil {
		d.more = map[string]any{}
	}
	d.more[op] = out
}

func (d *dockerAgent) serve(conn net.Conn) {
	defer conn.Close()
	var req proto.Request
	if proto.Read(conn, &req) != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, req)
	if d.fail != nil && d.fail(req) {
		_ = proto.Write(conn, proto.Response{Done: true, Error: &proto.Error{Code: "failed", Message: "boom hunter2-secret"}})
		return
	}
	var out any = struct{}{}
	if given := d.more[req.Op]; given != nil {
		out = given
	}
	if refusal, ok := out.(*proto.Error); ok {
		_ = proto.Write(conn, proto.Response{Done: true, Error: refusal})
		return
	}
	switch req.Op {
	case "stack.logs", "stack.exec":
		out = map[string]any{"lines": d.out}
	case "service.list":
		out = map[string]any{"services": []any{map[string]any{"name": "mariadb", "installed": true}}}
	case "stack.status":
		out = map[string]any{"containers": []any{}, "memory": 42}
	}
	raw, _ := json.Marshal(out)
	_ = proto.Write(conn, proto.Response{Done: true, Output: raw})
}

func (d *dockerAgent) inputs(op string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var list []string
	for _, c := range d.calls {
		if c.Op == op {
			list = append(list, string(c.Input))
		}
	}
	return list
}

// newStackAPI is an API with Docker switched on and a fake agent.
func newStackAPI(t *testing.T) (*testAPI, *dockerAgent) {
	t.Helper()
	a := newTestAPI(t)
	if err := features.Set(t.Context(), a.Store, "docker", true); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	agent := &dockerAgent{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go agent.serve(conn)
		}
	}()
	a.Agent = &ops.Client{Socket: socket}
	return a, agent
}

// work runs the worker until no job is left.
func (a *testAPI) work() {
	a.t.Helper()
	ctx, stop := context.WithCancel(a.t.Context())
	done := make(chan error, 1)
	worker := &jobs.Worker{Deps: &jobs.Deps{Store: a.Store, Box: a.Box, Agent: a.Agent, Log: a.Log, Scripts: a.Scripts}}
	go func() { done <- worker.Run(ctx, make(chan struct{})) }()
	for range 500 {
		var n int
		if err := a.Store.DB.QueryRowContext(a.t.Context(), "SELECT count(*) FROM jobs WHERE state IN ('queued','running')").Scan(&n); err == nil && n == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	if err := <-done; err != nil {
		a.t.Fatal(err)
	}
}

func (a *testAPI) stackRow(id int) db.Stack {
	a.t.Helper()
	row, err := a.Store.GetStack(a.t.Context(), int64(id))
	if err != nil {
		a.t.Fatal(err)
	}
	return row
}

func (a *testAPI) countRows(query string) (n int) {
	a.t.Helper()
	if err := a.Store.DB.QueryRowContext(a.t.Context(), query).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

const testCompose = "services:\n  web:\n    image: nginx:1.29\n    ports: [\"8080:80\"]\n"

func customStack(name, compose string, ports ...map[string]any) map[string]any {
	if ports == nil {
		ports = []map[string]any{}
	}
	return map[string]any{"name": name, "compose": compose, "ports": ports, "limits": map[string]any{"memory_mb": 512, "cpu_percent": 100, "tasks": 128}}
}

func TestStacksSwitchedOff(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	owner.want(403, "feature_off", "POST", "/stacks", customStack("web", testCompose))
	owner.want(403, "feature_off", "GET", "/recipes", nil)
	owner.want(403, "feature_off", "POST", "/compose/check", map[string]any{"compose": testCompose})
}

func TestComposeFeedbackAndPorts(t *testing.T) {
	a, _ := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	bad := "services:\n  web:\n    image: nginx:1.29\n    privileged: true\n"
	findings := p.do("POST", "/compose/check", map[string]any{"compose": bad}).Body.String()
	if !strings.Contains(findings, `"rule":"privileged"`) || !strings.Contains(findings, `"blocking":true`) {
		t.Fatalf("findings: %s", findings)
	}
	p.want(422, "invalid", "POST", "/stacks", customStack("web", bad))
	p.want(422, "invalid", "POST", "/stacks", customStack("web", testCompose, map[string]any{"port": 9999, "container_port": 80, "protocol": "tcp", "open": true, "http": false}))

	p.want(202, "", "POST", "/stacks", customStack("one", testCompose))
	if got := p.want(422, "invalid", "POST", "/stacks", customStack("two", testCompose))["message"].(string); !strings.Contains(got, "stack one") {
		t.Fatalf("clash: %s", got)
	}
	for _, port := range []string{"8443", "3306", "5432"} {
		p.want(422, "invalid", "POST", "/stacks", customStack("two", strings.Replace(testCompose, "8080:80", port+":80", 1)))
	}
	if _, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "node", Config: `{"kind":"app","port":3000,"domains":["n.test"]}`, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if got := p.want(422, "invalid", "POST", "/stacks", customStack("two", strings.Replace(testCompose, "8080:80", "2999-3001:80-82", 1)))["message"].(string); !strings.Contains(got, "site node") {
		t.Fatalf("clash: %s", got)
	}
	if n := a.countRows("SELECT count(*) FROM stacks"); n != 1 {
		t.Fatalf("refused stacks left something behind: %d", n)
	}
	a.as(auth.RoleViewer).want(403, "forbidden", "POST", "/stacks", customStack("three", testCompose))
}

func TestStackSecrets(t *testing.T) {
	const secret = "hunter2-secret"
	a, agent := newStackAPI(t)
	p, viewer := a.as(auth.RoleAdmin), a.as(auth.RoleViewer)
	p.want(202, "", "POST", "/stacks", map[string]any{
		"name": "factory", "recipe": "factorio", "ports": []any{}, "fields": map[string]string{"game_password": secret},
		"env": []map[string]string{{"name": "EXTRA", "value": "extra-value-123"}}, "limits": map[string]any{"memory_mb": 2048, "cpu_percent": 200, "tasks": 256},
	})
	a.work()
	if sent := agent.inputs("stack.apply"); len(sent) != 1 || !strings.Contains(sent[0], secret) || !strings.Contains(sent[0], `"start":true`) {
		t.Fatalf("apply: %v", sent)
	}
	if n := a.countRows("SELECT count(*) FROM firewall_rules WHERE stack_id = 1 AND port = 34197 AND protocol = 'udp' AND enabled = 1"); n != 1 {
		t.Fatalf("firewall rules: %d", n)
	}

	agent.out = []string{"password is " + secret}
	bodies := []string{
		p.do("GET", "/stacks", nil).Body.String(), p.do("GET", "/stacks/1", nil).Body.String(),
		p.do("GET", "/stacks/1/logs", nil).Body.String(), p.do("POST", "/stacks/1/console", map[string]any{"command": "/promote " + secret}).Body.String(),
	}
	for _, body := range bodies {
		if strings.Contains(body, secret) || strings.Contains(body, "extra-value-123") {
			t.Fatalf("secret in response: %s", body)
		}
	}
	if !strings.Contains(bodies[1], `"env":[{"name":"EXTRA"}]`) || !strings.Contains(bodies[2], "password is ***") {
		t.Fatalf("names and logs: %s %s", bodies[1], bodies[2])
	}
	if sent := agent.inputs("stack.exec"); len(sent) != 1 || !strings.Contains(sent[0], `"command":["rcon","/promote","`+secret) {
		t.Fatalf("exec: %v", sent)
	}
	if seen := viewer.do("GET", "/stacks/1", nil).Body.String(); strings.Contains(seen, "compose") || strings.Contains(seen, "EXTRA") {
		t.Fatalf("viewer: %s", seen)
	}
	viewer.want(403, "forbidden", "POST", "/stacks/1/console", map[string]any{"command": "x"})
	p.want(422, "invalid", "POST", "/stacks/1/console", map[string]any{"command": "x", "service": "other"})
	for _, table := range []string{"audit", "jobs", "job_logs", "events"} {
		column := map[string]string{"audit": "detail", "jobs": "title || error || result", "job_logs": "line", "events": "data"}[table]
		if n := a.countRows("SELECT count(*) FROM " + table + " WHERE " + column + " LIKE '%" + secret + "%'"); n != 0 {
			t.Fatalf("secret in %s", table)
		}
	}

	// An empty value and an omitted password keep what is stored.
	p.want(202, "", "PUT", "/stacks/1", map[string]any{
		"name": "factory", "ports": []any{}, "fields": map[string]string{"game_password": ""},
		"env": []map[string]string{{"name": "EXTRA", "value": ""}}, "limits": map[string]any{"memory_mb": 2048, "cpu_percent": 200, "tasks": 256},
	})
	a.work()
	if sent := agent.inputs("stack.apply"); len(sent) != 2 || !strings.Contains(sent[1], secret) || !strings.Contains(sent[1], "extra-value-123") {
		t.Fatalf("update: %v", sent)
	}

	p.want(202, "", "DELETE", "/stacks/1", nil)
	a.work()
	if a.countRows("SELECT count(*) FROM stacks")+a.countRows("SELECT count(*) FROM firewall_rules") != 0 || len(agent.inputs("stack.delete")) != 1 {
		t.Fatal("the stack is still there")
	}
}

func TestStackFailures(t *testing.T) {
	a, agent := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	agent.fail = func(r proto.Request) bool { return r.Op == "stack.apply" }
	p.want(202, "", "POST", "/stacks", customStack("web", testCompose))
	p.want(409, "busy", "PUT", "/stacks/1", customStack("web", testCompose))
	a.work()
	if row := a.stackRow(1); row.State != "failed" || row.LastError == "" {
		t.Fatalf("failed create: %+v", row)
	}
	p.want(409, "not_started", "POST", "/stacks/1/action", map[string]any{"action": "update"})
	agent.fail = nil
	p.want(202, "", "POST", "/stacks/1/action", map[string]any{"action": "start"})
	a.work()
	if row := a.stackRow(1); row.State != "active" || row.LastError != "" {
		t.Fatalf("retry: %+v", row)
	}

	next := strings.Replace(testCompose, "8080:80", "9090:80", 1)
	agent.fail = func(r proto.Request) bool { return r.Op == "stack.apply" && strings.Contains(string(r.Input), "9090") }
	p.want(202, "", "PUT", "/stacks/1", customStack("web", next))
	p.want(422, "invalid", "POST", "/stacks", customStack("other", testCompose)) // the old port stays reserved
	p.want(422, "invalid", "POST", "/stacks", customStack("other", next))
	a.work()
	row := a.stackRow(1)
	if row.State != "active" || row.Compose != testCompose || !strings.Contains(row.LastError, "previous version is kept") {
		t.Fatalf("failed update: %+v", row)
	}
	if ports := jobs.StackPorts(row.Ports); len(ports) != 1 || ports[0].Port != 8080 || strings.Contains(row.Ports, "9090") {
		t.Fatalf("ports: %s", row.Ports)
	}
	if sent := agent.inputs("stack.apply"); !strings.Contains(sent[len(sent)-1], "8080") {
		t.Fatalf("the previous version was not applied again: %v", sent)
	}

	agent.fail = nil
	p.want(202, "", "PUT", "/stacks/1", customStack("web", next, map[string]any{"port": 9090, "container_port": 80, "protocol": "tcp", "open": true, "http": false}))
	a.work()
	if row := a.stackRow(1); strings.Contains(row.Ports, "8080") || row.State != "active" {
		t.Fatalf("after update: %+v", row)
	}
	p.want(202, "", "POST", "/stacks/1/action", map[string]any{"action": "stop"})
	a.work()
	if a.stackRow(1).State != "stopped" || a.countRows("SELECT count(*) FROM firewall_rules WHERE enabled = 0 AND port = 9090") != 1 {
		t.Fatal("stop must close the ports")
	}
	p.want(202, "", "POST", "/stacks/1/action", map[string]any{"action": "update"})
	a.work()
	sent := agent.inputs("stack.control")
	if !slices.ContainsFunc(sent, func(s string) bool { return strings.Contains(s, `"pull"`) }) || strings.Contains(sent[len(sent)-1], `"start"`) {
		t.Fatalf("a stopped stack only pulls: %v", sent)
	}
}

func TestRecipeCatalog(t *testing.T) {
	a, _ := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	body := p.do("GET", "/recipes", nil).Body.String()
	if !strings.Contains(body, `"id":"minecraft-java"`) || strings.Contains(body, "rcon_password") {
		t.Fatalf("catalog: %.300s", body)
	}
}

func TestStackConvertKeepsRecipeSecrets(t *testing.T) {
	a, agent := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	limits := map[string]any{"memory_mb": 2048, "cpu_percent": 200, "tasks": 256}
	p.want(202, "", "POST", "/stacks", map[string]any{"name": "factory", "recipe": "factorio", "ports": []any{}, "fields": map[string]string{"game_password": "hunter2-secret"}, "limits": limits})
	a.work()
	p.want(202, "", "PUT", "/stacks/1", map[string]any{"name": "factory", "compose": testCompose, "ports": []any{}, "env": []any{}, "limits": limits})
	a.work()
	if sent := agent.inputs("stack.apply"); len(sent) != 2 || !strings.Contains(sent[1], "hunter2-secret") {
		t.Fatalf("apply: %v", sent)
	}
	if row := a.stackRow(1); row.Recipe != "" || row.FieldsEnc != nil {
		t.Fatalf("still a recipe stack: %+v", row)
	}
}

func TestStackPortsAndFirewall(t *testing.T) {
	a, _ := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	open := strings.Replace(testCompose, `"8080:80"`, `"8080:80", "81", {target: 82, protocol: udp}`, 1)
	p.want(202, "", "POST", "/stacks", customStack("web", open))
	a.work()
	body := p.do("GET", "/stacks/1", nil).Body.String()
	for _, want := range []string{
		`"port":8080`, `{"container_port":81,"http":false,"open":false,"port":0,"protocol":"tcp"}`,
		`{"container_port":82,"http":false,"open":false,"port":0,"protocol":"udp"}`, `"firewall_active":false`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body)
		}
	}
	// The form sends back what it got; such a port can't be opened in the firewall.
	back := []map[string]any{
		{"port": 0, "container_port": 81, "protocol": "tcp", "open": true, "http": false},
		{"port": 0, "container_port": 83, "protocol": "tcp", "open": true, "http": false},
	}
	p.want(202, "", "PUT", "/stacks/1", customStack("web", open, back...))
	a.work()
	if n := a.countRows("SELECT count(*) FROM firewall_rules"); n != 0 {
		t.Errorf("%d firewall rules", n)
	}
	p.want(202, "", "POST", "/stacks", customStack("two", strings.Replace(open, "8080", "8081", 1)))
}

func TestStackSecretsNeedConfirmation(t *testing.T) {
	a, _ := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	input := customStack("web", testCompose)
	input["env"] = []map[string]string{{"name": "TOKEN", "value": "s3cret-value"}}
	p.want(202, "", "POST", "/stacks", input)
	if body := p.do("POST", "/stacks/1/secrets", nil).Body.String(); !strings.Contains(body, "s3cret-value") {
		t.Fatalf("secrets: %s", body)
	}
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sessions SET reauth_at = 1"); err != nil {
		t.Fatal(err)
	}
	p.want(403, "reauth_required", "POST", "/stacks/1/secrets", nil)
	p.want(403, "reauth_required", "POST", "/stacks/1/console", map[string]any{"command": "env", "service": "web"})
	a.work()
	p.want(202, "", "PUT", "/stacks/1", input)
	a.work()

	// So can the stored variables of a stack that was written by hand.
	change := func(env []map[string]string) map[string]any {
		next := customStack("web", strings.Replace(testCompose, "nginx:1.29", "nginx:1.30", 1))
		if env != nil {
			next["env"] = env
		}
		return next
	}
	p.want(403, "reauth_required", "PUT", "/stacks/1", change(nil))
	p.want(403, "reauth_required", "PUT", "/stacks/1", change([]map[string]string{{"name": "TOKEN", "value": ""}}))
	_, token, err := a.Auth.NewAPIToken(t.Context(), p.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ci := &person{api: a, header: map[string][]string{"Authorization": {"Bearer " + token}}}
	ci.want(403, "browser_only", "PUT", "/stacks/1", change(nil))
	same := customStack("web", testCompose)
	same["limits"] = map[string]any{"memory_mb": 1024, "cpu_percent": 100, "tasks": 128}
	p.want(202, "", "PUT", "/stacks/1", same)
	a.work()
	ci.want(202, "", "PUT", "/stacks/1", change([]map[string]string{{"name": "TOKEN", "value": "s3cret-value"}}))

	// Under a Compose file of one's own, the generated passwords of a recipe can be printed.
	limits := map[string]any{"memory_mb": 2048, "cpu_percent": 200, "tasks": 256}
	p.want(202, "", "POST", "/stacks", map[string]any{"name": "factory", "recipe": "factorio", "ports": []any{}, "limits": limits})
	a.work()
	own := map[string]any{"name": "factory", "compose": strings.Replace(testCompose, "8080", "8081", 1), "ports": []any{}, "limits": limits}
	p.want(403, "reauth_required", "PUT", "/stacks/2", own)
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sessions SET reauth_at = unixepoch()"); err != nil {
		t.Fatal(err)
	}
	p.want(202, "", "PUT", "/stacks/2", own)
	a.as(auth.RoleViewer).want(403, "forbidden", "GET", "/stacks", nil)
}

func TestStackDetailForEditing(t *testing.T) {
	a, _ := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	ref := p.want(202, "", "POST", "/stacks", map[string]any{
		"name": "cloud", "recipe": "nextcloud", "ports": []any{}, "fields": map[string]string{"domain": "cloud.example.com"},
		"limits": map[string]any{"memory_mb": 3072, "cpu_percent": 200, "tasks": 1024},
	})
	if ref["stack_id"] != float64(1) {
		t.Fatalf("no id of the new stack: %v", ref)
	}
	a.work()
	got := p.want(200, "", "GET", "/stacks/1", nil)
	if volumes := fmt.Sprint(got["volumes"]); volumes != "[app db]" {
		t.Errorf("volumes: %s", volumes)
	}
	if got["restart_needed"] != false {
		t.Errorf("restart_needed: %v", got["restart_needed"])
	}
	fields := map[string]map[string]any{}
	for _, f := range got["fields"].([]any) {
		field := f.(map[string]any)
		fields[field["name"].(string)] = field
	}
	if fields["domain"]["value"] != "cloud.example.com" {
		t.Errorf("domain: %v", fields["domain"])
	}
	if secret := fields["admin_password"]; secret["set"] != true || secret["value"] != nil {
		t.Errorf("a password must only say that it is set: %v", secret)
	}
	if _, listed := fields["db_password"]; listed {
		t.Error("internal secrets are listed")
	}
	if seen := a.as(auth.RoleViewer).do("GET", "/stacks/1", nil).Body.String(); strings.Contains(seen, "cloud.example.com") {
		t.Error("only admins get the form's answers")
	}
	p.want(202, "", "POST", "/stacks", customStack("web", testCompose, map[string]any{"port": 8080, "container_port": 80, "protocol": "tcp", "open": true, "http": false}))
	a.work()
	if rules := p.do("GET", "/firewall", nil).Body.String(); !strings.Contains(rules, `"stack_id":2`) {
		t.Errorf("the rule of a stack names it: %s", rules)
	}
	a.Agent = &ops.Client{Socket: filepath.Join(t.TempDir(), "none")}
	if without := p.want(200, "", "GET", "/stacks/1", nil); without["restart_needed"] != nil {
		t.Errorf("without the agent: %v", without["restart_needed"])
	}
}
