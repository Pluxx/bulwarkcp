package jobs

import (
	"errors"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func TestPlannedRestartTimes(t *testing.T) {
	monday := time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)
	plan := db.StackRestart{Days: 1 << time.Monday, Minute: 5} // 00:05
	for _, c := range []struct {
		from, to time.Time
		want     bool
	}{
		{monday, monday.Add(10 * time.Minute), true},
		{monday.Add(-10 * time.Minute), monday.Add(10 * time.Minute), true}, // across midnight
		{monday.Add(10 * time.Minute), monday.Add(20 * time.Minute), false},
		{monday.AddDate(0, 0, 1), monday.AddDate(0, 0, 1).Add(time.Hour), false},
	} {
		if _, ok := plannedRestart(plan, c.from, c.to); ok != c.want {
			t.Errorf("%v to %v: %v", c.from, c.to, ok)
		}
	}
}

func TestPlannedRestart(t *testing.T) {
	r, agent := newRun(t)
	stack := plainStack(t, r, "game")
	execSQL(t, r.Deps, "UPDATE stacks SET recipe = 'minecraft-java' WHERE id = ?", stack.ID)
	if err := features.Set(t.Context(), r.Store, "docker", true); err != nil {
		t.Fatal(err)
	}
	agent.on("system.info", func(map[string]any) (any, error) { return ops.SystemInfoOut{}, nil })
	var said []string
	agent.on("stack.exec", func(in map[string]any) (any, error) {
		said = append(said, in["input"].(string))
		return nil, errors.New("not yet up")
	})
	day := time.Date(2026, 3, 2, 4, 0, 0, 0, time.UTC)
	err := r.Store.SetStackRestart(t.Context(), db.SetStackRestartParams{
		StackID: stack.ID, Enabled: 1, Days: 127, Minute: 4 * 60, Warn: 1, Message: "Restart in {minutes} min", DoneAt: day.Add(-time.Hour).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	at := func(offset time.Duration) int {
		t.Helper()
		if err := planStackRestarts(t.Context(), r.Deps, day.Add(offset)); err != nil {
			t.Fatal(err)
		}
		queued, err := r.Store.CountStackJobs(t.Context(), &stack.ID)
		if err != nil {
			t.Fatal(err)
		}
		return int(queued)
	}
	for _, offset := range []time.Duration{-20, -15, -14, -5, -4, -1, 0} {
		want := 0
		if offset == 0 {
			want = 1
		}
		if queued := at(offset * time.Minute); queued != want {
			t.Errorf("%d min: %d jobs", offset, queued)
		}
	}
	if want := []string{"say Restart in 15 min", "say Restart in 5 min", "say Restart in 1 min"}; len(said) != 3 || said[0] != want[0] || said[1] != want[1] || said[2] != want[2] {
		t.Errorf("warnings: %q", said)
	}
	execSQL(t, r.Deps, "DELETE FROM jobs")
	if at(time.Minute) != 0 {
		t.Error("restarted twice")
	}
	if at(24*time.Hour+31*time.Minute) != 0 {
		t.Error("made up for a restart that was missed long ago")
	}
	// Behind another job of the stack it waits for its turn.
	if _, err := Enqueue(t.Context(), r.Store.Queries, r.Box, StackCleanSpec(stack)); err != nil {
		t.Fatal(err)
	}
	if at(48*time.Hour) != 2 || at(48*time.Hour+time.Minute) != 2 {
		t.Error("not queued once behind the other job")
	}
	execSQL(t, r.Deps, "DELETE FROM jobs")
	if err := SetStackState(t.Context(), r.Deps, stack.ID, StackStopped, ""); err != nil {
		t.Fatal(err)
	}
	if at(72*time.Hour) != 0 {
		t.Error("queued for a stopped stack")
	}
}

func TestRestartLeavesStoppedStacksAlone(t *testing.T) {
	r, agent := newRun(t)
	stack := plainStack(t, r, "web")
	now := time.Now()
	plan := db.SetStackRestartParams{StackID: stack.ID, Enabled: 1, Days: 127}
	planFor := func(at time.Time) int64 {
		t.Helper()
		plan.Minute = int64(at.Hour()*60 + at.Minute())
		if err := r.Store.SetStackRestart(t.Context(), plan); err != nil {
			t.Fatal(err)
		}
		return at.Truncate(time.Minute).Unix()
	}
	for state, late := range map[string]time.Duration{StackStopped: 0, StackFailed: 0, StackActive: time.Hour} {
		if err := SetStackState(t.Context(), r.Deps, stack.ID, state, ""); err != nil {
			t.Fatal(err)
		}
		if err := restartStack(t.Context(), r, StackRestartArgs{StackID: stack.ID, At: planFor(now.Add(-late))}); err != nil {
			t.Fatal(err)
		}
	}
	if len(agent.calls) > 0 {
		t.Errorf("touched: %q", agent.steps())
	}
	if err := SetStackState(t.Context(), r.Deps, stack.ID, StackActive, ""); err != nil {
		t.Fatal(err)
	}
	agent.on("stack.control", func(map[string]any) (any, error) { return ops.StackControlOut{}, nil })
	at := planFor(now)
	planFor(now.Add(-5 * time.Minute))
	if err := restartStack(t.Context(), r, StackRestartArgs{StackID: stack.ID, At: at}); err != nil || len(agent.calls) > 0 {
		t.Errorf("restarted at a time that is no longer planned: %v", err)
	}
	if err := restartStack(t.Context(), r, StackRestartArgs{StackID: stack.ID, At: planFor(now)}); err != nil {
		t.Fatal(err)
	}
	wantSteps(t, agent, "restart")
	if saved, err := r.Store.GetStackRestart(t.Context(), stack.ID); err != nil || saved.DoneAt < now.Unix() {
		t.Errorf("an earlier planned time could still come after this start: %+v %v", saved, err)
	}
}

func TestStackSizesOncePerDay(t *testing.T) {
	r, agent := newRun(t)
	stack := plainStack(t, r, "web")
	agent.on("stack.disk", func(map[string]any) (any, error) { return ops.StackDiskOut{Volumes: 1, Images: 2, Project: 3}, nil })
	agent.on("stack.clean", func(map[string]any) (any, error) { return ops.StackCleanOut{Freed: 5 << 20}, nil })
	for range 2 {
		if err := measureStacks(t.Context(), r, StackSizesArgs{}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.Store.GetStackDisk(t.Context(), stack.ID)
	if err != nil || got.Images != 2 || len(agent.calls) != 1 {
		t.Errorf("%+v %v, %d calls", got, err, len(agent.calls))
	}
	if err := cleanStack(t.Context(), r, StackArgs{StackID: stack.ID}); err != nil || r.Result != "Freed 5 MB" || len(agent.calls) != 3 {
		t.Errorf("%q %v, %d calls", r.Result, err, len(agent.calls))
	}
}
