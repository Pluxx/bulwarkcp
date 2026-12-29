package jobs

import (
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/store/db"
	catalogfiles "bulwarkcp/recipes"
)

// appStackAt is a stack of the catalog whose main image has another tag.
func appStackAt(t *testing.T, r *Run, id, tag string, values map[string]string) db.Stack {
	t.Helper()
	recipe, known, err := recipes.Find(catalogfiles.Files, id)
	if err != nil || !known {
		t.Fatal(known, err)
	}
	in := recipe.Example()
	for name, value := range values {
		in.Values[name] = value
	}
	in.MemoryMB = recipe.Resources.MemoryMB + 100
	project, err := recipe.Render(in)
	if err != nil {
		t.Fatal(err)
	}
	stack := plainStack(t, r, "app")
	env := []ops.Env{{Name: "OWN", Value: "added"}}
	for _, e := range project.Env {
		env = append(env, ops.Env{Name: e.Name, Value: e.Value})
	}
	stack.Recipe, stack.Modules = id, "{}"
	stack.Limits = strings.Replace(stack.Limits, "512", "2148", 1)
	name, _, _ := strings.Cut(recipe.Image, ":")
	stack.Compose = strings.ReplaceAll(project.Compose, recipe.Image, name+":"+tag)
	stack.FieldsEnc, err = r.Box.SealJSON(StackFieldsLabel(stack.Name), project.Values)
	if err == nil {
		stack.EnvEnc, err = r.Box.SealJSON(StackEnvLabel(stack.Name), env)
	}
	if err == nil {
		stack.Ports, err = encodePorts([]StackPort{{Port: 40000, ContainerPort: recipe.Ports[0].Container, Protocol: recipe.Ports[0].Protocol, Open: true, Sources: []string{"203.0.113.0/24"}}})
	}
	if err == nil {
		err = StoreStack(t.Context(), r.Store.Queries, r.Box, stack)
	}
	if err != nil {
		t.Fatal(err)
	}
	return stack
}

var (
	runsWell = containers(ops.Container{Name: "app", State: "running", Status: "Up 5 minutes (healthy)"})
	runsBad  = containers(ops.Container{Name: "app", State: "running", Status: "Up 5 minutes (unhealthy)"})
)

func TestUpgradeKeepsTheSettings(t *testing.T) {
	fastHealth(t)
	r, agent := newRun(t)
	stack := appStackAt(t, r, "factorio", "stable-2.1.1", map[string]string{"server_name": "Mine", "game_password": "secret-password"})
	planStack(t, r, stack)
	agent.on("stack.status", runsWell)
	agent.on("stack.backup", func(map[string]any) (any, error) { return ops.StackBackupOut{Snapshot: newSnapshot}, nil })
	if err := upgradeStack(t.Context(), r, StackUpgradeArgs{StackID: stack.ID, Auto: true}); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, agent, "backup", "apply new and start")
	got := stackOf(t, r, stack.ID)
	recipe, _, _ := recipes.Find(catalogfiles.Files, "factorio")
	if got.State != StackActive || !strings.Contains(got.Compose, recipe.Image) || !strings.Contains(got.Compose, "40000") || !strings.Contains(got.Compose, "mem_limit: 1956m") || !strings.Contains(got.Compose, "Mine") {
		t.Errorf("%s", got.Compose)
	}
	if ports := StackPorts(got.Ports); len(ports) != 1 || ports[0].Port != 40000 || !ports[0].Open || !slices.Equal(ports[0].Sources, []string{"203.0.113.0/24"}) {
		t.Errorf("%+v", ports)
	}
	var env []ops.Env
	if err := r.Box.OpenJSON(StackEnvLabel("app"), got.EnvEnc, &env); err != nil || !slices.Contains(env, ops.Env{Name: "GAME_PASSWORD", Value: "secret-password"}) || !slices.Contains(env, ops.Env{Name: "OWN", Value: "added"}) {
		t.Errorf("the variables changed: %d, %v", len(env), err)
	}
	if err := upgradeStack(t.Context(), r, StackUpgradeArgs{StackID: stack.ID}); err != nil || !strings.Contains(r.Result, "already") {
		t.Errorf("a second time: %q, %v", r.Result, err)
	}
}

func TestFailedUpgrade(t *testing.T) {
	fastHealth(t)
	for name, c := range map[string]struct {
		tag    string
		plan   bool
		auto   bool
		steps  []string
		says   string
		alerts int
	}{
		"goes back with the data":       {"stable-2.1.1", true, true, []string{"backup", "apply new and start", "apply new", "restore c", "start"}, "previous version again", 1},
		"without a backup, by hand":     {"stable-2.1.1", false, false, []string{"apply new and start", "apply new and start"}, "previous version again", 0},
		"without a backup, by itself":   {"stable-2.1.1", false, true, nil, "nothing was updated", 1},
		"a big step waits for a person": {"stable-1.0.0", true, true, nil, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			r, agent := newRun(t)
			stack := appStackAt(t, r, "factorio", c.tag, nil)
			if c.plan {
				planStack(t, r, stack)
			}
			agent.on("stack.status", runsBad)
			agent.on("stack.backup", func(map[string]any) (any, error) { return ops.StackBackupOut{Snapshot: newSnapshot}, nil })
			err := upgradeStack(t.Context(), r, StackUpgradeArgs{StackID: stack.ID, Auto: c.auto})
			if (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
				t.Errorf("%v", err)
			}
			wantSteps(t, agent, c.steps...)
			got := stackOf(t, r, stack.ID)
			if got.Compose != stack.Compose || got.State != StackActive || (got.FailedUpdate != "") != (c.alerts > 0) || len(alertKeys(t, r)) != c.alerts {
				t.Errorf("%s, failed %q, alerts %v", got.State, got.FailedUpdate, alertKeys(t, r))
			}
		})
	}
}

func TestUpgradeRefusesTakenPorts(t *testing.T) {
	r, agent := newRun(t)
	stack := appStackAt(t, r, "factorio", "stable-2.1.1", nil)
	other := plainStack(t, r, "other")
	other.Ports, _ = encodePorts([]StackPort{{Port: 40000, ContainerPort: 1, Protocol: "udp"}})
	if err := StoreStack(t.Context(), r.Store.Queries, r.Box, other); err != nil {
		t.Fatal(err)
	}
	if err := upgradeStack(t.Context(), r, StackUpgradeArgs{StackID: stack.ID}); err == nil || !strings.Contains(err.Error(), "40000/udp") {
		t.Errorf("%v", err)
	}
	wantSteps(t, agent)
}

func TestPlanAppUpdates(t *testing.T) {
	now := time.Now()
	hour := int64(now.Hour())
	for name, c := range map[string]struct {
		tag          string
		plan, on     bool
		failed, busy bool
		jobs, alerts int
		looked       bool
	}{
		"a small step":                  {tag: "stable-2.1.1", plan: true, on: true, jobs: 1, looked: true},
		"switched off":                  {tag: "stable-2.1.1", plan: true},
		"a big step":                    {tag: "stable-1.0.0", plan: true, on: true, alerts: 1, looked: true},
		"no backups":                    {tag: "stable-2.1.1", on: true, alerts: 1, looked: true},
		"it failed before":              {tag: "stable-2.1.1", plan: true, on: true, failed: true, looked: true},
		"another job has the stack":     {tag: "stable-2.1.1", plan: true, on: true, busy: true, jobs: 1},
		"the newest version runs there": {plan: true, on: true, looked: true},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := newRun(t)
			recipe, _, _ := recipes.Find(catalogfiles.Files, "factorio")
			if c.tag == "" {
				_, c.tag, _ = strings.Cut(recipe.Image, ":")
			}
			stack := appStackAt(t, r, "factorio", c.tag, nil)
			if err := features.Set(t.Context(), r.Store, "docker", true); err != nil {
				t.Fatal(err)
			}
			if c.plan {
				noteSnapshot(t, r, stack, planStack(t, r, stack), oldSnapshot)
				execSQL(t, r.Deps, "UPDATE stack_backup_plans SET last_ok_at = unixepoch(), last_run_at = unixepoch()")
			}
			execSQL(t, r.Deps, "UPDATE stacks SET auto_update = ?, auto_update_hour = ?, auto_update_at = 1", c.on, hour)
			if c.failed {
				_, update, err := newerApp(stack)
				if err != nil {
					t.Fatal(err)
				}
				execSQL(t, r.Deps, "UPDATE stacks SET failed_update = ?", update.Images)
			}
			if c.busy {
				enqueued(t, r, Spec{Kind: stackBackup, StackID: &stack.ID, Args: struct{}{}})
			}
			for range 2 { // the second look finds nothing new
				if err := planAppUpdates(t.Context(), r.Deps, now); err != nil {
					t.Fatal(err)
				}
			}
			got := stackOf(t, r, stack.ID)
			if jobCount(t, r) != c.jobs || len(alertKeys(t, r)) != c.alerts || (got.AutoUpdateAt != 1) != c.looked {
				t.Errorf("%d jobs, alerts %v, looked at %d", jobCount(t, r), alertKeys(t, r), got.AutoUpdateAt)
			}
		})
	}
}

func TestLoadSavegame(t *testing.T) {
	fastHealth(t)
	for name, c := range map[string]struct {
		load   func(map[string]any) (any, error)
		status func(map[string]any) (any, error)
		ends   []bool // keep
		says   string
	}{
		"it runs":            {nil, runsWell, []bool{true}, ""},
		"it doesn't":         {nil, runsBad, []bool{false}, "world from before"},
		"not a good archive": {fails("This is not a ZIP file"), runsWell, []bool{false}, "not a ZIP file"},
	} {
		t.Run(name, func(t *testing.T) {
			r, agent := newRun(t)
			stack := appStackAt(t, r, "terraria", "vanilla-1.4.6.2", map[string]string{"world": "Mine"})
			planStack(t, r, stack)
			agent.on("stack.status", c.status)
			agent.on("stack.backup", func(map[string]any) (any, error) { return ops.StackBackupOut{Snapshot: newSnapshot}, nil })
			agent.on("stack.save_load", func(in map[string]any) (any, error) {
				if in["path"] != "Mine.wld" || in["volume"] != "worlds" {
					t.Errorf("%v", in)
				}
				if c.load != nil {
					return c.load(in)
				}
				return struct{}{}, nil
			})
			var ends []bool
			agent.on("stack.save_end", func(in map[string]any) (any, error) {
				ends = append(ends, in["keep"] == true)
				return struct{}{}, nil
			})
			err := loadSavegame(t.Context(), r, StackArgs{StackID: stack.ID})
			if (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
				t.Errorf("%v", err)
			}
			if got := stackOf(t, r, stack.ID); got.State != StackActive || !slices.Equal(ends, c.ends) {
				t.Errorf("%s, %v", got.State, ends)
			}
			wantSteps(t, agent, "backup")
		})
	}
}
