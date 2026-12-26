package api

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/modules"
)

const (
	fabricMod  = "P7dR8mSH:bQZpGIz0"
	lithiumMod = "gvQqBUqZ:Oa9ZDzZq"
)

// fakeScripts answers for the runner.
type fakeScripts struct {
	answer modules.Answer
	fail   error
	during func() // while the script runs
	asked  []modules.Request
}

func (f *fakeScripts) Ask(_ context.Context, req modules.Request) (modules.Answer, error) {
	f.asked = append(f.asked, req)
	if req.Call == modules.CallCheck {
		return modules.Answer{Protocol: modules.Version}, f.fail
	}
	if f.during != nil {
		f.during()
	}
	return f.answer, f.fail
}

func moduleScript(name, version, hosts string) string {
	return "# bulwarkcp-module: 1\n# name: " + name + "\n# title: Mods\n# summary: Adds mods\n# version: " + version +
		"\n# author: Somebody\n# recipes: minecraft-java\n# hosts: " + hosts + "\n"
}

func moduleInput(script string) map[string]any {
	return map[string]any{"script": script, "sha256": sha256Hex(script)}
}

func modsChange(mods string) *modules.Change {
	return &modules.Change{
		Title: "Add a mod", Lines: []string{"Fabric API"}, Notes: `["` + mods + `"]`,
		Fields: map[string]string{"version": "1.21.4"}, Env: map[string]string{"MODRINTH_PROJECTS": mods},
	}
}

// newModuleAPI has a running Minecraft server and the module "mods".
func newModuleAPI(t *testing.T) (*testAPI, *dockerAgent, *fakeScripts, *person) {
	t.Helper()
	a, agent := newStackAPI(t)
	scripts := &fakeScripts{}
	a.Scripts = scripts
	owner := a.as(auth.RoleOwner)
	owner.want(202, "", "POST", "/modules", moduleInput(moduleScript("mods", "1.0", "api.example.com")))
	owner.want(202, "", "POST", "/stacks", map[string]any{
		"name": "mc", "recipe": "minecraft-java", "ports": []any{}, "fields": map[string]string{"eula": "true", "motd": "Hello"},
		"limits": map[string]any{"memory_mb": 3072, "cpu_percent": 200, "tasks": 512},
	})
	a.work()
	if row := a.stackRow(1); row.State != jobs.StackActive {
		t.Fatalf("%+v", row)
	}
	return a, agent, scripts, owner
}

func TestModules(t *testing.T) {
	a := newTestAPI(t)
	a.Scripts = &fakeScripts{}
	owner, admin := a.as(auth.RoleOwner), a.as(auth.RoleAdmin)
	one, two := moduleScript("mods", "1.0", "api.example.com"), moduleScript("mods", "2.0", "api.example.com, cdn.example.com")

	owner.want(422, "invalid", "POST", "/modules/check", map[string]any{"script": "print('hi')"})
	if got := owner.do("POST", "/modules/check", map[string]any{"script": one}).Body.String(); !strings.Contains(got, `"new_hosts":["api.example.com"]`) ||
		!strings.Contains(got, sha256Hex(one)) || strings.Contains(got, "installed_version") {
		t.Errorf("check: %s", got)
	}
	admin.want(403, "forbidden", "POST", "/modules/check", map[string]any{"script": one})
	admin.want(403, "forbidden", "POST", "/modules", moduleInput(one))
	owner.want(409, "changed", "POST", "/modules", map[string]any{"script": two, "sha256": sha256Hex(one)})
	owner.want(404, "not_found", "DELETE", "/modules/mods", nil)
	owner.want(404, "not_found", "POST", "/modules/mods/back", nil)

	// The job itself is tested in package jobs.
	a.exec("INSERT INTO modules (name, script, sha256, added_at) VALUES ('mods', ?, ?, 1)", one, sha256Hex(one))
	owner.want(409, "no_previous", "POST", "/modules/mods/back", nil)
	if got := owner.do("POST", "/modules/check", map[string]any{"script": two}).Body.String(); !strings.Contains(got, `"new_hosts":["cdn.example.com"]`) ||
		!strings.Contains(got, `"new_recipes":[]`) || !strings.Contains(got, `"installed_version":"1.0"`) {
		t.Errorf("check of an update: %s", got)
	}
	a.exec("UPDATE modules SET script = ?, sha256 = ?, previous = ?", two, sha256Hex(two), one)
	if got := admin.do("GET", "/modules", nil).Body.String(); !strings.Contains(got, `"previous_version":"1.0"`) || !strings.Contains(got, `"version":"2.0"`) || !strings.Contains(got, `"stacks":0`) {
		t.Errorf("list: %s", got)
	}
	a.unconfirm()
	owner.want(403, "reauth_required", "POST", "/modules", moduleInput(two))
	owner.want(403, "reauth_required", "POST", "/modules/mods/back", nil)
	owner.want(403, "reauth_required", "DELETE", "/modules/mods", nil)
	if a.exists("jobs") {
		t.Error("a refused change left a job")
	}
	a.exec("UPDATE modules SET script = 'unreadable'") // such as by a panel with another version of the contract
	if got := owner.do("GET", "/modules", nil).Body.String(); !strings.Contains(got, `"name":"mods"`) {
		t.Errorf("can't be removed any more: %s", got)
	}
}

func TestModuleSeesNoPasswords(t *testing.T) {
	a, _, scripts, owner := newModuleAPI(t)
	scripts.answer = modules.Answer{Blocks: []modules.Block{{Kind: "table", Caption: "Mods", Columns: []string{"Name"}, Rows: []modules.Row{{Cells: []modules.Cell{{Text: "x"}}}}}}}
	body := owner.do("POST", "/stacks/1/modules/mods", map[string]any{"language": "de"}).Body.String()
	if !strings.Contains(body, `"rows":[{"buttons":[],"cells":[{"text":"x"}]}]`) {
		t.Errorf("answer: %s", body)
	}
	asked := scripts.asked[len(scripts.asked)-1]
	if _, there := asked.Context.Fields["rcon_password"]; there || asked.Context.Fields["motd"] != "Hello" || asked.Context.Fields["version"] != "LATEST" || !asked.Context.Running {
		t.Errorf("context: %+v", asked.Context)
	}
	values := map[string]string{}
	if row := a.stackRow(1); a.Box.OpenJSON(jobs.StackFieldsLabel(row.Name), row.FieldsEnc, &values) != nil || len(values["rcon_password"]) < 8 {
		t.Fatal("the test has no password")
	}
	if raw, _ := json.Marshal(asked); strings.Contains(string(raw), values["rcon_password"]) {
		t.Error("the password is in the request")
	}
	if got := owner.do("GET", "/stacks/1", nil).Body.String(); !strings.Contains(got, `"modules":[{"name":"mods","title":"Mods"}]`) {
		t.Errorf("stack: %s", got)
	}
}

func TestModuleIsRefused(t *testing.T) {
	a, _, scripts, owner := newModuleAPI(t)
	const page = "/stacks/1/modules/mods"
	act := map[string]any{"language": "en", "action": "add", "args": map[string]string{"id": "x"}}
	for _, change := range []modules.Change{
		{Fields: map[string]string{"motd": "x"}},
		{Fields: map[string]string{"rcon_password": "new-password"}},
		{Env: map[string]string{"JVM_OPTS": "-javaagent:/data/x.jar"}},
		{Env: map[string]string{"MODRINTH_PROJECTS": "@/data/list"}},
	} {
		scripts.answer = modules.Answer{Change: &change}
		owner.want(502, "module_script", "POST", page, act)
	}
	for code, status := range map[string]int{"refused": 422, "network": 502, "limit": 502, "script": 502} {
		scripts.fail = &modules.Failure{Code: code, Message: "A sentence."}
		if got := owner.want(status, "module_"+code, "POST", page, act); got["message"] != "A sentence." {
			t.Errorf("%s: %v", code, got)
		}
	}
	scripts.fail = modules.ErrUnavailable
	owner.want(502, "module_unavailable", "POST", page, act)
	scripts.fail = nil
	owner.want(422, "invalid", "POST", page, map[string]any{"language": "en", "action": "add", "args": map[string]string{"id": strings.Repeat("x", 3000)}})
	owner.want(422, "invalid", "POST", page, map[string]any{"language": "en", "action": "rm -rf"})
	owner.want(404, "not_found", "POST", "/stacks/1/modules/other", act)
	owner.want(404, "not_found", "POST", "/stacks/9/modules/mods", act)
	a.as(auth.RoleViewer).want(403, "forbidden", "POST", page, act)
	owner.want(202, "", "POST", "/stacks", customStack("web", testCompose))
	owner.want(409, "module_unfit", "POST", "/stacks/2/modules/mods", act)

	scripts.answer = modules.Answer{Blocks: []modules.Block{{Kind: "text", Text: "x"}}}
	scripts.during = func() {
		scripts.during = nil
		owner.want(429, "too_many", "POST", page, act)
	}
	owner.want(200, "", "POST", page, act)
	owner.want(200, "", "POST", page, act)
}

func TestApplyModule(t *testing.T) {
	a, agent, scripts, owner := newModuleAPI(t)
	const page = "/stacks/1/modules/mods"
	call := map[string]any{"language": "en", "action": "add", "args": map[string]string{}}
	show := func() map[string]any {
		t.Helper()
		change, _ := owner.want(200, "", "POST", page, call)["change"].(map[string]any)
		return change
	}
	apply := func(id any, without bool) map[string]any {
		return map[string]any{"call": call, "change": id, "without_backup": without}
	}

	scripts.answer = modules.Answer{Change: modsChange(fabricMod)}
	shown := show()
	if shown["has_plan"] != false || !reflect.DeepEqual(shown["sets"], []any{
		map[string]any{"name": "Minecraft version", "old": "LATEST", "new": "1.21.4"}, map[string]any{"name": "MODRINTH_PROJECTS", "old": "", "new": fabricMod},
	}) || len(shown["warnings"].([]any)) != 0 {
		t.Errorf("shown: %v", shown)
	}
	owner.want(409, "no_backup_plan", "POST", page+"/apply", apply(shown["id"], false))
	for name, other := range map[string]func(*modules.Change){
		"another mod": func(c *modules.Change) { c.Env["MODRINTH_PROJECTS"] = lithiumMod }, "other notes": func(c *modules.Change) { c.Notes = "[]" },
		"another version": func(c *modules.Change) { c.Fields["version"] = "1.21.5" },
	} {
		change := modsChange(fabricMod)
		other(change)
		scripts.answer.Change = change
		if owner.do("POST", page+"/apply", apply(shown["id"], true)).Code != 409 {
			t.Errorf("%s: accepted", name)
		}
	}
	scripts.answer.Change = modsChange(fabricMod)
	scripts.during = func() { a.exec("UPDATE stacks SET limits = replace(limits, '512', '513')") }
	owner.want(409, "changed", "POST", page+"/apply", apply(shown["id"], true))
	scripts.during = nil

	// Stopped, so that the job doesn't wait for a healthy app.
	owner.want(202, "", "POST", "/stacks/1/action", map[string]any{"action": "stop"})
	a.work()
	owner.want(202, "", "POST", page+"/apply", apply(show()["id"], true))
	owner.want(409, "busy", "POST", page+"/apply", apply(shown["id"], true))
	a.work()
	row := a.stackRow(1)
	if row.State != jobs.StackStopped || !strings.Contains(row.Compose, `MODRINTH_PROJECTS: "`+fabricMod) || !strings.Contains(row.Compose, `VERSION: "1.21.4"`) || !strings.Contains(row.Modules, fabricMod) {
		t.Fatalf("%+v", row)
	}
	if sent := agent.inputs("stack.apply"); len(sent) != 2 || !strings.Contains(sent[1], `"start":false`) {
		t.Errorf("applied %d times", len(sent))
	}
	if !strings.Contains(row.Compose, "Hello") {
		t.Error("the change dropped the other settings")
	}
	show()
	if notes := scripts.asked[len(scripts.asked)-1].Context.Notes; notes != `["`+fabricMod+`"]` {
		t.Errorf("notes: %s", notes)
	}

	// An ordinary change of the settings keeps what the module has set.
	owner.want(202, "", "PUT", "/stacks/1", map[string]any{
		"name": "mc", "ports": []any{}, "fields": map[string]string{"motd": "Changed"}, "limits": map[string]any{"memory_mb": 4096, "cpu_percent": 200, "tasks": 512},
	})
	a.work()
	if next := a.stackRow(1); !strings.Contains(next.Compose, "Changed") || !strings.Contains(next.Compose, fabricMod) || next.Modules != row.Modules {
		t.Errorf("after an edit: %+v", next)
	}
	if got := owner.do("GET", "/modules", nil).Body.String(); !strings.Contains(got, `"stacks":1`) {
		t.Errorf("modules: %s", got)
	}

	// Another module can't take the variable away while this one is installed.
	owner.want(202, "", "POST", "/modules", moduleInput(moduleScript("packs", "1.0", "")))
	a.work()
	scripts.answer.Change = modsChange(lithiumMod)
	owner.want(409, "module_conflict", "POST", "/stacks/1/modules/packs", call)
	owner.want(202, "", "DELETE", "/modules/mods", nil)
	a.work()
	id := owner.want(200, "", "POST", "/stacks/1/modules/packs", call)["change"].(map[string]any)["id"]
	owner.want(202, "", "POST", "/stacks/1/modules/packs/apply", apply(id, true))
	a.work()
	if next := a.stackRow(1); !strings.Contains(next.Compose, lithiumMod) || strings.Contains(next.Compose, fabricMod) {
		t.Errorf("after taking over: %s, %s", next.Compose, next.Modules)
	}
	if a.exists("audit WHERE action = 'ShowStackModule'") || !a.exists("audit WHERE action = 'ApplyStackModule' AND ok = 1") ||
		!a.exists("audit WHERE action = 'AddModule' AND detail LIKE '%api.example.com%' AND detail LIKE '%"+sha256Hex(moduleScript("mods", "1.0", "api.example.com"))+"%'") {
		t.Error("audit")
	}
}

func TestModuleCommands(t *testing.T) {
	a, agent, scripts, owner := newModuleAPI(t)
	const page = "/stacks/1/modules/mods"
	call := map[string]any{"language": "en", "action": "kick", "args": map[string]string{}}
	apply := func(id any) map[string]any {
		return map[string]any{"call": call, "change": id, "without_backup": false}
	}
	propose := func(c modules.Change) { scripts.answer = modules.Answer{Change: &c} }

	for _, bad := range []string{"stop", "kick @a", "op Steve; stop", "minecraft:minecraft:op Steve", "tell Steve hi"} {
		propose(modules.Change{Title: "T", Commands: []string{"kick Steve", bad}})
		owner.want(502, "module_script", "POST", page, call)
	}
	propose(modules.Change{Title: "T", Background: new(true)}) // the header doesn't say so
	owner.want(502, "module_script", "POST", page, call)
	scripts.answer = modules.Answer{Ask: &modules.Ask{Commands: []string{"op Steve"}}}
	owner.want(502, "module_script", "POST", page, call)
	scripts.answer = modules.Answer{Ask: &modules.Ask{Commands: []string{"list"}}}
	owner.want(502, "module_limit", "POST", page, call)
	if sent := agent.inputs("stack.exec"); len(sent) != 2 || !strings.Contains(sent[0], `"input":"list"`) {
		t.Errorf("the console got %q", sent)
	}

	script := moduleScript("mods", "2.0", "") + "# background: yes\n"
	if got := owner.want(200, "", "POST", "/modules/check", map[string]any{"script": script}); got["new_background"] != true {
		t.Errorf("check: %v", got)
	}
	owner.want(202, "", "POST", "/modules", moduleInput(script))
	a.work()
	if got := owner.want(200, "", "POST", "/modules/check", map[string]any{"script": script}); got["new_background"] != false {
		t.Errorf("check of what is installed: %v", got)
	}

	propose(modules.Change{Title: "T", Commands: []string{"kick Steve Bye."}, Notes: "[1]", Background: new(true)})
	shown := owner.want(200, "", "POST", page, call)["change"].(map[string]any)
	if shown["restarts"] != false || shown["background"] != true || !reflect.DeepEqual(shown["commands"], []any{"kick Steve Bye."}) {
		t.Errorf("shown: %v", shown)
	}
	propose(modules.Change{Title: "T", Commands: []string{"kick Steve Other."}, Notes: "[1]", Background: new(true)})
	owner.want(409, "changed", "POST", page+"/apply", apply(shown["id"]))
	propose(modules.Change{Title: "T", Commands: []string{"kick Steve Bye."}, Notes: "[1]"})
	owner.want(409, "changed", "POST", page+"/apply", apply(shown["id"]))
	propose(modules.Change{Title: "T", Commands: []string{"kick Steve Bye."}, Notes: "[1]", Background: new(true)})
	before := a.stackRow(1)
	owner.want(202, "", "POST", page+"/apply", apply(shown["id"])) // without a plan for backups
	a.work()
	row := a.stackRow(1)
	if row.Background != 1 || row.Compose != before.Compose || row.State != jobs.StackActive || len(agent.inputs("stack.apply")) != 1 {
		t.Errorf("%+v", row)
	}
	if sent := agent.inputs("stack.exec"); !strings.Contains(sent[len(sent)-1], "kick Steve Bye.") {
		t.Errorf("the console got %q", sent)
	}
	if got := owner.want(200, "", "POST", page, call)["change"].(map[string]any); got["background"] != nil {
		t.Errorf("on already: %v", got)
	}
	if !a.exists("audit WHERE action = 'ApplyStackModule' AND ok = 1 AND detail LIKE '%kick Steve Bye.%' AND detail LIKE '%background%'") {
		t.Error("audit")
	}

	owner.want(202, "", "POST", "/stacks/1/action", map[string]any{"action": "stop"})
	a.work()
	owner.want(409, "not_running", "POST", page, call)
	propose(modules.Change{Title: "T", Background: new(false)})
	shown = owner.want(200, "", "POST", page, call)["change"].(map[string]any)
	owner.want(202, "", "POST", page+"/apply", apply(shown["id"]))
	a.work()
	if row := a.stackRow(1); row.Background != 0 || row.State != jobs.StackStopped {
		t.Errorf("%+v", row)
	}
}

func TestSearchStackLogs(t *testing.T) {
	a, agent, _, owner := newModuleAPI(t)
	row, values := a.stackRow(1), map[string]string{}
	if err := a.Box.OpenJSON(jobs.StackFieldsLabel(row.Name), row.FieldsEnc, &values); err != nil {
		t.Fatal(err)
	}
	password := values["rcon_password"]
	agent.mu.Lock()
	agent.out = []string{"mc-1  | t Password " + password, "mc-1  | t Steve joined"}
	agent.mu.Unlock()
	if got := owner.do("GET", "/stacks/1/logs?q=password", nil).Body.String(); !strings.Contains(got, "Password") || strings.Contains(got, password) || strings.Contains(got, "Steve") {
		t.Errorf("%s", got)
	}
	if got := owner.do("GET", "/stacks/1/logs?q="+password[:4], nil).Body.String(); strings.Contains(got, "Password") {
		t.Errorf("the search finds a part of the password: %s", got)
	}
	if got := owner.do("GET", "/stacks/1/logs?lines=1&q=t", nil).Body.String(); !strings.Contains(got, "Steve") || strings.Contains(got, "Password") {
		t.Errorf("one line: %s", got)
	}
	// One line of the agent could be the hidden one, and its absence would tell that the guess is right.
	if sent := agent.inputs("stack.logs"); !strings.Contains(sent[0], `"search":"password"`) || !strings.Contains(sent[2], `"lines":2000`) {
		t.Errorf("sent %q", sent)
	}
	for _, bad := range []string{strings.Repeat("x", 201), "a%0Ab"} {
		owner.want(422, "invalid", "GET", "/stacks/1/logs?q="+bad, nil)
	}
}
