package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const (
	oldCompose = "services: {web: {image: nginx:1.28}}\n"
	newCompose = "services: {web: {image: nginx:1.29}}\n"
	webPort    = `[{"port":8080,"container_port":80,"protocol":"tcp","open":true,"http":false}]`
	dayPort    = `[{"port":9090,"container_port":80,"protocol":"tcp","open":true,"http":false}]`
	stackEnv   = "stack-secret-value"
)

// plainStack is a running stack with a daily backup.
func plainStack(t *testing.T, r *Run, name string) db.Stack {
	t.Helper()
	env, err := r.Box.SealJSON(StackEnvLabel(name), []ops.Env{{Name: "PASSWORD", Value: stackEnv}})
	if err != nil {
		t.Fatal(err)
	}
	stack, err := r.Store.CreateStack(t.Context(), db.CreateStackParams{
		Name: name, Compose: newCompose, EnvEnc: env, Limits: `{"memory_mb":512,"cpu_percent":100,"tasks":128}`, Ports: webPort, CreatedAt: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	stack.State, stack.Modules = StackActive, `{"mods":{"notes":"[1]"}}`
	if err := StoreStack(t.Context(), r.Store.Queries, r.Box, stack); err != nil {
		t.Fatal(err)
	}
	return stack
}

func planStack(t *testing.T, r *Run, stack db.Stack) int64 {
	t.Helper()
	target, err := r.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{
		Name: "disk", Repository: "local:main", PasswordEnc: r.Box.Seal(TargetLabel("disk", "password"), []byte("repository-password")),
	})
	if err == nil {
		err = r.Store.SetStackBackupPlan(t.Context(), db.SetStackBackupPlanParams{StackID: stack.ID, TargetID: target, Hour: 3, KeepDaily: 7, Stop: 1, Enabled: 1})
	}
	if err != nil {
		t.Fatal(err)
	}
	return target
}

// noteSnapshot is what an earlier backup left: another version of the stack.
func noteSnapshot(t *testing.T, r *Run, stack db.Stack, target int64, id string) {
	t.Helper()
	err := r.Store.AddStackBackup(t.Context(), db.AddStackBackupParams{
		Snapshot: id, TargetID: target, StackID: stack.ID, Compose: oldCompose, EnvEnc: stack.EnvEnc, Limits: stack.Limits, Ports: dayPort, Modules: `{}`, CreatedAt: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func stackOf(t *testing.T, r *Run, id int64) db.Stack {
	t.Helper()
	row, err := r.Store.GetStack(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// steps lists what the agent did to stacks, without looking.
func (a *opsAgent) steps() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, c := range a.calls {
		var in map[string]any
		_ = json.Unmarshal(c.Input, &in)
		switch c.Op {
		case "stack.apply":
			version := "new"
			if in["compose"] == oldCompose {
				version = "old"
			}
			step := "apply " + version
			if in["start"] == true {
				step += " and start"
			}
			out = append(out, step)
		case "stack.control":
			out = append(out, in["action"].(string))
		case "stack.backup":
			out = append(out, "backup")
		case "stack.restore":
			out = append(out, "restore "+in["snapshot"].(string)[:1])
		}
	}
	return out
}

func wantSteps(t *testing.T, agent *opsAgent, want ...string) {
	t.Helper()
	if got := agent.steps(); !slices.Equal(got, want) {
		t.Errorf("the agent did %q, want %q", got, want)
	}
}

func snapshotsAt(ids ...string) func(map[string]any) (any, error) {
	return func(map[string]any) (any, error) {
		out := ops.StackBackupListOut{}
		for i, id := range ids {
			out.Snapshots = append(out.Snapshots, snapshotAt(id, time.Now().Add(-time.Duration(i)*time.Hour)))
		}
		return out, nil
	}
}

func fails(text string) func(map[string]any) (any, error) {
	return func(map[string]any) (any, error) { return nil, errors.New(text) }
}

func newRestore(t *testing.T) (*Run, *opsAgent, db.Stack, int64) {
	t.Helper()
	r, agent := newRun(t)
	stack := plainStack(t, r, "web")
	target := planStack(t, r, stack)
	noteSnapshot(t, r, stack, target, oldSnapshot)
	agent.on("stack.backup_list", snapshotsAt(oldSnapshot))
	agent.on("stack.backup", func(in map[string]any) (any, error) {
		if in["keep_all"] != true || in["stop"] != true {
			t.Errorf("safety copy: %v", in)
		}
		return ops.StackBackupOut{Snapshot: newSnapshot, Size: 1 << 20}, nil
	})
	return r, agent, stack, target
}

func TestRestoreStackWithSettings(t *testing.T) {
	r, agent, stack, target := newRestore(t)
	if err := restoreStack(t.Context(), r, StackRestoreArgs{StackID: stack.ID, Snapshot: oldSnapshot[:8], Settings: true}); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, agent, "backup", "apply old", "restore a", "start")
	if got := stackOf(t, r, stack.ID); got.State != StackActive || got.Compose != oldCompose || got.Modules != "{}" || got.LastError != "" || len(StackPorts(got.Ports)) != 1 || StackPorts(got.Ports)[0].Port != 9090 {
		t.Errorf("%+v", got)
	}
	safety, err := FindStackBackup(t.Context(), r.Store.Queries, stack.ID, target, newSnapshot)
	if err != nil || safety.Reason != beforeRestore || safety.Compose != newCompose || safety.Modules != stack.Modules {
		t.Errorf("the note about the safety copy: %+v, %v", safety, err)
	}
	if !strings.Contains(r.Result, newSnapshot[:8]) {
		t.Errorf("result: %s", r.Result)
	}
	var port int
	if err := r.Store.DB.QueryRowContext(t.Context(), "SELECT port FROM firewall_rules WHERE stack_id = ? AND enabled = 1", stack.ID).Scan(&port); err != nil || port != 9090 {
		t.Errorf("open port %d, %v", port, err)
	}
}

func TestRestoreRefusesTakenPorts(t *testing.T) {
	r, agent, stack, _ := newRestore(t)
	other := plainStack(t, r, "other")
	other.Ports = dayPort
	if err := StoreStack(t.Context(), r.Store.Queries, r.Box, other); err != nil {
		t.Fatal(err)
	}
	err := restoreStack(t.Context(), r, StackRestoreArgs{StackID: stack.ID, Snapshot: oldSnapshot, Settings: true})
	if taken := (ErrPortTaken{}); !errors.As(err, &taken) || taken.Port.Port != 9090 || !strings.Contains(err.Error(), "the stack other") {
		t.Errorf("%v", err)
	}
	wantSteps(t, agent)
	if got := stackOf(t, r, stack.ID); got.Ports != stack.Ports || got.State != StackActive {
		t.Errorf("%+v", got)
	}
	if err := restoreStack(t.Context(), r, StackRestoreArgs{StackID: stack.ID, Snapshot: oldSnapshot}); err != nil { // the data alone
		t.Error(err)
	}
	wantSteps(t, agent, "backup", "restore a", "start")
}

func TestFailedRestoreGoesBack(t *testing.T) {
	for name, c := range map[string]struct {
		op    string // that fails
		state string
		steps []string
		says  string
	}{
		"no safety copy":      {"stack.backup", StackActive, []string{"backup"}, "nothing was changed"},
		"the data":            {"stack.restore", StackActive, []string{"backup", "apply old", "restore a", "apply new and start"}, "previous version again"},
		"start after it":      {"stack.control", StackFailed, []string{"backup", "apply old", "restore a", "start", "apply new"}, "The data from before is in snapshot cccccccc"},
		"the earlier version": {"stack.apply", StackFailed, []string{"backup", "apply old", "apply new and start"}, "going back to the previous version failed, too"},
	} {
		t.Run(name, func(t *testing.T) {
			r, agent, stack, _ := newRestore(t)
			agent.on(c.op, fails("disk full near "+stackEnv))
			err := restoreStack(t.Context(), r, StackRestoreArgs{StackID: stack.ID, Snapshot: oldSnapshot, Settings: true})
			if err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), stackEnv) {
				t.Errorf("message: %v", err)
			}
			wantSteps(t, agent, c.steps...)
			got := stackOf(t, r, stack.ID)
			if got.State != c.state || got.Compose != newCompose || got.Ports != stack.Ports || got.Modules != stack.Modules {
				t.Errorf("%+v", got)
			}
			if c.op != "stack.backup" && got.LastError != err.Error() {
				t.Errorf("the page says %q", got.LastError)
			}
		})
	}
}

func TestCanceledRestore(t *testing.T) {
	r, agent, stack, _ := newRestore(t)
	ctx, cancel := context.WithCancelCause(t.Context())
	agent.on("stack.restore", func(map[string]any) (any, error) {
		cancel(errCanceled)
		return nil, errors.New("canceled")
	})
	err := restoreStack(ctx, r, StackRestoreArgs{StackID: stack.ID, Snapshot: oldSnapshot})
	if err == nil || !strings.Contains(err.Error(), "it was canceled") {
		t.Errorf("%v", err)
	}
	wantSteps(t, agent, "backup", "restore a", "apply new and start")
	if got := stackOf(t, r, stack.ID); got.State != StackActive {
		t.Errorf("%+v", got)
	}
}

func TestTooLateToCancelARestore(t *testing.T) {
	for name, half := range map[string]bool{"the data is there": false, "half of it": true} {
		t.Run(name, func(t *testing.T) {
			r, agent, stack, _ := newRestore(t)
			ctx, cancel := context.WithCancelCause(t.Context())
			agent.line = map[string]string{"stack.restore": StackSwapStarts}
			agent.on("stack.restore", func(in map[string]any) (any, error) {
				if in["snapshot"] != oldSnapshot { // the way back
					return ops.StackRestoreOut{}, nil
				}
				for !heard(r, StackSwapStarts) {
					time.Sleep(time.Millisecond)
				}
				cancel(errCanceled)
				if half {
					return nil, proto.Errorf(ops.FilesReplaced, "only some")
				}
				return ops.StackRestoreOut{}, nil
			})
			err := restoreStack(ctx, r, StackRestoreArgs{StackID: stack.ID, Snapshot: oldSnapshot})
			if half {
				wantSteps(t, agent, "backup", "restore a", "apply new", "restore c", "start")
				if err == nil || !strings.Contains(err.Error(), "previous version again, with the data of snapshot") {
					t.Error(err)
				}
			} else {
				wantSteps(t, agent, "backup", "restore a", "start")
				if err != nil {
					t.Error(err)
				}
			}
			if got := stackOf(t, r, stack.ID); got.State != StackActive {
				t.Errorf("%+v", got)
			}
		})
	}
}

func heard(r *Run, line string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.lines, line)
}

func fastHealth(t *testing.T) {
	t.Helper()
	pause, limit := healthPause, healthLimit
	healthPause, healthLimit = time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { healthPause, healthLimit = pause, limit })
}

func containers(list ...ops.Container) func(map[string]any) (any, error) {
	return func(map[string]any) (any, error) { return ops.StackStatusOut{Containers: list}, nil }
}

func moduleChange(stack db.Stack, backup bool) StackModuleArgs {
	next := stack
	next.Compose, next.Modules = oldCompose, `{"mods":{"notes":"[2]"}}` // "old" is only the other text
	return StackModuleArgs{StackID: stack.ID, Module: "mods", Next: next, Backup: backup}
}

func TestModuleChange(t *testing.T) {
	fastHealth(t)
	healthy := containers(ops.Container{Name: "web", State: "running", Status: "Up 5 minutes (healthy)"})
	unhealthy := containers(ops.Container{Name: "web", State: "running", Status: "Up 5 minutes (unhealthy)"})
	starting := containers(ops.Container{Name: "web", State: "running", Status: "Up 5 minutes (health: starting)"})
	for name, c := range map[string]struct {
		status func(map[string]any) (any, error)
		state  string
		backup bool
		steps  []string
		says   string // empty: it worked
	}{
		"healthy":                  {healthy, StackActive, true, []string{"backup", "apply old and start"}, ""},
		"a stopped stack":          {unhealthy, StackStopped, false, []string{"apply old"}, ""},
		"unhealthy":                {unhealthy, StackActive, true, []string{"backup", "apply old and start", "apply new", "restore c", "start"}, "with the data of snapshot cccccccc"},
		"unhealthy without backup": {unhealthy, StackActive, false, []string{"apply old and start", "apply new and start"}, "previous version again"},
		"never ready":              {starting, StackActive, false, []string{"apply old and start", "apply new and start"}, "web is starting"},
	} {
		t.Run(name, func(t *testing.T) {
			r, agent := newRun(t)
			stack := plainStack(t, r, "web")
			planStack(t, r, stack)
			stack.State = c.state
			if err := StoreStack(t.Context(), r.Store.Queries, r.Box, stack); err != nil {
				t.Fatal(err)
			}
			agent.on("stack.status", c.status)
			agent.on("stack.backup", func(map[string]any) (any, error) { return ops.StackBackupOut{Snapshot: newSnapshot}, nil })
			err := applyModuleChange(t.Context(), r, moduleChange(stack, c.backup))
			wantSteps(t, agent, c.steps...)
			got, want := stackOf(t, r, stack.ID), stack
			if c.says == "" {
				want = moduleChange(stack, c.backup).Next
			}
			if got.Compose != want.Compose || got.Modules != want.Modules || got.State != c.state {
				t.Errorf("%+v", got)
			}
			if (err == nil) != (c.says == "") || err != nil && (!strings.Contains(err.Error(), c.says) || got.LastError != err.Error()) {
				t.Errorf("message: %v, the page says %q", err, got.LastError)
			}
		})
	}
}

func TestModuleChangeNeedsItsBackup(t *testing.T) {
	r, agent := newRun(t)
	stack := plainStack(t, r, "web")
	if err := applyModuleChange(t.Context(), r, moduleChange(stack, true)); err == nil {
		t.Error("changed without a plan")
	}
	planStack(t, r, stack)
	agent.on("stack.backup", fails("disk full"))
	if err := applyModuleChange(t.Context(), r, moduleChange(stack, true)); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("%v", err)
	}
	wantSteps(t, agent, "backup")
	if got := stackOf(t, r, stack.ID); got.Compose != newCompose || got.State != StackActive {
		t.Errorf("%+v", got)
	}
}

func TestStackHealth(t *testing.T) {
	start := time.Now()
	up := func(status string) ops.Container { return ops.Container{Name: "a", State: "running", Status: status} }
	for name, c := range map[string]struct {
		looks []ops.Container // one for each pause
		bad   bool
		ready bool // at the last look
	}{
		"runs":               {looks: []ops.Container{up("Up 2 seconds"), up("Up 7 seconds"), up("Up 12 seconds")}, ready: true},
		"crashes unseen":     {looks: []ops.Container{up("Up 4 seconds"), up("Up 9 seconds"), up("Up 1 second"), up("Up 6 seconds"), up("Up 11 seconds"), up("Up Less than a second"), up("Up 5 seconds"), up("Up 10 seconds"), up("Up 1 second")}, bad: true},
		"restarting":         {looks: slices.Repeat([]ops.Container{{Name: "a", State: "restarting", Status: "Restarting (1) 3 seconds ago"}}, 3), bad: true},
		"ends with an error": {looks: slices.Repeat([]ops.Container{{Name: "a", State: "exited", Status: "Exited (1) 3 seconds ago"}}, 3), bad: true},
		"only setup":         {looks: slices.Repeat([]ops.Container{{Name: "a", State: "exited", Status: "Exited (0) 3 seconds ago"}}, 9)},
		"older than exact":   {looks: []ops.Container{up("Up About a minute"), up("Up 2 minutes")}, ready: true},
	} {
		h := stackHealth{restarts: map[string]int{}, since: map[string]time.Time{}}
		var err error
		waiting := ""
		for i, look := range c.looks {
			if waiting, err = h.look([]ops.Container{look}, start.Add(time.Duration(i)*healthPause)); err != nil {
				break
			}
		}
		if (err != nil) != c.bad || !c.bad && (waiting == "") != c.ready {
			t.Errorf("%s: %q, %v", name, waiting, err)
		}
	}
}

func TestInterruptedStackChange(t *testing.T) {
	r, _ := newRun(t)
	stack := plainStack(t, r, "web")
	target := planStack(t, r, stack)
	pick := func(kind string) db.Stack {
		t.Helper()
		id := enqueued(t, r, Spec{Kind: kind, StackID: &stack.ID, Args: struct{}{}})
		execSQL(t, r.Deps, "UPDATE jobs SET state = 'running', started_at = 10 WHERE id = ?", id)
		if err := pickUpInterrupted(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
		execSQL(t, r.Deps, "DELETE FROM jobs")
		return stackOf(t, r, stack.ID)
	}
	reserved := stack
	reserved.Ports, _ = encodePorts(WithReleasing(StackPorts(webPort), StackPorts(dayPort)))
	if err := StoreStack(t.Context(), r.Store.Queries, r.Box, reserved); err != nil {
		t.Fatal(err)
	}
	if got := pick(stackRestore); got.State != StackActive || strings.Contains(got.Ports, "9090") {
		t.Errorf("before anything was changed: %+v", got)
	}
	noteSnapshot(t, r, stack, target, oldSnapshot)
	execSQL(t, r.Deps, "UPDATE stacks SET state = 'pending'")
	if got := pick(stackModule); got.State != StackFailed || got.Compose != newCompose || strings.Contains(got.LastError, "snapshot") {
		t.Errorf("without a safety copy: %+v", got)
	}
	execSQL(t, r.Deps, "UPDATE stack_backups SET reason = 'module', created_at = 10")
	execSQL(t, r.Deps, "UPDATE stacks SET state = 'pending'")
	if got := pick(stackModule); got.State != StackFailed || !strings.Contains(got.LastError, oldSnapshot[:8]) {
		t.Errorf("with a safety copy: %+v", got)
	}
	if pick(stackBackup); !slices.Equal(alertKeys(t, r), []string{"stack-backup:1"}) {
		t.Errorf("alerts: %v", alertKeys(t, r))
	}
}

func TestStackBackup(t *testing.T) {
	r, agent := newRun(t)
	stack := plainStack(t, r, "web")
	target := planStack(t, r, stack)
	noteSnapshot(t, r, stack, target, oldSnapshot)
	run := func(ctx context.Context) error { return backUpStack(ctx, r, StackBackupArgs{StackID: stack.ID}) }
	plan := func() db.StackBackupPlan {
		p, err := r.Store.GetStackBackupPlan(t.Context(), stack.ID)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	agent.on("stack.backup", fails("connection refused"))
	if err := run(t.Context()); err == nil || !slices.Equal(alertKeys(t, r), []string{"stack-backup:1"}) || plan().LastRunAt == 0 || plan().LastOkAt != 0 {
		t.Fatalf("%v, alerts %v, %+v", err, alertKeys(t, r), plan())
	}

	agent.on("stack.backup", func(in map[string]any) (any, error) {
		if in["keep_all"] == true || in["keep_daily"] != 7.0 || in["password"] != "repository-password" {
			t.Errorf("input: %v", in)
		}
		return ops.StackBackupOut{Snapshot: newSnapshot, Size: 3 << 20, Stored: 99}, nil
	})
	notes := func() (ids []string) {
		rows, err := r.Store.ListStackBackups(t.Context(), db.ListStackBackupsParams{StackID: stack.ID, TargetID: target})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			ids = append(ids, row.Snapshot)
		}
		return ids
	}
	agent.on("stack.backup_list", snapshotsAt()) // an empty list right after a backup can't be right
	if err := run(t.Context()); err != nil || len(notes()) != 2 {
		t.Fatalf("%v, notes %v", err, notes())
	}
	execSQL(t, r.Deps, "DELETE FROM stack_backups WHERE snapshot = ?", newSnapshot)
	agent.on("stack.backup_list", snapshotsAt(newSnapshot))
	if err := run(t.Context()); err != nil || !slices.Equal(notes(), []string{newSnapshot}) || len(alertKeys(t, r)) != 0 || plan().LastOkAt == 0 || plan().StoredBytes != 99 {
		t.Fatalf("%v, notes %v, alerts %v, %+v", err, notes(), alertKeys(t, r), plan())
	}

	// A person's cancel needs no alert, the end of the worker does.
	r.Job.ID = enqueued(t, r, Spec{Kind: stackBackup, StackID: &stack.ID, Args: StackBackupArgs{}})
	stopped := func() {
		ctx, cancel := context.WithCancel(t.Context())
		agent.on("stack.backup", func(map[string]any) (any, error) { cancel(); return nil, errors.New("canceled") })
		if run(ctx) == nil {
			t.Error("no error")
		}
	}
	execSQL(t, r.Deps, "UPDATE jobs SET cancel = 1")
	if stopped(); len(alertKeys(t, r)) != 0 {
		t.Errorf("alerts after a cancel: %v", alertKeys(t, r))
	}
	execSQL(t, r.Deps, "UPDATE jobs SET cancel = 0")
	if stopped(); len(alertKeys(t, r)) != 1 {
		t.Errorf("alerts after a restart: %v", alertKeys(t, r))
	}

	if err := deleteStack(t.Context(), r, StackArgs{StackID: stack.ID}); err != nil || len(alertKeys(t, r)) != 0 {
		t.Errorf("deleting the stack: %v, alerts %v", err, alertKeys(t, r))
	}
	if err := run(t.Context()); err == nil {
		t.Error("a backup of a stack that is gone")
	}
}

func TestScheduleStackBackups(t *testing.T) {
	r, _ := newRun(t)
	one, two := plainStack(t, r, "one"), plainStack(t, r, "two")
	target := planStack(t, r, one)
	if err := r.Store.SetStackBackupPlan(t.Context(), db.SetStackBackupPlanParams{StackID: two.ID, TargetID: target, Hour: 3, KeepDaily: 7, Enabled: 1}); err != nil {
		t.Fatal(err)
	}
	look := func(want int) {
		t.Helper()
		if err := enqueueDueStackBackups(t.Context(), r.Deps, time.Now()); err != nil || jobCount(t, r) != want {
			t.Fatalf("%v, %d jobs", err, jobCount(t, r))
		}
	}
	look(0) // Docker is off
	if err := features.Set(t.Context(), r.Store, "docker", true); err != nil {
		t.Fatal(err)
	}
	look(1)
	look(1) // the second waits for the first
	execSQL(t, r.Deps, "UPDATE jobs SET state = 'done'")
	look(2)
	execSQL(t, r.Deps, "UPDATE jobs SET state = 'done'")
	look(2) // both ran today
	execSQL(t, r.Deps, "UPDATE stack_backup_plans SET last_run_at = 0, changed_at = unixepoch()")
	look(2) // a plan changed just now waits for its hour
}

func TestStackPlansNeedTheCloud(t *testing.T) {
	r, _ := newRun(t)
	stack := plainStack(t, r, "web")
	planStack(t, r, stack)
	works := func() bool {
		ok, err := StackBackupWorks(t.Context(), r.Store.Queries, stack.ID)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if err := CloudUnused(t.Context(), r.Store.Queries); err != nil || !works() {
		t.Errorf("a local target: %v", err)
	}
	execSQL(t, r.Deps, "UPDATE backup_targets SET repository = 'gdrive:x'")
	if err := CloudUnused(t.Context(), r.Store.Queries); !errors.Is(err, ErrCloudInUse) || works() {
		t.Errorf("Google Drive: %v", err)
	}
	execSQL(t, r.Deps, "UPDATE stack_backup_plans SET enabled = 0")
	if err := CloudUnused(t.Context(), r.Store.Queries); err != nil {
		t.Errorf("a plan that is off: %v", err)
	}
}
