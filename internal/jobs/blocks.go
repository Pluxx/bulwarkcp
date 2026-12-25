package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	settingBlocks = "firewall_blocks"
	// Networks change hands slowly, and the list is big.
	blocksMaxAge = 7 * 24 * time.Hour
)

// Blocks is what the firewall refuses besides its rules.
type Blocks struct {
	Countries []string `json:"countries"`
	Networks  []string `json:"networks"`
	Allow     []string `json:"allow"`
	Web       bool     `json:"web"` // websites, too
	Ranges    int      `json:"ranges"`
	AppliedAt int64    `json:"applied_at"`
}

type blocksArgs struct {
	Blocks
	Caller string `json:"caller,omitempty"`
}

// BlocksSpec carries the address of the person, so that nobody locks themselves out.
func BlocksSpec(b Blocks, caller string) Spec {
	return Spec{Kind: "firewall.block", Title: "Block countries and networks", Lock: "firewall.block", Args: blocksArgs{b, caller}}
}

// ActiveBlocks are those that were loaded last.
func ActiveBlocks(ctx context.Context, s *store.Store) (b Blocks, err error) {
	v, err := s.Setting(ctx, settingBlocks)
	if err != nil || v == "" {
		return b, err
	}
	return b, json.Unmarshal([]byte(v), &b)
}

func storeBlocks(ctx context.Context, s *store.Store, b Blocks) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, db.SetSettingParams{Key: settingBlocks, Value: string(raw)})
}

func applyBlocks(ctx context.Context, r *Run, a blocksArgs) error {
	res, err := r.Agent.FirewallBlock(ctx, ops.FirewallBlockIn{Countries: a.Countries, Networks: a.Networks, Allow: a.Allow, Web: a.Web, Caller: a.Caller})
	if err != nil {
		return err
	}
	a.Ranges, a.AppliedAt = res.Ranges, time.Now().Unix()
	r.Result = fmt.Sprintf("%d networks blocked", res.Ranges)
	ctx = context.WithoutCancel(ctx)
	return errors.Join(storeBlocks(ctx, r.Store, a.Blocks),
		events.Publish(ctx, r.Store, events.Event{Type: "firewall", Data: map[string]any{}}))
}

// refreshBlocks loads the networks of the chosen countries again when they are a week old.
func refreshBlocks(ctx context.Context, d *Deps) error {
	b, err := ActiveBlocks(ctx, d.Store)
	if err != nil || len(b.Countries) == 0 || time.Since(time.Unix(b.AppliedAt, 0)) < blocksMaxAge {
		return err
	}
	spec := BlocksSpec(b, "")
	spec.Title, spec.Actor = "Refresh the networks of blocked countries", "system"
	return enqueueAndWake(ctx, d, spec)
}

func init() {
	Handle("firewall.block", applyBlocks)
	Every("blocked countries", 6*time.Hour, refreshBlocks)
}
