package jobs

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

func TestReboot(t *testing.T) {
	r, agent := newRun(t)
	planned := int64(0)
	agent.on("system.reboot", func(in map[string]any) (any, error) {
		planned = time.Now().Add(time.Duration(in["minutes"].(float64)) * time.Minute).Unix()
		return ops.SystemRebootOut{At: planned}, nil
	})
	agent.on("system.reboot_cancel", func(map[string]any) (any, error) { planned = 0; return ops.SystemRebootCancelOut{}, nil })
	agent.on("system.info", func(map[string]any) (any, error) { return ops.SystemInfoOut{RebootAt: planned}, nil })
	plan := func(delay time.Duration, force bool) time.Time {
		t.Helper()
		at, err := PlanReboot(t.Context(), r.Deps, "owner", delay, force)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	checks := func() (n int) {
		for _, kind := range jobKinds(t, r) {
			if kind == rebootCheck {
				n++
			}
		}
		return n
	}

	if plan(time.Minute, false); checks() != 0 {
		t.Fatal("a check that comes too late")
	}
	if plan(time.Hour, true); checks() != 0 {
		t.Fatal("a forced restart waits")
	}
	at := plan(59*time.Minute+time.Second, false)
	if got := agent.inputs("system.reboot", "minutes"); got[2] != float64(60) || checks() != 1 {
		t.Fatalf("%v, %d checks", got, checks())
	}

	args := rebootCheckArgs{At: at.Unix(), Until: time.Now().Add(rebootPatience).Unix()}
	run := func(a rebootCheckArgs) {
		t.Helper()
		if err := checkBeforeReboot(t.Context(), r, a); err != nil {
			t.Fatal(err)
		}
	}
	if run(args); planned != at.Unix() {
		t.Fatal("moved without a reason")
	}
	id, err := Enqueue(t.Context(), r.Store.Queries, r.Box, Spec{Kind: "backup.restore", Title: "Restore a backup of shop", Args: struct{}{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store.DB.ExecContext(t.Context(), "UPDATE jobs SET state = 'running' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	if run(rebootCheckArgs{At: at.Unix() + 60, Until: args.Until}); planned != at.Unix() {
		t.Fatal("the check of an older plan moved the new one")
	}
	planned = at.Unix()
	if run(args); checks() != 2 || agent.count("system.reboot") != 4 || !strings.Contains(r.Result, "Restore a backup of shop") {
		t.Fatalf("the restore would be cut off: %q", r.Result)
	}
	args = rebootCheckArgs{At: planned, Until: time.Now().Add(time.Minute).Unix()}
	if run(args); planned != 0 || openAlerts(t, r) != 1 {
		t.Fatal("waits forever, or nobody hears of it")
	}
	if plan(time.Minute, true); openAlerts(t, r) != 0 {
		t.Fatal("the alert stays after a new plan")
	}
}

func TestNoBackupRightBeforeReboot(t *testing.T) {
	r, agent := newRun(t)
	newPlan(t, r, newSite(t, r, "shop"))
	now := time.Now()
	due := func(at int64, failure error) error {
		agent.on("system.info", func(map[string]any) (any, error) { return ops.SystemInfoOut{RebootAt: at}, failure })
		return enqueueDueBackups(t.Context(), r.Deps, now)
	}
	if err := due(0, errors.New("no answer")); err == nil {
		t.Fatal("the failure is lost")
	}
	if err := due(now.Add(time.Minute).Unix(), nil); err != nil || len(jobKinds(t, r)) != 0 {
		t.Fatalf("a backup starts right before the restart: %v", err)
	}
	if err := due(now.Add(time.Hour).Unix(), nil); err != nil || !slices.Equal(jobKinds(t, r), []string{"backup.run"}) {
		t.Fatalf("no backup: %v", err)
	}
}

func TestRemindOfRestart(t *testing.T) {
	r, _ := newRun(t)
	for _, needed := range []bool{true, true, false} {
		if err := remindOfRestart(t.Context(), r.Deps, needed); err != nil {
			t.Fatal(err)
		}
		_, err := r.Store.OpenAlert(t.Context(), rebootNeeded)
		if (err == nil) != needed {
			t.Errorf("needed %v: %v", needed, err)
		}
	}
}

func TestRebootCheckFails(t *testing.T) {
	r, agent := newRun(t)
	agent.on("system.info", func(map[string]any) (any, error) { return nil, errors.New("no answer") })
	agent.on("system.reboot_cancel", func(map[string]any) (any, error) { return ops.SystemRebootCancelOut{}, nil })
	if err := checkBeforeReboot(t.Context(), r, rebootCheckArgs{At: 1}); err == nil || agent.count("system.reboot_cancel") != 1 {
		t.Fatalf("the server restarts although nobody knows what runs: %v", err)
	}
}
