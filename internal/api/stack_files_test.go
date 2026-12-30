package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
)

// factoryStack is a stack of the catalog as number 1, with an old version of its app, and one of its own as number 2.
func factoryStack(t *testing.T) (*testAPI, *dockerAgent, *person) {
	t.Helper()
	a, agent := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	p.want(202, "", "POST", "/stacks", map[string]any{"name": "factory", "recipe": "factorio", "ports": []any{}, "limits": map[string]any{"memory_mb": 2048, "cpu_percent": 200, "tasks": 256}})
	p.want(202, "", "POST", "/stacks", customStack("web", testCompose))
	a.work()
	return a, agent, p
}

func TestAppUpdateOfAStack(t *testing.T) {
	a, _, p := factoryStack(t)
	viewer := a.as(auth.RoleViewer)
	on := map[string]any{"enabled": true, "hour": 4}
	viewer.want(403, "forbidden", "POST", "/stacks/1/app/update", nil)
	viewer.want(403, "forbidden", "PUT", "/stacks/1/app/auto-update", on)
	p.want(409, "up_to_date", "POST", "/stacks/1/app/update", nil)
	p.want(409, "up_to_date", "POST", "/stacks/2/app/update", nil)
	p.want(409, "no_backup_plan", "PUT", "/stacks/1/app/auto-update", on)
	p.want(422, "invalid", "PUT", "/stacks/2/app/auto-update", on)
	p.want(422, "invalid", "PUT", "/stacks/1/app/auto-update", map[string]any{"enabled": false, "hour": 24})
	p.want(204, "", "PUT", "/stacks/1/app/auto-update", map[string]any{"enabled": false, "hour": 7})

	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE stacks SET compose = replace(compose, 'factorio:stable-', 'factorio:stable-0.') WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	var one struct{ apigen.Stack }
	if err := json.Unmarshal(p.do("GET", "/stacks/1", nil).Body.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if u := deref(one.AppUpdate); u.Image != "factorio" || u.Small || u.Failed || deref(one.AutoUpdate).Hour != 7 || deref(one.AutoUpdate).Enabled {
		t.Errorf("%+v, %+v", u, one.AutoUpdate)
	}
	p.want(202, "", "POST", "/stacks/1/app/update", nil)
	p.want(409, "busy", "POST", "/stacks/1/app/update", nil)
}

func TestSavegameUpload(t *testing.T) {
	a, agent, p := factoryStack(t)
	send := func(p *person, path string) int {
		p.header = map[string][]string{"Content-Type": {"application/octet-stream"}}
		defer func() { p.header = nil }()
		return p.send("PUT", path, strings.NewReader(strings.Repeat("x", chunkSize+5))).Code
	}
	if code := send(p, "/stacks/1/savegame?offset=100"); code != http.StatusNoContent {
		t.Error(code)
	}
	var pieces []int64
	for _, input := range agent.inputs("stack.save_write") {
		var in ops.StackSaveWriteIn
		if err := json.Unmarshal([]byte(input), &in); err != nil || in.Name != "factory" {
			t.Errorf("%s, %v", in.Name, err)
		}
		pieces = append(pieces, in.Offset, int64(len(in.Data)))
	}
	if !slices.Equal(pieces, []int64{100, chunkSize, 100 + chunkSize, 5}) {
		t.Errorf("%v", pieces)
	}
	for path, code := range map[string]int{"/stacks/2/savegame?offset=0": 422, "/stacks/1/savegame?offset=-1": 422, "/stacks/9/savegame?offset=0": 404} {
		if got := send(p, path); got != code {
			t.Errorf("%s: %d", path, got)
		}
	}
	if got := send(a.as(auth.RoleViewer), "/stacks/1/savegame?offset=0"); got != http.StatusForbidden {
		t.Errorf("a viewer: %d", got)
	}
	p.want(422, "invalid", "POST", "/stacks/2/savegame", nil)
	p.want(202, "", "POST", "/stacks/1/savegame", nil)
}

func TestSavegameDownload(t *testing.T) {
	a, agent, p := factoryStack(t)
	agent.answer("stack.save_read", ops.StackSaveReadOut{Data: []byte("world"), Size: 5, ETag: "1"})
	p.want(422, "invalid", "GET", "/stacks/2/savegame", nil)
	p.want(422, "invalid", "POST", "/stacks/2/savegame/copy", nil)
	viewer := a.as(auth.RoleViewer)
	viewer.want(403, "", "GET", "/stacks/1/savegame", nil)
	viewer.want(403, "", "POST", "/stacks/1/savegame/copy", nil)
	res := p.do("GET", "/stacks/1/savegame", nil)
	if got := res.Header().Get("Content-Disposition"); res.Code != 200 || res.Body.String() != "world" || got != "attachment; filename=world.zip" {
		t.Errorf("%d, %s, %s", res.Code, got, res.Body)
	}
	p.want(202, "", "POST", "/stacks/1/savegame/copy", nil)
}

func TestStackConfigFiles(t *testing.T) {
	a, agent, p := factoryStack(t)
	const path = "config/server-settings.json"
	agent.answer("stack.config_read", ops.StackConfigReadOut{Text: []byte("{}"), ETag: strings.Repeat("a", 32)})
	agent.answer("stack.config_write", ops.StackConfigWriteOut{ETag: strings.Repeat("b", 32)})
	read := map[string]any{"path": path}
	write := map[string]any{"path": path, "text": "{ }", "etag": strings.Repeat("a", 32)}
	if got := p.want(200, "", "POST", "/stacks/1/config-file", read); got["text"] != "{}" || got["etag"] != strings.Repeat("a", 32) {
		t.Errorf("%v", got)
	}
	if got := p.want(200, "", "PUT", "/stacks/1/config-file", write); got["etag"] != strings.Repeat("b", 32) {
		t.Errorf("%v", got)
	}
	for _, other := range []string{"config/rconpw", "../compose.yaml", "/etc/passwd", ""} { // only what the recipe names
		p.want(422, "invalid", "POST", "/stacks/1/config-file", map[string]any{"path": other})
	}
	p.want(422, "invalid", "POST", "/stacks/2/config-file", read)
	a.as(auth.RoleViewer).want(403, "forbidden", "POST", "/stacks/1/config-file", read)
	a.unconfirm() // the files hold passwords
	p.want(403, "reauth_required", "POST", "/stacks/1/config-file", read)
	p.want(403, "reauth_required", "PUT", "/stacks/1/config-file", write)
}
