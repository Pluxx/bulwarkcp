package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"bulwarkcp/internal/hostprobe"
)

func TestProbe(t *testing.T) {
	d := newDeps(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	diskError, meanwhile := error(nil), func() {}
	p := prober{
		disk: func(context.Context, string) (hostprobe.Disk, error) {
			meanwhile()
			return hostprobe.Disk{ReadMS: 1}, diskError
		},
		network: func(context.Context) (hostprobe.Network, error) {
			return hostprobe.Network{LatencyMS: 5}, nil
		},
	}
	tick := func(want int) []ProbeResult {
		t.Helper()
		due, err := p.due(t.Context(), d, now)
		if err == nil && due {
			err = p.run(t.Context(), d, now)
		}
		_, results, loadErr := LoadProbe(t.Context(), d.Store.Queries)
		if err = errors.Join(err, loadErr); err != nil {
			t.Fatal(err)
		}
		if len(results) != want {
			t.Fatalf("%d results at %s, want %d", len(results), now, want)
		}
		return results
	}
	start := func(plan ProbePlan) {
		t.Helper()
		if err := StartProbe(t.Context(), d.Store.Queries, plan, now); err != nil {
			t.Fatal(err)
		}
	}
	tick(0)
	start(ProbePlan{EveryHours: 6, Days: 1, Disk: true})
	if first := tick(1)[0]; first.Disk == nil || first.Network != nil {
		t.Fatalf("%+v", first)
	}
	now = now.Add(time.Hour)
	tick(1)
	diskError = hostprobe.ErrSpace
	now = now.Add(12 * time.Hour) // off for two rounds: one is made up for, the rhythm stays
	if got := tick(2)[1]; got.DiskProblem != "space" || got.Disk != nil {
		t.Fatalf("%+v", got)
	}
	plan, _, _ := LoadProbe(t.Context(), d.Store.Queries)
	if plan.NextAt != plan.StartedAt+18*3600 {
		t.Fatalf("next %d", plan.NextAt-plan.StartedAt)
	}
	now = now.Add(6 * time.Hour)
	tick(3)
	now = now.Add(48 * time.Hour)
	tick(3)
	if plan, _, _ = LoadProbe(t.Context(), d.Store.Queries); plan.NextAt != 0 {
		t.Fatal("the series doesn't end")
	}

	// Stopped or started anew while it measures: that result belongs to nothing.
	diskError = nil
	start(ProbePlan{EveryHours: 1, Days: 1, Disk: true, Network: true})
	meanwhile = func() {
		if err := StopProbe(t.Context(), d.Store.Queries, now); err != nil {
			t.Error(err)
		}
	}
	tick(0)
	meanwhile = func() {}
	start(ProbePlan{EveryHours: 1, Days: 1, Disk: true, Network: true})
	if one := tick(1)[0]; one.Disk == nil || one.Network == nil {
		t.Fatalf("%+v", one)
	}
	if err := StopProbe(t.Context(), d.Store.Queries, now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(3 * time.Hour)
	tick(1)

	start(ProbePlan{EveryHours: 1, Days: 1, Disk: true})
	now = now.Add(72 * time.Hour) // off until after the end
	tick(0)

	start(ProbePlan{EveryHours: 1, Days: 1, Disk: true})
	if _, err := Enqueue(t.Context(), d.Store.Queries, d.Box, Spec{Kind: "backup.run", Title: "Back up"}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, d, "UPDATE jobs SET state = 'running'")
	tick(0)
	execSQL(t, d, "UPDATE jobs SET state = 'done'")
	tick(1)
}
