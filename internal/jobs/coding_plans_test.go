package jobs

import (
	"context"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func TestCodingPlans(t *testing.T) {
	r, agent := newRun(t)
	ctx := t.Context()
	if err := features.Set(ctx, r.Store, codingFeature, true); err != nil {
		t.Fatal(err)
	}
	w, err := r.Store.CreateWorkspace(ctx, db.CreateWorkspaceParams{Name: "demo", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store.SetWorkspaceState(ctx, db.SetWorkspaceStateParams{State: WorkspaceReady, ID: w.ID}); err != nil {
		t.Fatal(err)
	}
	c, err := r.Store.CreateConsole(ctx, db.CreateConsoleParams{WorkspaceID: w.ID, Tool: "pi", Folder: "shop", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	now := clock.Now()
	at := now.Truncate(time.Minute)
	plan := db.SetCodingPlanParams{ConsoleID: c.ID, Enabled: 1, Days: 127, Minute: int64(at.Hour()*60 + at.Minute()), Task: "Update the packages", LimitMinutes: 30, DoneAt: now.Add(-time.Hour).Unix()}
	if err := r.Store.SetCodingPlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	queued := func() (n int) {
		if err := r.Store.DB.QueryRow("SELECT count(*) FROM jobs WHERE kind = ?", codingRun).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for range 2 {
		if err := runCodingPlans(ctx, r.Deps, now); err != nil {
			t.Fatal(err)
		}
	}
	if queued() != 1 {
		t.Fatalf("%d jobs for one planned time", queued())
	}

	awake := false
	calls := map[string]int{}
	agent.on("coding.console_start", func(in map[string]any) (any, error) {
		if awake {
			return ops.CodingConsoleStartOut{}, nil
		}
		calls["start"]++
		if in["task"] != plan.Task || in["resume"] == true {
			t.Errorf("started with %v", in)
		}
		return ops.CodingConsoleStartOut{Started: true}, nil
	})
	agent.on("coding.console_stop", func(map[string]any) (any, error) { calls["stop"]++; return struct{}{}, nil })
	run := func(at time.Time) {
		t.Helper()
		if err := startCodingRun(ctx, r, CodingRunArgs{ConsoleID: c.ID, At: at.Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	run(at.Add(-24 * time.Hour)) // long over
	run(at.Add(-time.Minute))    // the plan has another time by now
	awake = true
	run(at) // somebody works there
	if saved, err := r.Store.GetCodingPlan(ctx, c.ID); err != nil || len(calls) != 0 || saved.StopAt != 0 {
		t.Fatal(calls, saved, err)
	}
	// The limit of an earlier run stays, also if the plan has another time by now.
	agent.on("coding.status", func(map[string]any) (any, error) {
		return ops.CodingStatusOut{Consoles: []ops.CodingConsole{{ID: c.ID}}}, nil
	})
	if err := r.Store.SetCodingPlanStop(ctx, db.SetCodingPlanStopParams{StopAt: 77, ConsoleID: c.ID}); err != nil {
		t.Fatal(err)
	}
	run(at)
	if saved, err := r.Store.GetCodingPlan(ctx, c.ID); err != nil || saved.StopAt != 77 {
		t.Fatal(saved, err)
	}
	agent.on("coding.status", func(map[string]any) (any, error) { return ops.CodingStatusOut{}, nil })
	awake = false
	card, err := r.Store.CreateCard(ctx, db.CreateCardParams{WorkspaceID: w.ID, Title: "x", Tool: "codex", Folder: "shop/theme", CreatedAt: 1})
	if err == nil {
		_, err = r.Store.StartCard(ctx, db.StartCardParams{ConsoleID: 99, StartedAt: 1, ID: card.ID, Version: 1})
	}
	if err == nil {
		err = r.Store.SetBoard(ctx, db.SetBoardParams{Board: 1, ID: w.ID})
	}
	if err != nil {
		t.Fatal(err)
	}
	run(at) // a card has the folder
	if calls["start"] != 0 {
		t.Fatal("started in the folder of a card")
	}
	if err := r.Store.SetBoard(ctx, db.SetBoardParams{ID: w.ID}); err != nil { // nobody could see what is in the way
		t.Fatal(err)
	}
	// A refusal leaves no end behind. Without an answer it may run, so it keeps one.
	works := agent.reply["coding.console_start"]
	stopAfter := func(ctx context.Context, answer func(map[string]any) (any, error)) int64 {
		t.Helper()
		agent.on("coding.console_start", answer)
		if err := startCodingRun(ctx, r, CodingRunArgs{ConsoleID: c.ID, At: at.Unix()}); err == nil {
			t.Error("no error")
		}
		saved, err := r.Store.GetCodingPlan(t.Context(), c.ID)
		if err != nil {
			t.Fatal(err)
		}
		return saved.StopAt
	}
	if stop := stopAfter(ctx, func(map[string]any) (any, error) { return nil, proto.Errorf("conflict", "no memory") }); stop != 0 {
		t.Error("refused, and it has an end:", stop)
	}
	gone, cancel := context.WithCancel(ctx)
	if stop := stopAfter(gone, func(map[string]any) (any, error) {
		cancel()
		time.Sleep(50 * time.Millisecond)
		return ops.CodingConsoleStartOut{Started: true}, nil
	}); stop == 0 {
		t.Error("it may run without an end")
	}
	agent.on("coding.console_start", works)
	run(at)
	saved, err := r.Store.GetCodingPlan(ctx, c.ID)
	if err != nil || calls["start"] != 1 || saved.StopAt < now.Add(29*time.Minute).Unix() {
		t.Fatal(calls, saved, err)
	}
	// The end also comes when the agents were switched off.
	if err := features.Set(ctx, r.Store, codingFeature, false); err != nil {
		t.Fatal(err)
	}
	for _, later := range []time.Duration{10 * time.Minute, 40 * time.Minute, 50 * time.Minute} {
		if err := runCodingPlans(ctx, r.Deps, now.Add(later)); err != nil {
			t.Fatal(err)
		}
	}
	if calls["stop"] != 1 {
		t.Errorf("stopped %d times", calls["stop"])
	}
}
