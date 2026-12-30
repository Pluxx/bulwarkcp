package jobs

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

func TestBlocks(t *testing.T) {
	r, agent := newRun(t)
	var last map[string]any
	agent.on("firewall.block", func(in map[string]any) (any, error) {
		if last = in; in["caller"] == "203.0.113.7" {
			return nil, proto.Errorf("locks_out", "your own address")
		}
		return ops.FirewallBlockOut{Ranges: 7}, nil
	})
	b := Blocks{Countries: []string{"RU"}}
	if err := applyBlocks(t.Context(), r, blocksArgs{Blocks: b, Caller: "203.0.113.7"}); err == nil {
		t.Fatal("a lock-out was not reported")
	}
	if active, err := ActiveBlocks(t.Context(), r.Store); err != nil || len(active.Countries) != 0 {
		t.Fatalf("a refused change was stored: %+v, %v", active, err)
	}
	if err := applyBlocks(t.Context(), r, blocksArgs{Blocks: b, Caller: ""}); err != nil {
		t.Fatal(err)
	}
	active, err := ActiveBlocks(t.Context(), r.Store)
	if err != nil || active.Ranges != 7 || !slices.Equal(active.Countries, b.Countries) || last["countries"] == nil {
		t.Fatalf("%+v, %v", active, err)
	}

	queued := func() (n int) {
		if err := refreshBlocks(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
		if err := r.Store.DB.QueryRow(`SELECT count(*) FROM jobs WHERE kind = 'firewall.block'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := queued(); n != 0 {
		t.Fatal("a fresh list was loaded again")
	}
	active.AppliedAt = time.Now().Add(-8 * 24 * time.Hour).Unix()
	if err := storeBlocks(t.Context(), r.Deps, active); err != nil {
		t.Fatal(err)
	}
	if n := queued(); n != 1 {
		t.Fatalf("%d jobs for an old list", n)
	}
	// It must not bring back the old ones when somebody changes them meanwhile.
	newer := active
	newer.Networks = []string{"198.51.100.0/24"}
	if err := storeBlocks(t.Context(), r.Deps, newer); err != nil {
		t.Fatal(err)
	}
	last = nil
	if err := applyBlocks(t.Context(), r, blocksArgs{Blocks: active, Expected: &active, Refresh: true}); err != nil || last != nil {
		t.Fatalf("the refresh undid a change: %v %v", last, err)
	}
}

// The agent goes on to the end when a change is canceled, so the server has to be brought back to what the panel shows.
func TestCanceledBlocksAreTakenBack(t *testing.T) {
	r, agent := newRun(t)
	before := Blocks{Networks: []string{"198.51.100.0/24"}}
	if err := storeBlocks(t.Context(), r.Deps, before); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	agent.on("firewall.block", func(map[string]any) (any, error) {
		cancel()
		return nil, errors.New("canceled")
	})
	if err := applyBlocks(ctx, r, blocksArgs{Blocks: Blocks{Networks: []string{"203.0.113.0/24"}}}); err == nil {
		t.Fatal("no error")
	}
	back := func(want int) {
		t.Helper()
		jobs := jobsIn(t, r.Deps, "queued")
		if len(jobs) != want {
			t.Fatalf("%d jobs", len(jobs))
		}
		var a blocksArgs
		if err := r.Box.OpenJSON(argsLabel, jobs[0].ArgsEnc, &a); err != nil || !a.same(before) || !a.Refresh {
			t.Errorf("%+v %v", a, err)
		}
	}
	back(1)
	execSQL(t, r.Deps, "UPDATE jobs SET state = 'running'") // and then the worker is killed
	if err := pickUpInterrupted(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	back(1)
	// That one fails as well: it waits before the next try, and whoever cancels it ends the chain.
	again := blocksArgs{Blocks: before, Expected: &before, Refresh: true}
	if err := applyBlocks(ctx, r, again); err == nil {
		t.Fatal("no error")
	}
	back(1)
	r.Agent = &ops.Client{Socket: filepath.Join(t.TempDir(), "nobody")} // an agent that is down
	if err := applyBlocks(t.Context(), r, again); err == nil {
		t.Fatal("no error")
	}
	back(2)
	waiting := 0
	for _, j := range jobsIn(t, r.Deps, "queued") {
		if j.RunAfter > time.Now().Unix() {
			waiting++
		}
	}
	if waiting != 1 {
		t.Errorf("%d jobs wait before they try again", waiting)
	}
}
