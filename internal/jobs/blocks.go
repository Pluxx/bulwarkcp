package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/history"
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
	Undoes int64  `json:"undoes,omitempty"` // a change in the history
	// Expected are the blocks that the change was made for, if it must not overwrite others.
	Expected *Blocks `json:"expected,omitempty"`
	Refresh  bool    `json:"refresh,omitempty"`
}

// BlocksSpec carries the address of the person, so that nobody locks themselves out.
func BlocksSpec(b Blocks, caller string) Spec {
	return Spec{Kind: "firewall.block", Title: "Block countries and networks", Lock: "firewall.block", Args: blocksArgs{Blocks: b, Caller: caller}}
}

// ActiveBlocks are those that were loaded last.
func ActiveBlocks(ctx context.Context, s *store.Store) (b Blocks, err error) {
	v, err := s.Setting(ctx, settingBlocks)
	if err != nil || v == "" {
		return b, err
	}
	return b, json.Unmarshal([]byte(v), &b)
}

func storeBlocks(ctx context.Context, d *Deps, b Blocks) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return d.Store.Tx(ctx, func(q *db.Queries) error {
		return ChangeFirewall(ctx, q, d.Box, func() error {
			return q.SetSetting(ctx, db.SetSettingParams{Key: settingBlocks, Value: string(raw)})
		})
	})
}

// UndoBlocksSpec brings back earlier blocks, unless somebody changes the present ones first.
func UndoBlocksSpec(b, now Blocks, caller string, revision int64) Spec {
	spec := BlocksSpec(b, caller)
	spec.Args = blocksArgs{Blocks: b, Caller: caller, Undoes: revision, Expected: &now}
	return spec
}

func (b Blocks) same(o Blocks) bool {
	return slices.Equal(b.Countries, o.Countries) && slices.Equal(b.Networks, o.Networks) && slices.Equal(b.Allow, o.Allow) && b.Web == o.Web
}

func applyBlocks(ctx context.Context, r *Run, a blocksArgs) error {
	if a.Undoes != 0 { // the history refuses this as well, but only once the agent has loaded them
		if past, err := r.Store.GetRevision(ctx, a.Undoes); err != nil || past.UndoneBy != 0 {
			return errors.Join(errors.New("nothing was changed: that change was already undone or is too old"), err)
		}
	}
	if a.Expected != nil {
		now, err := ActiveBlocks(ctx, r.Store)
		if err != nil {
			return err
		}
		if !now.same(*a.Expected) {
			if a.Refresh { // new ones came in while this waited, with networks of today
				return nil
			}
			return errors.New("nothing was changed: the blocked countries and networks are different ones by now")
		}
	}
	res, err := r.Agent.FirewallBlock(ctx, ops.FirewallBlockIn{Countries: a.Countries, Networks: a.Networks, Allow: a.Allow, Web: a.Web, Caller: a.Caller})
	if err != nil && (ctx.Err() != nil || ops.ErrorCode(err) == "") { // the agent may have gone on to the end without anybody listening
		switch clean := context.WithoutCancel(ctx); {
		case !a.Refresh:
			return errors.Join(err, reloadBlocks(clean, r.Deps, time.Time{}))
		case ctx.Err() == nil: // it was to bring them back itself; an agent that doesn't answer must not get a flood of jobs
			return errors.Join(err, reloadBlocks(clean, r.Deps, time.Now().Add(blocksPause)))
		}
		return err
	}
	if err != nil {
		return err
	}
	a.Ranges, a.AppliedAt = res.Ranges, time.Now().Unix()
	r.Result = fmt.Sprintf("%d networks blocked", res.Ranges)
	ctx = context.WithoutCancel(ctx)
	return errors.Join(storeBlocks(history.Undo(ctx, a.Undoes), r.Deps, a.Blocks),
		events.Publish(ctx, r.Store, events.Event{Type: "firewall", AdminOnly: true, Data: map[string]any{}}))
}

const blocksPause = 10 * time.Minute

// reloadBlocks brings the server back to what the panel shows, by a job of its own: loading the networks of countries takes a while.
func reloadBlocks(ctx context.Context, d *Deps, after time.Time) error {
	b, err := ActiveBlocks(ctx, d.Store)
	if err != nil {
		return err
	}
	spec := BlocksSpec(b, "")
	spec.Actor, spec.After = "system", after
	spec.Args = blocksArgs{Blocks: b, Expected: &b, Refresh: true}
	return enqueueAndWake(ctx, d, spec)
}

// refreshBlocks loads the networks of the chosen countries again when they are a week old.
func refreshBlocks(ctx context.Context, d *Deps) error {
	b, err := ActiveBlocks(ctx, d.Store)
	if err != nil || len(b.Countries) == 0 || time.Since(time.Unix(b.AppliedAt, 0)) < blocksMaxAge {
		return err
	}
	spec := BlocksSpec(b, "")
	spec.Title, spec.Actor = "Refresh the networks of blocked countries", "system"
	spec.Args = blocksArgs{Blocks: b, Expected: &b, Refresh: true}
	return enqueueAndWake(ctx, d, spec)
}

func init() {
	Handle("firewall.block", applyBlocks)
	Every("blocked countries", 6*time.Hour, refreshBlocks)
}
