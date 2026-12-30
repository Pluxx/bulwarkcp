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
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// A firewall rule for the port of SSH says who may reach it, see SSHSources. When SSH moves, such a rule moves along: otherwise the next
// load of the rules would open the new port to everyone.

type SSHMove struct {
	From int `json:"from"`
	To   int `json:"to"`
}

const settingSSHMove = "ssh_move" // until the change is confirmed

// PlanSSHMove: a change that replaces a waiting one starts from the confirmed port. Ask KeepsSources before it is made.
func PlanSSHMove(ctx context.Context, s *store.Store, now, next int, waiting bool) (SSHMove, error) {
	move := SSHMove{From: now, To: next}
	if waiting {
		planned, err := plannedSSHMove(ctx, s.Queries)
		if err != nil {
			return move, err
		}
		if planned != nil {
			move.From = planned.From
		}
	}
	return move, nil
}

// RememberSSHMove is for a change that is in force, so that the rules can follow when somebody confirms it.
func RememberSSHMove(ctx context.Context, s *store.Store, move SSHMove) error {
	value, err := json.Marshal(move)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, db.SetSettingParams{Key: settingSSHMove, Value: string(value)})
}

func plannedSSHMove(ctx context.Context, q *db.Queries) (*SSHMove, error) {
	value, err := readSetting(ctx, q, settingSSHMove)
	if err != nil || value == "" {
		return nil, err
	}
	move := new(SSHMove)
	return move, json.Unmarshal([]byte(value), move)
}

// SettleSSHMove lets the rules follow once somebody has confirmed the change. A second call finds no plan and does nothing.
func SettleSSHMove(ctx context.Context, s *store.Store, agent *ops.Client, box *secrets.Box) error {
	move, err := plannedSSHMove(ctx, s.Queries)
	if err != nil || move == nil {
		return err
	}
	if move.From == move.To {
		return forgetSSHMove(ctx, s.Queries)
	}
	now, err := agent.SSHShow(ctx, ops.SSHShowIn{})
	if err != nil {
		return fmt.Errorf("find out if SSH has moved: %w", err)
	}
	switch {
	case now.PendingUntil > 0: // the rules for the old port count as long as it is open
		return nil
	case now.Port == move.From:
		return forgetSSHMove(ctx, s.Queries)
	case now.Port != move.To: // somebody else has moved it; the plan stays in case it comes back
		return nil
	}
	return moveSSHRules(ctx, s, box)
}

func forgetSSHMove(ctx context.Context, q *db.Queries) error {
	return q.SetSetting(ctx, db.SetSettingParams{Key: settingSSHMove})
}

// FollowSSHMove also loads the rules again: the old port stays open until then. After an error, the page of the firewall offers the same.
func FollowSSHMove(ctx context.Context, s *store.Store, agent *ops.Client, box *secrets.Box) error {
	if err := SettleSSHMove(ctx, s, agent, box); err != nil {
		return err
	}
	kept, err := KeptRules(ctx, s)
	if err != nil || kept == nil || !kept.Outdated {
		return err
	}
	if pending, err := PendingRules(ctx, s); err != nil || pending != nil { // a job is loading rules and will confirm them
		return err
	}
	if err := loadKeptRules(ctx, s, agent, box); err != nil {
		return fmt.Errorf("close the previous SSH port in the firewall: %w", err)
	}
	return nil
}

// SSHMoveWaits reports a change of the port that nobody has confirmed yet. Rules that are loaded now could lock people out after it.
func SSHMoveWaits(ctx context.Context, s *store.Store, agent *ops.Client) (bool, error) {
	move, err := plannedSSHMove(ctx, s.Queries)
	if err != nil || move == nil || move.From == move.To {
		return false, err
	}
	now, err := agent.SSHShow(ctx, ops.SSHShowIn{})
	return now.PendingUntil > time.Now().Unix(), err
}

// KeepsSources reports whether the same addresses reach SSH before and after: with the rules that people see, and with those in force.
func (m SSHMove) KeepsSources(ctx context.Context, s *store.Store) (bool, error) {
	if m.From == m.To {
		return true, nil
	}
	wanted, err := WantedRules(ctx, s.Queries)
	if err != nil {
		return false, err
	}
	kept, err := KeptRules(ctx, s)
	if err != nil {
		return false, err
	}
	return m.keepsSources(wanted) && (kept == nil || m.keepsSources(kept.Rules)), nil
}

func (m SSHMove) keepsSources(rules []db.FirewallRule) bool {
	return slices.Equal(SSHSources(rules, []int{m.From}), SSHSources(movedRules(rules, m), []int{m.To}))
}

func movedRules(rules []db.FirewallRule, move SSHMove) []db.FirewallRule {
	out := make([]db.FirewallRule, len(rules))
	for i, r := range rules {
		if move.has(r) {
			r.Port, r.PortEnd = int64(move.To), 0
		}
		out[i] = r
	}
	return out
}

func (m SSHMove) has(r db.FirewallRule) bool {
	return r.StackID == nil && r.Protocol == "tcp" && r.Port == int64(m.From) && r.PortEnd <= r.Port
}

// moveSSHRules changes the rules that people see, those that are kept, and those that wait for a confirmation themselves.
func moveSSHRules(ctx context.Context, s *store.Store, box *secrets.Box) error {
	changed := false
	err := s.Tx(ctx, func(q *db.Queries) error {
		move, err := plannedSSHMove(ctx, q)
		if err != nil || move == nil {
			return err
		}
		if err := forgetSSHMove(ctx, q); err != nil {
			return err
		}
		if err := ChangeFirewall(ctx, q, box, func() error { changed, err = move.apply(ctx, q); return err }); err != nil {
			return err
		}
		return errors.Join(move.applyLoaded(ctx, q, settingFirewallKept), move.applyLoaded(ctx, q, settingFirewallPending))
	})
	if err != nil {
		return fmt.Errorf("let the firewall rules for SSH follow to its new port: %w", err)
	}
	if !changed {
		return nil
	}
	return events.Publish(ctx, s, events.Event{Type: "firewall", AdminOnly: true, Data: map[string]any{}})
}

func (m SSHMove) applyLoaded(ctx context.Context, q *db.Queries, key string) error {
	l, err := loadedRules(ctx, q, key)
	if err != nil || l == nil || !slices.ContainsFunc(l.Rules, m.has) {
		return err
	}
	l.Rules, l.Outdated = movedRules(l.Rules, m), true
	return setLoadedRules(ctx, q, key, l)
}

func (m SSHMove) apply(ctx context.Context, q *db.Queries) (changed bool, err error) {
	rows, err := q.ListFirewallRules(ctx)
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		r := row.FirewallRule
		if !m.has(r) {
			continue
		}
		changed = true
		if err := q.UpdateFirewallRule(ctx, db.UpdateFirewallRuleParams{
			ID: r.ID, Port: int64(m.To), Protocol: r.Protocol, Sources: r.Sources, RatePerMinute: r.RatePerMinute, Comment: r.Comment, Enabled: r.Enabled,
		}); err != nil {
			return changed, err
		}
	}
	return changed, nil
}
