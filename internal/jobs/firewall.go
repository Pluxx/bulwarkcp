package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// FirewallRevert is how long the agent waits for a confirmation before it goes back to the previous rules.
const FirewallRevert = time.Minute

// LoadedRules are the rules the agent got last, with what the database said about them at that time.
type LoadedRules struct {
	Rules    []db.FirewallRule `json:"rules"`
	RevertAt int64             `json:"revert_at,omitempty"`
}

const (
	settingFirewallKept    = "firewall_confirmed"
	settingFirewallPending = "firewall_pending"
)

// EnabledRules are the desired rules.
func EnabledRules(rows []db.ListFirewallRulesRow) []db.FirewallRule {
	out := []db.FirewallRule{}
	for _, row := range rows {
		if row.FirewallRule.Enabled != 0 {
			out = append(out, row.FirewallRule)
		}
	}
	return out
}

// AgentRules is the form the agent takes.
func AgentRules(rules []db.FirewallRule) []ops.FirewallRule {
	out := make([]ops.FirewallRule, 0, len(rules))
	for _, r := range rules {
		var sources []string
		_ = json.Unmarshal([]byte(r.Sources), &sources)
		out = append(out, ops.FirewallRule{Port: int(r.Port), PortEnd: int(r.PortEnd), Protocol: r.Protocol, Sources: sources, RatePerMinute: int(r.RatePerMinute), Comment: r.Comment})
	}
	return out
}

var sshSet = regexp.MustCompile(`(?s)set ssh_ports \{[^}]*elements = \{([^}]*)\}`)

// SSHPorts reads the ports of SSH from the active rules. Before the first ones it is the usual port.
func SSHPorts(ruleset string) []int {
	if ruleset == "" {
		return []int{22}
	}
	set := sshSet.FindStringSubmatch(ruleset)
	if set == nil {
		return nil
	}
	var ports []int
	for text := range strings.SplitSeq(set[1], ",") {
		if p, err := strconv.Atoi(strings.TrimSpace(text)); err == nil {
			ports = append(ports, p)
		}
	}
	return ports
}

// CoversSSH reports whether a rule is about one of the SSH ports.
func CoversSSH(r db.FirewallRule, ports []int) bool {
	return r.Protocol == "tcp" && slices.ContainsFunc(ports, func(p int) bool { return int64(p) >= r.Port && int64(p) <= max(r.Port, r.PortEnd) })
}

// SSHSources returns the addresses that may reach SSH: the sources of all rules for its port. Empty means everyone; one rule
// without sources is enough for that. The ports of stacks neither open nor limit SSH.
func SSHSources(rules []db.FirewallRule, ports []int) []string {
	own := []db.FirewallRule{}
	for _, r := range rules {
		if r.StackID == nil && CoversSSH(r, ports) {
			own = append(own, r)
		}
	}
	var out []string
	for _, r := range AgentRules(own) {
		if len(r.Sources) == 0 {
			return nil
		}
		out = append(out, r.Sources...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func loadedRules(ctx context.Context, s *store.Store, key string) (*LoadedRules, error) {
	v, err := s.Setting(ctx, key)
	if err != nil || v == "" {
		return nil, err
	}
	var l LoadedRules
	return &l, json.Unmarshal([]byte(v), &l)
}

func setLoadedRules(ctx context.Context, q *db.Queries, key string, l *LoadedRules) error {
	value := ""
	if l != nil {
		raw, err := json.Marshal(l)
		if err != nil {
			return err
		}
		value = string(raw)
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: value})
}

// KeptRules returns the confirmed rules, or nil while the firewall was never switched on.
func KeptRules(ctx context.Context, s *store.Store) (*LoadedRules, error) {
	return loadedRules(ctx, s, settingFirewallKept)
}

// PendingRules returns the rules that wait for a confirmation, or nil.
func PendingRules(ctx context.Context, s *store.Store) (*LoadedRules, error) {
	l, err := loadedRules(ctx, s, settingFirewallPending)
	if err != nil || l == nil || l.RevertAt <= time.Now().Unix() {
		return nil, err
	}
	return l, nil
}

// LoadFirewall loads rules that revert unless ConfirmFirewall follows with the returned token.
func LoadFirewall(ctx context.Context, s *store.Store, agent *ops.Client, rules []db.FirewallRule) (string, error) {
	before, err := agent.FirewallShow(ctx, ops.FirewallShowIn{})
	if err != nil {
		return "", err
	}
	sources := SSHSources(rules, SSHPorts(before.Ruleset))
	token, err := applyRules(ctx, s, agent, rules, sources)
	if err != nil {
		return "", err
	}
	// Only the loaded rules name the real SSH ports: there may have been none before, or the server has moved to another port.
	after, err := agent.FirewallShow(ctx, ops.FirewallShowIn{})
	if err != nil {
		return "", err
	}
	if now := SSHSources(rules, SSHPorts(after.Ruleset)); !slices.Equal(now, sources) {
		return applyRules(ctx, s, agent, rules, now)
	}
	return token, nil
}

func applyRules(ctx context.Context, s *store.Store, agent *ops.Client, rules []db.FirewallRule, sshSources []string) (string, error) {
	token := secrets.Token()
	l := &LoadedRules{Rules: rules, RevertAt: time.Now().Add(FirewallRevert).Unix()}
	in := ops.FirewallApplyIn{Rules: AgentRules(rules), SSHSources: sshSources, ConfirmToken: token}
	if _, err := agent.FirewallApply(ctx, in); err != nil {
		return "", err
	}
	return token, setLoadedRules(context.WithoutCancel(ctx), s.Queries, settingFirewallPending, l)
}

func ConfirmFirewall(ctx context.Context, s *store.Store, agent *ops.Client, token string) error {
	if _, err := agent.FirewallConfirm(ctx, ops.FirewallConfirmIn{ConfirmToken: token}); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	pending, err := loadedRules(ctx, s, settingFirewallPending)
	if err != nil {
		return err
	}
	if pending == nil {
		return errors.New("the firewall rules were kept, but the panel lost track of them; apply them once more")
	}
	pending.RevertAt = 0
	err = s.Tx(ctx, func(q *db.Queries) error {
		return errors.Join(setLoadedRules(ctx, q, settingFirewallKept, pending), setLoadedRules(ctx, q, settingFirewallPending, nil))
	})
	if err != nil {
		return err
	}
	return events.Publish(ctx, s, events.Event{Type: "firewall", Data: map[string]any{}})
}

// syncStackRules opens and closes the ports of stacks at once. Other changed rules still wait for someone to apply them,
// and a firewall that was never switched on stays off.
func syncStackRules(ctx context.Context, r *Run) error {
	if err := waitForPending(ctx, r); err != nil {
		return err
	}
	kept, err := KeptRules(ctx, r.Store)
	if err != nil || kept == nil {
		return err
	}
	rows, err := r.Store.ListFirewallRules(ctx)
	if err != nil {
		return err
	}
	rules := []db.FirewallRule{}
	for _, rule := range kept.Rules {
		if rule.StackID == nil {
			rules = append(rules, rule)
		}
	}
	for _, rule := range EnabledRules(rows) {
		if rule.StackID != nil {
			rules = append(rules, rule)
		}
	}
	token, err := LoadFirewall(ctx, r.Store, r.Agent, rules)
	if err != nil {
		return err
	}
	return ConfirmFirewall(ctx, r.Store, r.Agent, token)
}

// waitForPending lets a person decide about their rules first.
func waitForPending(ctx context.Context, r *Run) error {
	pending, err := PendingRules(ctx, r.Store)
	if err != nil || pending == nil {
		return err
	}
	r.Printf("Waiting until the firewall change in progress is confirmed or reverted")
	select {
	case <-ctx.Done():
		return fmt.Errorf("firewall: %w", ctx.Err())
	case <-time.After(time.Until(time.Unix(pending.RevertAt, 0)) + time.Second):
		return nil
	}
}

func init() { afterStackRules = append(afterStackRules, syncStackRules) }
