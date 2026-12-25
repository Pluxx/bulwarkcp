package api

import (
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
)

func TestReboot(t *testing.T) {
	a, agent := newSystemAPI(t)
	at := time.Now().Add(time.Hour).Unix()
	agent.set("system.info", ops.SystemInfoOut{Hostname: "web1", RebootAt: at})
	agent.set("system.reboot", ops.SystemRebootOut{At: at})
	owner := a.as(auth.RoleOwner)
	body := func(changes map[string]any) map[string]any {
		out := map[string]any{"hostname": "web1"}
		for k, v := range changes {
			out[k] = v
		}
		return out
	}

	admin := a.as(auth.RoleAdmin)
	admin.want(403, "forbidden", "POST", "/system/reboot", body(nil))
	admin.want(403, "forbidden", "DELETE", "/system/reboot", nil)
	for name, c := range map[string]struct {
		body  map[string]any
		field string
	}{
		"other name": {map[string]any{"hostname": "web2"}, "hostname"},
		"no name":    {map[string]any{"hostname": ""}, "hostname"},
		"both":       {body(map[string]any{"minutes": 5, "hour": 3}), "minutes"},
	} {
		if got := owner.want(422, "invalid", "POST", "/system/reboot", c.body); got["field"] != c.field {
			t.Errorf("%s: %v", name, got)
		}
	}
	for name, changes := range map[string]map[string]any{"too soon": {"minutes": 0}, "too late": {"minutes": 1441}, "no hour": {"hour": 24}} {
		if w := owner.do("POST", "/system/reboot", body(changes)); w.Code < 400 || w.Code >= 500 {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if agent.count("system.reboot") != 0 {
		t.Fatal("a refused request reached the agent")
	}

	id, err := a.enqueueForTest(t, jobs.Spec{Kind: "backup.run", Title: "Back up shop", Args: struct{}{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE jobs SET state = 'running' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	if got := owner.want(409, "busy", "POST", "/system/reboot", body(nil)); !strings.Contains(got["message"].(string), "Back up shop") {
		t.Fatalf("doesn't say what runs: %v", got)
	}
	if got := owner.want(200, "", "POST", "/system/reboot", body(map[string]any{"force": true, "hour": 3})); int64(got["at"].(float64)) != at {
		t.Fatalf("%v", got)
	}
	if got := a.as(auth.RoleViewer).want(200, "", "GET", "/system", nil); int64(got["reboot_at"].(float64)) != at {
		t.Fatalf("the plan doesn't show: %v", got["reboot_at"])
	}
	owner.want(204, "", "DELETE", "/system/reboot", nil)
	agent.set("system.reboot_cancel", proto.Errorf("conflict", "another kind of shutdown"))
	owner.want(409, "conflict", "DELETE", "/system/reboot", nil)
	agent.set("system.info", ops.SystemInfoOut{Hostname: "web1"})
	if got := owner.want(200, "", "GET", "/system", nil); got["reboot_at"] != nil {
		t.Fatalf("a plan without one: %v", got["reboot_at"])
	}
}

func (a *testAPI) enqueueForTest(t *testing.T, spec jobs.Spec) (int64, error) {
	t.Helper()
	return jobs.Enqueue(t.Context(), a.Store.Queries, a.Box, spec)
}

func TestNextHour(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		now   time.Time
		hour  int
		hours float64
	}{
		{time.Date(2026, 12, 24, 22, 30, 0, 0, berlin), 3, 4.5},
		{time.Date(2026, 12, 24, 1, 0, 0, 0, berlin), 3, 2},
		{time.Date(2026, 12, 24, 3, 0, 0, 0, berlin), 3, 24},
		{time.Date(2026, 10, 24, 4, 0, 0, 0, berlin), 4, 25}, // summer time ends
		{time.Date(2026, 3, 28, 4, 0, 0, 0, berlin), 4, 23},
	} {
		if got := nextHour(c.now, c.hour).Sub(c.now).Hours(); got != c.hours {
			t.Errorf("%s to %d: %v hours", c.now, c.hour, got)
		}
	}
}
