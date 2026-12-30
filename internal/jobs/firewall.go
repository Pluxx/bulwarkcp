package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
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
	// Outdated: the agent still has the version before SSH moved to another port.
	Outdated bool `json:"outdated,omitempty"`
	// Token is the hash of the token that confirms them. The API, the worker and the command line can load rules at the same time.
	Token string `json:"token,omitempty"`
}

func tokenHash(token string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(token))) }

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

// readSetting returns "" for a missing key, also within a transaction.
func readSetting(ctx context.Context, q *db.Queries, key string) (string, error) {
	v, err := q.GetSetting(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func loadedRules(ctx context.Context, q *db.Queries, key string) (*LoadedRules, error) {
	v, err := readSetting(ctx, q, key)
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
	return loadedRules(ctx, s.Queries, settingFirewallKept)
}

// PendingRules returns the rules that wait for a confirmation, or nil.
func PendingRules(ctx context.Context, s *store.Store) (*LoadedRules, error) {
	l, err := loadedRules(ctx, s.Queries, settingFirewallPending)
	if err != nil || l == nil || l.RevertAt <= time.Now().Unix() {
		return nil, err
	}
	return l, nil
}

// RuleSource reads the rules to load within a transaction.
type RuleSource func(ctx context.Context, q *db.Queries) ([]db.FirewallRule, error)

// WantedRules are those that people see.
func WantedRules(ctx context.Context, q *db.Queries) ([]db.FirewallRule, error) {
	rows, err := q.ListFirewallRules(ctx)
	return EnabledRules(rows), err
}

// LoadFirewall loads rules that revert unless ConfirmFirewall follows with the returned token.
func LoadFirewall(ctx context.Context, s *store.Store, agent *ops.Client, box *secrets.Box, read RuleSource) (string, error) {
	ports, err := sshPortsNow(ctx, s, agent, box)
	if err != nil {
		return "", err
	}
	token, sources, err := applyRules(ctx, s, agent, ports, read)
	if err != nil {
		return "", err
	}
	// Only the loaded rules name the real SSH ports: there may have been none before, or the server has moved to another port.
	if ports, err = sshPortsNow(ctx, s, agent, box); err != nil {
		return "", err
	}
	rules, err := read(ctx, s.Queries)
	if err != nil {
		return "", err
	}
	if !slices.Equal(SSHSources(rules, ports), sources) {
		token, _, err = applyRules(ctx, s, agent, ports, read)
	}
	return token, err
}

// sshPortsNow asks for the ports first and settles the rules then: a move that is confirmed in between leaves the old port in the list,
// so a rule that limits it goes on to limit SSH.
func sshPortsNow(ctx context.Context, s *store.Store, agent *ops.Client, box *secrets.Box) ([]int, error) {
	shown, err := agent.FirewallShow(ctx, ops.FirewallShowIn{})
	if err != nil {
		return nil, err
	}
	return SSHPorts(shown.Ruleset), SettleSSHMove(ctx, s, agent, box)
}

// applyRules stores what waits for a confirmation in the transaction that reads it, so that moveSSHRules finds it in every case.
func applyRules(ctx context.Context, s *store.Store, agent *ops.Client, ports []int, read RuleSource) (token string, sources []string, err error) {
	var before, next *LoadedRules
	token = secrets.Token()
	err = s.Tx(ctx, func(q *db.Queries) error {
		if before, err = loadedRules(ctx, q, settingFirewallPending); err != nil {
			return err
		}
		rules, err := read(ctx, q)
		if err != nil {
			return err
		}
		next = &LoadedRules{Rules: rules, RevertAt: time.Now().Add(FirewallRevert).Unix(), Token: tokenHash(token)}
		return setLoadedRules(ctx, q, settingFirewallPending, next)
	})
	if err != nil {
		return "", nil, err
	}
	sources = SSHSources(next.Rules, ports)
	in := ops.FirewallApplyIn{Rules: AgentRules(next.Rules), SSHSources: sources, ConfirmToken: token}
	if _, err := agent.FirewallApply(ctx, in); err != nil {
		return "", nil, errors.Join(err, takeBackPending(context.WithoutCancel(ctx), s, next.Token, before))
	}
	return token, sources, nil
}

// takeBackPending leaves rules alone that somebody else loads by now.
func takeBackPending(ctx context.Context, s *store.Store, token string, before *LoadedRules) error {
	return s.Tx(ctx, func(q *db.Queries) error {
		pending, err := loadedRules(ctx, q, settingFirewallPending)
		if err != nil || pending == nil || pending.Token != token {
			return err
		}
		return setLoadedRules(ctx, q, settingFirewallPending, before)
	})
}

func ConfirmFirewall(ctx context.Context, s *store.Store, agent *ops.Client, token string) error {
	if _, err := agent.FirewallConfirm(ctx, ops.FirewallConfirmIn{ConfirmToken: token}); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	err := s.Tx(ctx, func(q *db.Queries) error {
		pending, err := loadedRules(ctx, q, settingFirewallPending)
		if err != nil {
			return err
		}
		// Others may have come in between, and nobody has tried those yet. Without a token they are from before 0.1.24.
		if pending == nil || pending.Token != "" && pending.Token != tokenHash(token) {
			return errors.New("the firewall rules were kept, but the panel lost track of them; apply them once more")
		}
		pending.RevertAt, pending.Token = 0, ""
		return errors.Join(setLoadedRules(ctx, q, settingFirewallKept, pending), setLoadedRules(ctx, q, settingFirewallPending, nil))
	})
	if err != nil {
		return err
	}
	return events.Publish(ctx, s, events.Event{Type: "firewall", AdminOnly: true, Data: map[string]any{}})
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
	return loadKeptRules(ctx, r.Store, r.Agent, r.Box)
}

// loadKeptRules needs nobody to confirm: who can reach SSH stays the same.
func loadKeptRules(ctx context.Context, s *store.Store, agent *ops.Client, box *secrets.Box) error {
	token, err := LoadFirewall(ctx, s, agent, box, keptWithStacks)
	if err != nil {
		return err
	}
	return ConfirmFirewall(ctx, s, agent, token)
}

// keptWithStacks are the confirmed rules with the stacks' ports of today.
func keptWithStacks(ctx context.Context, q *db.Queries) ([]db.FirewallRule, error) {
	kept, err := loadedRules(ctx, q, settingFirewallKept)
	if err != nil {
		return nil, err
	}
	if kept == nil {
		return nil, errors.New("there are no confirmed firewall rules")
	}
	wanted, err := WantedRules(ctx, q)
	if err != nil {
		return nil, err
	}
	rules := []db.FirewallRule{}
	for _, rule := range kept.Rules {
		if rule.StackID == nil {
			rules = append(rules, rule)
		}
	}
	for _, rule := range wanted {
		if rule.StackID != nil {
			rules = append(rules, rule)
		}
	}
	return rules, nil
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
