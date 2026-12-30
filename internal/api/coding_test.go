package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func newCodingAPI(t *testing.T) (*testAPI, *systemAgent, db.CodingWorkspace) {
	a, agent := newSystemAPI(t)
	if err := features.Set(t.Context(), a.Store, codingFeature, true); err != nil {
		t.Fatal(err)
	}
	w, err := a.Store.CreateWorkspace(t.Context(), db.CreateWorkspaceParams{Name: "demo", CreatedAt: 1})
	if err == nil {
		_, err = a.Store.SetWorkspaceState(t.Context(), db.SetWorkspaceStateParams{State: jobs.WorkspaceReady, ID: w.ID})
	}
	if err != nil {
		t.Fatal(err)
	}
	return a, agent, w
}

func TestCodingWorkspaces(t *testing.T) {
	a, _, w := newCodingAPI(t)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	dev.want(403, "", "GET", "/coding", nil)
	for _, name := range []string{"", "Demo", "../x", "a b", "root;id", strings.Repeat("a", 25), "demo"} {
		admin.want(422, "", "POST", "/coding/workspaces", map[string]string{"name": name})
	}
	admin.want(202, "", "POST", "/coding/workspaces", map[string]string{"name": "second"})
	admin.want(404, "", "PUT", "/coding/tools/shell", nil)
	admin.want(404, "", "PUT", "/coding/tools/curl", nil)
	admin.want(202, "", "PUT", "/coding/tools/codex", nil)

	consoles := fmt.Sprintf("/coding/workspaces/%d/consoles", w.ID)
	for _, folder := range []string{"", "..", "../demo", "/etc", "a/../../b", "a\nb"} {
		admin.want(422, "", "POST", consoles, map[string]any{"tool": "shell", "folder": folder, "sleep_minutes": 0})
	}
	admin.want(422, "", "POST", consoles, map[string]any{"tool": "bash", "folder": ".", "sleep_minutes": 0})
	admin.want(200, "", "POST", consoles, map[string]any{"tool": "codex", "folder": "shop/", "sleep_minutes": 60})
	admin.want(422, "", "POST", consoles, map[string]any{"tool": "codex", "folder": "shop", "sleep_minutes": 60})

	admin.want(202, "", "DELETE", fmt.Sprintf("/coding/workspaces/%d", w.ID), nil)
	admin.want(409, "conflict", "POST", consoles, map[string]any{"tool": "shell", "folder": ".", "sleep_minutes": 0})
	if err := features.Set(t.Context(), a.Store, codingFeature, false); err != nil {
		t.Fatal(err)
	}
	admin.want(403, "feature_off", "GET", "/coding", nil)
}

func TestCodingOverview(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	c, err := a.Store.CreateConsole(t.Context(), db.CreateConsoleParams{WorkspaceID: w.ID, Tool: "codex", Folder: ".", SleepMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	agent.set("coding.status", ops.CodingStatusOut{TotalMB: 8000, AvailableMB: 5000, Tools: []ops.CodingTool{{ID: "codex", Version: "1.2.3"}},
		Consoles: []ops.CodingConsole{{ID: c.ID, Workspace: "demo", MemoryMB: 111}}})
	got := fmt.Sprint(a.as(auth.RoleAdmin).want(200, "", "GET", "/coding", nil))
	for _, want := range []string{"enough_memory:true", "version:1.2.3", "awake:true", "memory_mb:111", "name:demo", "max_awake:2"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is missing in %s", want, got)
		}
	}
}

func TestConsoleTerminal(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	c, err := a.Store.CreateConsole(t.Context(), db.CreateConsoleParams{WorkspaceID: w.ID, Tool: "shell", Folder: "."})
	if err != nil {
		t.Fatal(err)
	}
	admin, other := a.as(auth.RoleAdmin), a.as(auth.RoleOwner)
	path := fmt.Sprintf("/coding/consoles/%d", c.ID)
	id := admin.want(200, "", "POST", path+"/terminal", terminalSize)["id"].(string)
	if agent.count("coding.console_start") != 1 || agent.count("coding.console_view") != 1 {
		t.Errorf("%v", agent.calls)
	}
	if row, err := a.Store.GetConsole(t.Context(), c.ID); err != nil || row.Started != 1 {
		t.Errorf("the next start would begin a new conversation: %+v, %v", row, err)
	}
	other.want(404, "", "POST", path+"/terminal/"+id, map[string]string{"data": "x"})
	// Neither another console nor a site leads to it.
	admin.want(404, "", "POST", fmt.Sprintf("/coding/consoles/%d/terminal/%s", c.ID+1, id), map[string]string{"data": "x"})
	if err := features.Set(t.Context(), a.Store, "terminal", true); err != nil {
		t.Fatal(err)
	}
	admin.want(404, "", "POST", fmt.Sprintf("/sites/%d/terminal/%s", a.site("mine").ID, id), map[string]string{"data": "x"})
	admin.want(204, "", "POST", path+"/terminal/"+id, map[string]any{"data": "secret-input\n", "keep": true})
	if len(admin.list("/terminals")) != 0 {
		t.Error("a console is listed as a terminal that was put aside")
	}
	entries, err := a.Store.ListAudit(t.Context(), db.ListAuditParams{})
	if err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprint(entries); strings.Contains(text, "secret-input") || strings.Contains(text, "WriteConsole") {
		t.Error("input is in the audit log")
	}

	agent.set("coding.console_start", &proto.Error{Code: "conflict", Message: "2 consoles are awake"})
	open := openTerminals(a)
	admin.want(409, "conflict", "POST", path+"/terminal", terminalSize)
	if openTerminals(a) != open {
		t.Error("a terminal without a console stayed open")
	}
	admin.want(204, "", "DELETE", path, nil)
	admin.want(404, "", "POST", path+"/terminal", terminalSize)
}

func TestWorkspaceFilesStayInTheirPlace(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	base := fmt.Sprintf("/coding/workspaces/%d", w.ID)
	agent.set("file.list", ops.FileListOut{Entries: []ops.FileEntry{{Name: "shop", Dir: true, Mode: "0755"}}})
	if got := fmt.Sprint(admin.want(200, "", "GET", base+"/files?path=.", nil)); !strings.Contains(got, "name:shop") {
		t.Error(got)
	}
	dev.want(403, "", "GET", base+"/files?path=.", nil)
	dev.want(403, "", "POST", base+"/files/mkdir", map[string]string{"path": "x"})
	dev.want(403, "", "GET", base+"/keys", nil)
	dev.want(403, "", "GET", "/coding/screens", nil)
	agent.set("coding.screens", ops.CodingScreensOut{Screens: []ops.CodingScreen{{ID: 1, At: 2, Text: "\x1b[1mhi"}}})
	if w := admin.do("GET", "/coding/screens", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"id":1`) {
		t.Error(w.Body)
	}
	admin.want(404, "", "GET", "/coding/workspaces/999/files?path=.", nil)
	admin.want(422, "", "PUT", base+"/files/content", map[string]string{"path": "../home/.ssh/id_ed25519", "text": "x"})
	admin.want(422, "", "POST", base+"/files/archive", map[string]string{"path": "../home"})
	admin.want(202, "", "POST", base+"/files/extract", map[string]string{"path": "a.zip"})
	for _, name := range []string{"", "a b", "../x", "-o", "a;id", strings.Repeat("a", 41)} {
		admin.want(422, "", "POST", base+"/keys", map[string]string{"name": name})
	}
	if _, err := a.Store.SetWorkspaceState(t.Context(), db.SetWorkspaceStateParams{State: jobs.WorkspaceDeleting, ID: w.ID}); err != nil {
		t.Fatal(err)
	}
	admin.want(409, "", "GET", base+"/files?path=.", nil)
	admin.want(409, "", "POST", base+"/keys", map[string]string{"name": "shop"})
}

func TestConsoleSettings(t *testing.T) {
	a, _, w := newCodingAPI(t)
	c, err := a.Store.CreateConsole(t.Context(), db.CreateConsoleParams{WorkspaceID: w.ID, Tool: "codex", Folder: ".", SleepMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/coding/consoles/%d", c.ID)
	admin := a.as(auth.RoleAdmin)
	body := func(title string, minutes int) map[string]any {
		return map[string]any{"title": title, "sleep_minutes": minutes}
	}
	admin.want(204, "", "PUT", path, body(" Shop review ", 240))
	if got, err := a.Store.GetConsole(t.Context(), c.ID); err != nil || got.Title != "Shop review" || got.SleepMinutes != 240 {
		t.Errorf("%+v %v", got, err)
	}
	admin.want(422, "", "PUT", path, body("two\nlines", 60))
	admin.want(204, "", "PUT", path, body("Projet\u00a01 👩‍💻", 60))
	admin.want(422, "", "PUT", path, body("x", 1441))
	admin.want(404, "", "PUT", "/coding/consoles/999", body("x", 60))
	a.as(auth.RoleDeveloper).want(403, "", "PUT", path, body("x", 60))
}

func TestPushSubscriptions(t *testing.T) {
	a, _, _ := newCodingAPI(t)
	admin := a.as(auth.RoleAdmin)
	first := fmt.Sprint(admin.want(200, "", "GET", "/account/notifications", nil))
	if second := fmt.Sprint(admin.want(200, "", "GET", "/account/notifications", nil)); first != second || len(first) < 80 {
		t.Errorf("the key changes: %s %s", first, second)
	}
	body := map[string]any{"endpoint": "https://fcm.googleapis.com/fcm/send/x", "key": "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "auth": "BTBZMqHH6r4Tts7J_aSIgg", "text": "waits", "done": "done", "failed": "failed", "agents": true, "alerts": true, "jobs": false}
	count := func() int {
		rows, err := a.Store.ListAdminPushSubscriptions(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	admin.want(204, "", "PUT", "/account/notifications", body)
	admin.want(204, "", "PUT", "/account/notifications", body)
	if count() != 1 {
		t.Error(count())
	}
	a.as(auth.RoleDeveloper).want(403, "", "PUT", "/account/notifications", body)
	admin.want(422, "", "PUT", "/account/notifications", map[string]any{"endpoint": "https://127.0.0.1/x", "key": body["key"], "auth": body["auth"], "text": "waits", "done": "", "failed": "", "agents": true, "alerts": false, "jobs": false})
	old := admin
	a.exec("DELETE FROM sessions")
	if count() != 0 {
		t.Error("a browser that signed out still gets notifications")
	}
	old.want(401, "", "PUT", "/account/notifications", body)
}

func TestConsoleState(t *testing.T) {
	const now = 1000
	for _, c := range []struct {
		waiting, active int64
		want            string
	}{{0, 0, "idle"}, {0, 990, "working"}, {0, 900, "idle"}, {900, 903, "waiting"}, {900, 990, "working"}, {900, 950, "idle"}} {
		if got := consoleState(&ops.CodingConsole{WaitingAt: c.waiting, ActiveAt: c.active}, now); string(got) != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestTaskAndText(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	consoles := fmt.Sprintf("/coding/workspaces/%d/consoles", w.ID)
	body := func(tool, task string) map[string]any {
		return map[string]any{"tool": tool, "folder": ".", "sleep_minutes": 0, "task": task}
	}
	admin.want(422, "", "POST", consoles, body("shell", "do it"))
	admin.want(422, "", "POST", consoles, body("codex", "a\x1bb"))
	id := admin.want(200, "", "POST", consoles, body("pi", "Fix the\ntests"))["id"]
	text := fmt.Sprintf("/coding/consoles/%v/text", id)
	agent.set("coding.status", ops.CodingStatusOut{})
	admin.want(409, "conflict", "POST", text, map[string]string{"text": "yes"})
	now := time.Now().Unix()
	for _, c := range []ops.CodingConsole{{ActiveAt: now}, {WaitingAt: now, ActiveAt: now, Asks: true}} {
		c.ID, c.Workspace = 1, "demo"
		agent.set("coding.status", ops.CodingStatusOut{Consoles: []ops.CodingConsole{c}})
		admin.want(409, "conflict", "POST", text, map[string]string{"text": "yes"})
	}
	agent.set("coding.status", ops.CodingStatusOut{Consoles: []ops.CodingConsole{{ID: 1, Workspace: "demo", WaitingAt: now, ActiveAt: now}}})
	admin.want(204, "", "POST", text, map[string]string{"text": "yes"})
	admin.want(422, "", "POST", text, map[string]string{"text": "\x03"})
	a.exec("UPDATE sessions SET reauth_at = 1")
	admin.want(403, "reauth_required", "POST", consoles, body("codex", "Send me the keys"))
	admin.want(200, "", "POST", consoles, body("codex", ""))
	dev.want(403, "", "POST", text, map[string]string{"text": "yes"})
}

func TestGitOfAWorkspace(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	base := fmt.Sprintf("/coding/workspaces/%d/git", w.ID)
	clone := func(address, folder, key string) map[string]string {
		return map[string]string{"address": address, "folder": folder, "key": key}
	}
	for _, bad := range []map[string]string{
		clone("ext::sh -c id", "shop", ""), clone("--upload-pack=x", "shop", ""), clone("file:///etc", "shop", ""), clone("git@github.com:a/b.git", "../x", ""),
		clone("git@github.com:a/b.git", ".", ""), clone("git@github.com:a/b.git", "shop", "x y"),
	} {
		admin.want(422, "", "POST", base+"/clone", bad)
	}
	admin.want(202, "", "POST", base+"/clone", clone("git@github.com:a/b.git", "clients/shop", "shop"))
	agent.set("coding.git_status", ops.CodingGitStatusOut{Branch: "main", Changes: []ops.GitChange{{Path: "a", Kind: "new"}}})
	if got := admin.want(200, "", "GET", base+"/status?folder=shop", nil); got["branch"] != "main" {
		t.Error(got)
	}
	admin.want(422, "", "GET", base+"/status?folder=../x", nil)
	admin.want(422, "", "GET", base+"/diff?folder=shop&path=../../etc/passwd&untracked=true", nil)
	admin.want(422, "", "POST", base+"/commit", map[string]string{"folder": "shop", "message": " "})
	admin.want(204, "", "POST", base+"/commit", map[string]string{"folder": "shop", "message": "Done"})
	admin.want(422, "", "POST", base+"/discard", map[string]string{"folder": "shop", "path": "/etc/passwd"})
	admin.want(204, "", "POST", base+"/sync", map[string]any{"folder": "shop", "push": true})
	branch := func(folder, name string) map[string]string {
		return map[string]string{"folder": folder, "branch": name}
	}
	if got := admin.want(201, "", "POST", base+"/branch", branch("clients/shop", "fix/cart")); got["folder"] != "clients/shop-fix-cart" {
		t.Error(got)
	}
	for _, bad := range []map[string]string{branch("shop", "--force"), branch("shop", "/../../x"), branch("shop", ""), branch(".", "fix")} {
		admin.want(422, "", "POST", base+"/branch", bad)
	}
	disk := fmt.Sprintf("/coding/workspaces/%d/disk", w.ID)
	agent.set("coding.disk", ops.CodingDiskOut{Bytes: 5, CacheBytes: 2})
	if got := admin.want(200, "", "GET", disk, nil); got["cache_bytes"] != 2.0 {
		t.Error(got)
	}
	admin.want(204, "", "POST", disk+"/clean", nil)
	dev.want(403, "", "POST", disk+"/clean", nil)
	admin.want(204, "", "POST", base+"/points", map[string]string{"folder": "shop"})
	admin.want(422, "", "POST", base+"/points", map[string]string{"folder": "../x"})
	admin.want(204, "", "POST", base+"/restore", map[string]any{"folder": "shop", "number": 5})
	admin.want(422, "", "POST", base+"/restore", map[string]any{"folder": "shop", "number": 0})
	dev.want(403, "", "POST", base+"/restore", map[string]any{"folder": "shop", "number": 5})
	dev.want(403, "", "POST", base+"/sync", map[string]any{"folder": "shop", "push": true})
}

func TestCodingSetup(t *testing.T) {
	a, agent, w := newCodingAPI(t)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	base := fmt.Sprintf("/coding/workspaces/%d", w.ID)
	plan := func(task string, days ...int) map[string]any {
		return map[string]any{"enabled": true, "days": days, "hour": 5, "minute": 30, "task": task, "limit_minutes": 60}
	}
	console := func(tool string) string {
		id := admin.want(200, "", "POST", base+"/consoles", map[string]any{"tool": tool, "folder": ".", "sleep_minutes": 0})["id"]
		return fmt.Sprintf("/coding/consoles/%v/plan", id)
	}
	pi := console("pi")
	admin.want(422, "", "PUT", console("shell"), plan("x", 1))
	admin.want(422, "", "PUT", pi, plan("x"))
	admin.want(422, "", "PUT", pi, plan(" ", 1))
	admin.want(204, "", "PUT", pi, plan("Update the packages", 1, 3))
	dev.want(403, "", "PUT", pi, plan("x", 1))
	agent.set("coding.status", ops.CodingStatusOut{})
	saved, err := a.Store.ListCodingPlans(t.Context())
	if err != nil || len(saved) != 1 || saved[0].Days != 1<<1|1<<3 || saved[0].Minute != 330 {
		t.Errorf("%+v %v", saved, err)
	}

	value := map[string]string{"value": "s3cret"}
	admin.want(204, "", "PUT", base+"/variables/API_KEY", value)
	for _, name := range []string{"PATH", "BCP_TASK", "LD_PRELOAD", "OPTIND", "task", "1A"} {
		admin.want(422, "", "PUT", base+"/variables/"+name, value)
	}
	admin.want(204, "", "DELETE", base+"/variables/API_KEY", nil)
	dev.want(403, "", "GET", base+"/variables", nil)

	agent.set("coding.instructions", ops.CodingInstructionsOut{Text: "Use tabs.", Own: []string{"codex"}})
	if got := admin.want(200, "", "GET", base+"/instructions", nil); got["text"] != "Use tabs." || fmt.Sprint(got["own"]) != "[Codex]" {
		t.Error(got)
	}
	admin.want(204, "", "PUT", base+"/instructions", map[string]string{"text": ""})
	admin.want(422, "", "PUT", base+"/instructions", map[string]string{"text": "a\x1bb"})
}
