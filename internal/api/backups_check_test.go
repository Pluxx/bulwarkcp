package api

import (
	"fmt"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
)

func TestBackupCheck(t *testing.T) {
	a := newTestAPI(t)
	id := a.target("box", "local:main")
	path := fmt.Sprintf("/backup-targets/%d/check", id)
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper)
	dev.want(403, "forbidden", "PUT", path, map[string]any{"days": 7})
	dev.want(403, "forbidden", "POST", path, nil)
	if w := admin.do("PUT", path, map[string]any{"days": 8}); w.Code < 400 || w.Code >= 500 {
		t.Errorf("8 days: %d", w.Code)
	}
	admin.want(404, "", "PUT", "/backup-targets/99/check", map[string]any{"days": 7})
	admin.want(404, "", "POST", "/backup-targets/99/check", nil)
	admin.want(204, "", "PUT", path, map[string]any{"days": 7})
	if !a.exists("backup_targets WHERE check_days = 7") {
		t.Error("the schedule was not stored")
	}
	admin.want(204, "", "PUT", path, map[string]any{"days": 7, "load": true})
	admin.want(204, "", "PUT", path, map[string]any{"days": 30})
	if !a.exists("backup_targets WHERE check_days = 30 AND check_load = 1") {
		t.Error("another schedule switched the loading off")
	}
	admin.want(202, "", "POST", path, nil)
	admin.want(409, "running", "POST", path, nil)

	if err := jobs.RaiseAlert(t.Context(), a.deps(), jobs.Alert{Key: fmt.Sprintf("backup-check:%d", id), Severity: "critical", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	if body := admin.do("GET", "/alerts", nil).Body.String(); !strings.Contains(body, `"page":"/backups/targets"`) {
		t.Errorf("the alert leads nowhere: %s", body)
	}
	if body := dev.do("GET", "/alerts", nil).Body.String(); strings.Contains(body, "/backups/targets") {
		t.Errorf("a developer is sent to a page they can't use: %s", body)
	}
}
