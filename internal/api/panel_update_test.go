package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/panelupdate"
)

func TestPanelUpdate(t *testing.T) {
	old := panelupdate.Dir
	panelupdate.Dir = t.TempDir()
	t.Cleanup(func() { panelupdate.Dir = old })
	a, agent := newSystemAPI(t)
	owner, admin, developer := a.as(auth.RoleOwner), a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	const path = "/system/panel-update"
	look := func() {
		if _, err := jobs.CheckPanelRelease(t.Context(), a.deps(), false); err != nil {
			t.Fatal(err)
		}
	}
	state := func() (out map[string]any) {
		if w := admin.do("GET", path, nil); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return out
	}
	update := map[string]any{"version": "0.2.0"}

	if s := state(); s["repository"] != false || s["plan"].(map[string]any)["automatic"] != false || s["installed"] != "test" {
		t.Errorf("without a repository: %v", s)
	}
	owner.want(409, "no_repository", "PUT", path, map[string]any{"automatic": true, "hour": 3})
	admin.want(409, "not_offered", "POST", path, update)

	agent.set("panel.release", map[string]any{"installed": "test", "repository": true, "offered": "0.2.0", "rollout": 10, "security": true})
	look()
	if s := state(); s["offered"] != "0.2.0" || s["security"] != true || s["plan"].(map[string]any)["automatic"] != true || s["last"] != nil {
		t.Errorf("with an update: %v", s)
	}
	developer.want(403, "forbidden", "GET", path, nil)
	developer.want(403, "forbidden", "POST", path, update)
	admin.want(403, "forbidden", "PUT", path, map[string]any{"automatic": false, "hour": 3})
	owner.want(422, "invalid", "PUT", path, map[string]any{"automatic": false, "hour": 24})
	owner.want(422, "invalid", "PUT", path, map[string]any{"automatic": false, "hour": -1})
	owner.want(204, "", "PUT", path, map[string]any{"automatic": false, "hour": 23})
	if p := state()["plan"].(map[string]any); p["automatic"] != false || p["hour"] != 23.0 {
		t.Errorf("plan: %v", p)
	}
	admin.want(422, "invalid", "POST", path, map[string]any{"version": "0.2.0;reboot"})
	admin.want(409, "not_offered", "POST", path, map[string]any{"version": "0.3.0"})
	job, err := jobs.Enqueue(t.Context(), a.Store.Queries, a.Box, jobs.Spec{Kind: "site.deploy", Title: "Deploy shop", Args: struct{}{}})
	if err != nil {
		t.Fatal(err)
	}
	a.exec("UPDATE jobs SET state = 'running' WHERE id = ?", job)
	if w := admin.do("POST", path, update); w.Code != 409 || !strings.Contains(w.Body.String(), "Deploy shop") {
		t.Errorf("a deploy would be cut off without a word: %d %s", w.Code, w.Body)
	}
	admin.want(202, "", "POST", path, map[string]any{"version": "0.2.0", "force": true})
	a.exec("DELETE FROM jobs WHERE id = ?", job)
	agent.set("panel.release", map[string]any{"installed": "test", "repository": true, "problem": "expired"})
	look()
	if s := state(); s["problem"] == "" {
		t.Error("an unusable list of versions looks like the newest version")
	}
	agent.set("panel.release", map[string]any{"installed": "test", "repository": true, "offered": "0.2.0", "rollout": 10, "security": true})
	look()

	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(panelupdate.Dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(panelupdate.PlanFile, `{"from":"test","to":"0.2.0","step":"install"}`)
	write(panelupdate.ResultFile, `{"from":"test","to":"0.1.9","outcome":"rolled_back","reason":"no answer","finished_at":5}`)
	if s := state(); s["running"] != true || s["step"] != "install" || s["last"].(map[string]any)["outcome"] != "rolled_back" {
		t.Errorf("while running: %v", s)
	}
	admin.want(409, "running", "POST", path, update)

	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sessions SET reauth_at = 1"); err != nil {
		t.Fatal(err)
	}
	admin.want(403, "reauth_required", "POST", path, update)
	owner.want(403, "reauth_required", "PUT", path, map[string]any{"automatic": true, "hour": 3})
}
