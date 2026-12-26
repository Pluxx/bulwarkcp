package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func TestPanelBackupPlan(t *testing.T) {
	a := newTestAPI(t)
	owner, admin := a.as(auth.RoleOwner), a.as(auth.RoleAdmin)
	target := a.target("vault", "rest:https://backup.example.com/panel")
	body := func(change map[string]any) map[string]any {
		b := map[string]any{"target_id": target, "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "enabled": true}
		for k, v := range change {
			b[k] = v
		}
		return b
	}
	for _, o := range [][2]string{{"GET", "/panel-backup"}, {"PUT", "/panel-backup"}, {"POST", "/panel-backup/run"}, {"GET", "/panel-backup/snapshots"}, {"GET", "/panel-rebuild"}, {"POST", "/panel-rebuild"}, {"DELETE", "/panel-rebuild"}} {
		admin.want(403, "forbidden", o[0], o[1], body(nil))
	}
	owner.want(409, "no_backup_plan", "POST", "/panel-backup/run", nil)
	if out := owner.want(200, "", "GET", "/panel-backup", nil); out["plan"] != nil {
		t.Fatal(out)
	}
	owner.want(422, "invalid", "PUT", "/panel-backup", body(map[string]any{"target_id": 999}))
	owner.want(422, "invalid", "PUT", "/panel-backup", body(map[string]any{"keep_daily": 0, "keep_weekly": 0, "keep_monthly": 0}))
	owner.want(422, "invalid", "PUT", "/panel-backup", body(map[string]any{"password": "too short"}))
	made, _ := owner.want(200, "", "PUT", "/panel-backup", body(nil))["password"].(string)
	if len(made) < 40 {
		t.Fatal("the owner doesn't learn the new password")
	}
	again := owner.want(200, "", "PUT", "/panel-backup", body(map[string]any{"enabled": false}))
	out := owner.want(200, "", "GET", "/panel-backup", nil)
	if again["password"] != nil || strings.Contains(fmt.Sprint(out), made) || out["password_set"] != true {
		t.Fatal("the password is shown a second time", again, out)
	}
	if _, place, err := jobs.OpenPanelPlace(t.Context(), a.Store.Queries, a.Box); err != nil || place.Password != made {
		t.Fatal("the backup has another password than the owner", err)
	}
	path := fmt.Sprintf("/backup-targets/%d", target)
	admin.want(409, "in_use", "DELETE", path, nil)
	owner.want(202, "", "POST", "/panel-backup/run", nil)
	owner.want(409, "running", "POST", "/panel-backup/run", nil)
	owner.want(409, "running", "PUT", "/panel-backup", body(map[string]any{"password": "correct horse battery"}))
}

func TestPanelBackupPassword(t *testing.T) {
	a, agent := newStackAPI(t)
	owner := a.as(auth.RoleOwner)
	plan := map[string]any{"target_id": a.target("disk", "local:main"), "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "enabled": true, "password": "the first password"}
	if out := owner.want(200, "", "PUT", "/panel-backup", plan); out["password"] != nil {
		t.Fatal("a typed password came back")
	}
	password := func() string {
		_, place, err := jobs.OpenPanelPlace(t.Context(), a.Store.Queries, a.Box)
		if err != nil {
			t.Fatal(err)
		}
		return place.Password
	}
	plan["password"] = "the second password"
	agent.mu.Lock()
	agent.fail = func(r proto.Request) bool { return r.Op == "panel.backup_password" }
	agent.mu.Unlock()
	if owner.do("PUT", "/panel-backup", plan); password() != "the first password" {
		t.Fatal("stored although the repository still has the old one")
	}
	agent.mu.Lock()
	agent.fail = nil
	agent.mu.Unlock()
	if owner.want(200, "", "PUT", "/panel-backup", plan); password() != "the second password" {
		t.Fatal("not stored")
	}
}

func TestNoTargetWhereThePanelKeepsItsBackups(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	a.target("vault", "s3:https://s3.example.com/bucket")
	a.target("deep", "s3:https://s3.example.com/other/panel")
	for address, code := range map[string]int{
		"s3:https://s3.example.com/bucket/panel": 422, "s3:https://S3.example.com:443/bucket//panel/x": 422, "s3:https://s3.example.com/other": 422,
		"s3:https://s3.example.com/bucket/sites": 200,
	} {
		if got := admin.do("POST", "/backup-targets", map[string]any{"name": address[len(address)-9:], "repository": address, "env": []any{}}).Code; got != code {
			t.Errorf("%s: %d", address, got)
		}
	}
}

func TestNoBackupOfHalfTheData(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	site := a.site("shop")
	target := a.target("vault", "rest:https://backup.example.com/x")
	if err := errors.Join(
		a.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: site.ID, TargetID: target, KeepDaily: 1, Format: "snapshots", Enabled: 1}),
		a.Store.AddRebuildItem(t.Context(), db.AddRebuildItemParams{Kind: "site", Name: "shop"}),
	); err != nil {
		t.Fatal(err)
	}
	run := fmt.Sprintf("/sites/%d/backups", site.ID)
	owner.want(409, "half_set_up", "POST", run, nil)
	if err := a.Store.SetRebuildItem(t.Context(), db.SetRebuildItemParams{State: "skipped", ID: 1}); err != nil {
		t.Fatal(err)
	}
	owner.want(202, "", "POST", run, nil)
}

func TestPanelRebuild(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	owner.want(409, "conflict", "POST", "/panel-rebuild", nil)
	if err := a.Store.AddRebuildItem(t.Context(), db.AddRebuildItemParams{Kind: "site", Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	owner.want(202, "", "POST", "/panel-rebuild", nil)
	owner.want(409, "running", "POST", "/panel-rebuild", nil)
	owner.want(409, "running", "DELETE", "/panel-rebuild", nil)
	if err := a.Store.CancelOpenJobs(t.Context(), db.CancelOpenJobsParams{}); err != nil {
		t.Fatal(err)
	}
	owner.want(204, "", "DELETE", "/panel-rebuild", nil)
	if items, err := a.Store.ListRebuildItems(t.Context()); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
}

func TestReportNamesMissingPanelBackup(t *testing.T) {
	a := newTestAPI(t)
	owner, admin := a.as(auth.RoleOwner), a.as(auth.RoleAdmin)
	a.site("shop")
	mentions := func(p *person) bool {
		return strings.Contains(p.do("GET", "/security", nil).Body.String(), "The panel itself has no backup outside this server")
	}
	if !mentions(owner) || mentions(admin) {
		t.Fatal("only owners can change this, so only they should read it")
	}
	set := func(target int64) {
		if err := a.Store.SetPanelBackupPlan(t.Context(), db.SetPanelBackupPlanParams{TargetID: target, PasswordEnc: []byte{1}, KeepDaily: 7, Enabled: 1}); err != nil {
			t.Fatal(err)
		}
	}
	set(a.target("disk", "local:main"))
	if !mentions(owner) {
		t.Fatal("a backup on the server itself passed")
	}
	set(a.target("vault", "rest:https://backup.example.com/panel"))
	if mentions(owner) {
		t.Fatal("still mentioned")
	}
}
