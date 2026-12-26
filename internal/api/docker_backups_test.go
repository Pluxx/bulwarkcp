package api

import (
	"encoding/json"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const daySnapshot = "aaaaaaaabbbbbbbb"

func (a *testAPI) target(name, repository string) int64 {
	a.t.Helper()
	id, err := a.Store.CreateBackupTarget(a.t.Context(), db.CreateBackupTargetParams{
		Name: name, Repository: repository, PasswordEnc: a.Box.Seal(jobs.TargetLabel(name, "password"), []byte("repository-password")),
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return id
}

func (a *testAPI) exists(query string) bool { return a.countRows("SELECT count(*) FROM "+query) > 0 }

func stackPlan(target int64, change ...any) map[string]any {
	plan := map[string]any{"target_id": target, "hour": 4, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "stop": true, "enabled": true}
	for i := 0; i < len(change); i += 2 {
		plan[change[i].(string)] = change[i+1]
	}
	return plan
}

// unconfirm makes the last confirmation of everybody too old.
func (a *testAPI) unconfirm() { a.exec("UPDATE sessions SET reauth_at = 0") }

func TestStackBackupPlan(t *testing.T) {
	a, _ := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	p.want(202, "", "POST", "/stacks", customStack("web", testCompose))
	a.work()
	disk, drive := a.target("disk", "local:main"), a.target("drive", "gdrive:x")

	p.want(404, "not_found", "GET", "/stacks/1/backup-plan", nil)
	p.want(404, "not_found", "DELETE", "/stacks/1/backup-plan", nil)
	p.want(404, "not_found", "PUT", "/stacks/9/backup-plan", stackPlan(disk))
	p.want(409, "no_backup_plan", "POST", "/stacks/1/backups", nil)
	p.want(422, "invalid", "PUT", "/stacks/1/backup-plan", stackPlan(99))
	p.want(422, "invalid", "PUT", "/stacks/1/backup-plan", stackPlan(disk, "hour", 24))
	p.want(409, "feature_off", "PUT", "/stacks/1/backup-plan", stackPlan(drive))
	a.as(auth.RoleViewer).want(403, "forbidden", "PUT", "/stacks/1/backup-plan", stackPlan(disk))
	if got := p.do("GET", "/stacks/1/backups", nil).Body.String(); strings.TrimSpace(got) != "[]" {
		t.Errorf("without a plan: %s", got)
	}

	bare := func() bool {
		return strings.Contains(p.do("GET", "/security", nil).Body.String(), "Docker stacks without a backup plan: web.")
	}
	if !bare() {
		t.Error("the security check doesn't name the stack")
	}
	p.want(200, "", "PUT", "/stacks/1/backup-plan", stackPlan(disk))
	if bare() {
		t.Error("the security check still names the stack")
	}
	if got := p.want(200, "", "GET", "/stacks/1/backup-plan", nil); got["keep_weekly"] != 4.0 || got["stop"] != true || got["last_ok_at"] != 0.0 {
		t.Errorf("plan: %v", got)
	}
	p.want(409, "in_use", "DELETE", "/backup-targets/"+itoa(int(disk)), nil)

	a.unconfirm()
	p.want(200, "", "PUT", "/stacks/1/backup-plan", stackPlan(disk, "keep_daily", 9))
	p.want(403, "reauth_required", "PUT", "/stacks/1/backup-plan", stackPlan(disk, "keep_daily", 8))
	p.want(403, "reauth_required", "PUT", "/stacks/1/backup-plan", stackPlan(disk, "keep_daily", 9, "enabled", false))
	if !a.exists("stack_backup_plans WHERE keep_daily = 9 AND enabled = 1") {
		t.Error("changed without a confirmation")
	}
}

// Whoever has only the session must not get rid of old backups with a plan that keeps less.
func TestPlansForUsedPlacesNeedAConfirmation(t *testing.T) {
	a, agent := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	p.want(202, "", "POST", "/stacks", customStack("web", testCompose))
	a.work()
	old, fresh, site := a.target("old", "local:old"), a.target("fresh", "local:fresh"), a.site("shop")
	snapshots := []ops.Snapshot{{ID: daySnapshot, Time: "2026-01-02T03:00:00Z"}}
	sitePlan := func(target int64) map[string]any {
		return map[string]any{"target_id": target, "hour": 3, "keep_daily": 1, "keep_weekly": 0, "keep_monthly": 0, "enabled": true}
	}
	a.unconfirm()

	agent.answer("stack.backup_list", ops.StackBackupListOut{Snapshots: snapshots})
	agent.answer("backup.list", ops.BackupListOut{Snapshots: snapshots})
	p.want(403, "reauth_required", "PUT", "/stacks/1/backup-plan", stackPlan(old))
	p.want(403, "reauth_required", "PUT", sitePathOf(site, "/backup-plan"), sitePlan(old))
	p.want(403, "reauth_required", "POST", "/backup-plans", sitePlan(old))

	agent.answer("stack.backup_list", ops.StackBackupListOut{Snapshots: []ops.Snapshot{}})
	agent.answer("backup.list", ops.BackupListOut{Snapshots: []ops.Snapshot{}})
	p.want(200, "", "PUT", "/stacks/1/backup-plan", stackPlan(fresh, "keep_daily", 1))
	p.want(200, "", "PUT", sitePathOf(site, "/backup-plan"), sitePlan(fresh))

	// Not by way of an empty place either.
	agent.answer("stack.backup_list", ops.StackBackupListOut{Snapshots: snapshots})
	agent.answer("backup.list", ops.BackupListOut{Snapshots: snapshots})
	p.want(403, "reauth_required", "PUT", "/stacks/1/backup-plan", stackPlan(old, "keep_daily", 1))
	p.want(403, "reauth_required", "PUT", sitePathOf(site, "/backup-plan"), sitePlan(old))
	p.want(200, "", "PUT", "/stacks/1/backup-plan", stackPlan(fresh, "keep_daily", 1, "hour", 5))

	// What the panel noted is enough, and so is a target that doesn't answer.
	a.exec("DELETE FROM stack_backup_plans")
	row := a.stackRow(1)
	err := a.Store.AddStackBackup(t.Context(), db.AddStackBackupParams{
		Snapshot: daySnapshot, TargetID: old, StackID: 1, Compose: row.Compose, Limits: row.Limits, Ports: "[]", Modules: "{}", CreatedAt: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	agent.answer("stack.backup_list", ops.StackBackupListOut{Snapshots: []ops.Snapshot{}})
	p.want(403, "reauth_required", "PUT", "/stacks/1/backup-plan", stackPlan(old))
	agent.fail = func(proto.Request) bool { return true }
	p.want(403, "reauth_required", "PUT", "/stacks/1/backup-plan", stackPlan(fresh))
}

func TestStackBackupsAndRestore(t *testing.T) {
	a, agent := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	p.want(202, "", "POST", "/stacks", customStack("web", testCompose))
	p.want(202, "", "POST", "/stacks", customStack("other", strings.Replace(testCompose, "8080", "9090", 1)))
	a.work()
	p.want(200, "", "PUT", "/stacks/1/backup-plan", stackPlan(a.target("disk", "local:main")))
	row := a.stackRow(1)
	err := a.Store.AddStackBackup(t.Context(), db.AddStackBackupParams{
		Snapshot: daySnapshot, TargetID: 1, StackID: 1, Reason: "module", Compose: row.Compose, EnvEnc: row.EnvEnc, Limits: row.Limits,
		Ports: `[{"port":9090,"container_port":80,"protocol":"tcp"}]`, Modules: "{}", CreatedAt: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	agent.answer("stack.backup_list", ops.StackBackupListOut{Snapshots: []ops.Snapshot{
		{ID: "ccccccccdddddddd", Time: "2026-01-01T03:00:00Z"}, {ID: daySnapshot, Time: "2026-01-02T03:00:00Z", Size: 7},
	}})
	var list []map[string]any
	if err := json.Unmarshal(p.do("GET", "/stacks/1/backups", nil).Body.Bytes(), &list); err != nil || len(list) != 2 ||
		list[0]["reason"] != "module" || list[0]["settings"] != true || list[1]["reason"] != "unknown" || list[1]["settings"] != false {
		t.Fatalf("%v, %v", list, err)
	}

	restore := func(snapshot string, settings bool) map[string]any {
		return map[string]any{"snapshot": snapshot, "settings": settings}
	}
	p.want(422, "invalid", "POST", "/stacks/1/backups/restore", restore("latest", false))
	p.want(409, "no_settings", "POST", "/stacks/1/backups/restore", restore("cccccccc", true))
	if got := p.want(409, "ports_taken", "POST", "/stacks/1/backups/restore", restore(daySnapshot, true)); !strings.Contains(got["message"].(string), "stack other") {
		t.Errorf("%v", got)
	}
	p.want(409, "no_backup_plan", "POST", "/stacks/2/backups/restore", restore(daySnapshot, false))
	a.unconfirm()
	p.want(403, "reauth_required", "POST", "/stacks/1/backups/restore", restore(daySnapshot, false))
	if a.exists("jobs WHERE state = 'queued'") {
		t.Error("a refused restore left a job")
	}
	p.want(202, "", "POST", "/stacks/1/backups", nil)
	p.want(409, "busy", "POST", "/stacks/1/backups", nil)
}
