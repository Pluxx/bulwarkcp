package jobs

import (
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
