package api

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const maxFirewallRules = 500

func firewallRuleOut(row db.ListFirewallRulesRow) apigen.FirewallRule {
	r := row.FirewallRule
	out := apigen.FirewallRule{
		ID: r.ID, Port: int(r.Port), PortEnd: int(r.PortEnd), Protocol: apigen.FirewallRuleProtocol(r.Protocol), Sources: ruleSources(r),
		RatePerMinute: int(r.RatePerMinute), Comment: r.Comment, Enabled: r.Enabled != 0,
	}
	if row.Stack != "" {
		out.Stack, out.StackID = &row.Stack, r.StackID
	}
	return out
}

func ruleSources(r db.FirewallRule) []string {
	return append([]string{}, fromJSON[[]string](r.Sources)...)
}

func inRule(r db.FirewallRule, port int) bool {
	return int64(port) >= r.Port && int64(port) <= max(r.Port, r.PortEnd)
}

func ruleName(r db.FirewallRule) string {
	name := fmt.Sprintf("%d/%s", r.Port, r.Protocol)
	if r.PortEnd > r.Port {
		name = fmt.Sprintf("%d-%d/%s", r.Port, r.PortEnd, r.Protocol)
	}
	if r.Comment != "" {
		name += " (" + r.Comment + ")"
	}
	return name
}

// firewallWarnings says what the rules do to the person who loads them. The web ports stay open in every case; a rule that
// tries to limit them has no effect, and that must not surprise.
func firewallWarnings(rules []db.FirewallRule, ssh []int, caller string, network netip.Prefix) []string {
	out := []string{}
	if len(ssh) == 0 {
		out = append(out, "No SSH server was found, so no port is kept open for it. The panel is then the only way back into this server.")
	}
	sshSources := jobs.SSHSources(rules, ssh)
	if jobs.OnlyVPN(sshSources, network) {
		out = append(out, onlyThroughVPN)
	}
	for _, r := range rules {
		sources := ruleSources(r)
		isWeb := (r.Protocol == "tcp" && (inRule(r, 80) || inRule(r, 443))) || (r.Protocol == "udp" && inRule(r, 443))
		if r.StackID == nil && jobs.CoversSSH(r, ssh) {
			out = append(out, sshWarnings(r, sshSources)...)
			sources = sshSources
		}
		if isWeb && (len(ruleSources(r)) > 0 || r.RatePerMinute > 0) {
			out = append(out, fmt.Sprintf("Rule %s doesn't limit the web ports 80 and 443: they are always open. Limit access in the settings of a site instead.", ruleName(r)))
			continue
		}
		if address, shut := shutOut(sources, caller); shut {
			out = append(out, fmt.Sprintf("Your own address %s isn't among the sources of rule %s, so you can't reach that port from here.", address, ruleName(r)))
		}
	}
	return out
}

func sshWarnings(r db.FirewallRule, sshSources []string) (out []string) {
	limits := len(ruleSources(r)) > 0
	switch {
	case limits && len(sshSources) == 0:
		out = append(out, fmt.Sprintf("Rule %s doesn't limit SSH, because another rule opens its port for every address.", ruleName(r)))
	case limits:
		out = append(out, fmt.Sprintf("Rule %s limits SSH: new connections on any SSH port are only possible from the listed addresses. "+
			"Open a second SSH connection before you keep the rules. The one you have now goes on working even if you are locked out.", ruleName(r)))
	}
	if r.RatePerMinute > 0 {
		out = append(out, fmt.Sprintf("Rule %s doesn't change the rate limit of SSH: it is always 30 new connections a minute for each address.", ruleName(r)))
	}
	return out
}

// shutOut reports whether the sources leave out the caller. Through an SSH tunnel the real address is unknown.
func shutOut(sources []string, caller string) (netip.Addr, bool) {
	address, err := netip.ParseAddr(caller)
	if err != nil || address.IsLoopback() || len(sources) == 0 {
		return address, false
	}
	return address, !slices.ContainsFunc(sources, func(s string) bool { return sourceContains(s, address) })
}

func sourceContains(source string, address netip.Addr) bool {
	address = address.Unmap()
	if a, err := netip.ParseAddr(source); err == nil {
		return a.Unmap() == address
	}
	p, err := netip.ParsePrefix(source)
	return err == nil && p.Contains(address)
}

func sameRules(a, b []db.FirewallRule) bool {
	return toJSON(jobs.AgentRules(a)) == toJSON(jobs.AgentRules(b))
}

func (s *Server) firewall(ctx context.Context) (apigen.Firewall, error) {
	rows, err := s.Store.ListFirewallRules(ctx)
	if err != nil {
		return apigen.Firewall{}, err
	}
	shown, err := s.Agent.FirewallShow(ctx, ops.FirewallShowIn{})
	if err != nil {
		return apigen.Firewall{}, err
	}
	loaded, err := jobs.KeptRules(ctx, s.Store)
	if err != nil {
		return apigen.Firewall{}, err
	}
	out := apigen.Firewall{Rules: mapAll(rows, firewallRuleOut), Active: shown.Ruleset != "", Pending: shown.Pending, Ruleset: &shown.Ruleset}
	if shown.Pending {
		pending, err := jobs.PendingRules(ctx, s.Store)
		if err != nil {
			return out, err
		}
		if pending != nil {
			loaded, out.RevertAt = pending, &pending.RevertAt
		}
	}
	want := jobs.EnabledRules(rows)
	out.Changed = !out.Active || loaded == nil || loaded.Outdated || !sameRules(want, loaded.Rules)
	network, err := jobs.VPNNetwork(ctx, s.Store.Queries)
	if err != nil {
		return out, err
	}
	out.Warnings = new(firewallWarnings(want, jobs.SSHPorts(shown.Ruleset), from(ctx).client.IP, network))
	if !out.Active {
		*out.Warnings = append(*out.Warnings, "The firewall is off. Once switched on, it closes every port except SSH, web (80, 443), LDB (844) and the ports of these rules.")
	}
	return out, nil
}

func (s *Server) GetFirewall(ctx context.Context, _ apigen.GetFirewallRequestObject) (apigen.GetFirewallResponseObject, error) {
	out, err := s.firewall(ctx)
	return apigen.GetFirewall200JSONResponse(out), err
}

// ApplyFirewall answers directly instead of through a job, because the token has to come back within the minute.
func (s *Server) ApplyFirewall(ctx context.Context, _ apigen.ApplyFirewallRequestObject) (apigen.ApplyFirewallResponseObject, error) {
	rows, err := s.Store.ListFirewallRules(ctx)
	if err != nil {
		return nil, err
	}
	note(ctx, "rules", len(jobs.EnabledRules(rows)))
	waits, err := jobs.SSHMoveWaits(ctx, s.Store, s.Agent)
	if err != nil {
		return nil, err
	}
	if waits {
		return nil, problem(http.StatusConflict, "conflict", "A change of the SSH port waits for its confirmation. Confirm it or let it go back first, then apply the firewall rules.")
	}
	if err := s.sshNotOnlyThroughVPN(ctx, jobs.EnabledRules(rows)); err != nil {
		return nil, err
	}
	token, err := jobs.LoadFirewall(agentCtx(ctx), s.Store, s.Agent, s.Box, jobs.WantedRules)
	if err != nil {
		return nil, err
	}
	out, err := s.firewall(ctx)
	if err != nil {
		return nil, err
	}
	out.ConfirmToken = &token
	return apigen.ApplyFirewall200JSONResponse(out), nil
}

func (s *Server) ConfirmFirewall(ctx context.Context, in apigen.ConfirmFirewallRequestObject) (apigen.ConfirmFirewallResponseObject, error) {
	if validate.Token(in.Body.Token) != nil {
		return nil, badInput("token", "This isn't the token of a firewall change.")
	}
	err := jobs.ConfirmFirewall(agentCtx(ctx), s.Store, s.Agent, in.Body.Token)
	if ops.ErrorCode(err) == "not_found" {
		return nil, problem(http.StatusConflict, "reverted", "The minute is over: the previous firewall rules are back. Apply the change again to keep it.")
	}
	if err == nil {
		err = jobs.ClearAlert(ctx, s.deps(), jobs.StackRulesAlert) // the whole rule set was written, with the ports of the stacks
	}
	return apigen.ConfirmFirewall204Response{}, err
}

// cleanRule checks a rule and writes networks the way the agent expects them.
func cleanRule(in apigen.FirewallRuleInput) (db.UpdateFirewallRuleParams, error) {
	out := db.UpdateFirewallRuleParams{
		Port: int64(in.Port), PortEnd: int64(in.PortEnd), Protocol: string(in.Protocol), RatePerMinute: int64(in.RatePerMinute),
		Comment: strings.TrimSpace(in.Comment), Enabled: flag(in.Enabled),
	}
	switch {
	case in.Port < 1 || in.Port > 65535:
		return out, badInput("port", "Enter a port from 1 to 65535.")
	case in.PortEnd != 0 && (in.PortEnd < in.Port || in.PortEnd > 65535):
		return out, badInput("port_end", "The last port must not be lower than the first one.")
	case in.Protocol != "tcp" && in.Protocol != "udp":
		return out, badInput("protocol", "Choose TCP or UDP.")
	case in.RatePerMinute < 0 || in.RatePerMinute > 100000:
		return out, badInput("rate_per_minute", "Enter 0 for no limit, or up to 100000 connections a minute.")
	case validate.Comment(out.Comment) != nil:
		return out, badInput("comment", "Use up to 80 plain letters, digits and simple punctuation.")
	case len(in.Sources) > 200:
		return out, badInput("sources", "Use at most 200 addresses.")
	}
	sources := []string{}
	for _, text := range in.Sources {
		network, err := cleanNetwork(text)
		if err != nil {
			return out, badInput("sources", "%q is not an IP address or network such as 203.0.113.0/24.", text)
		}
		sources = append(sources, network)
	}
	out.Sources = toJSON(sources)
	return out, nil
}

func cleanNetwork(text string) (string, error) {
	text = strings.TrimSpace(text)
	if a, err := netip.ParseAddr(text); err == nil {
		text = a.Unmap().String()
	} else if p, err := netip.ParsePrefix(text); err == nil {
		text = p.Masked().String()
	}
	return text, validate.CIDR(text)
}

func (s *Server) CreateFirewallRule(ctx context.Context, in apigen.CreateFirewallRuleRequestObject) (apigen.CreateFirewallRuleResponseObject, error) {
	r, err := cleanRule(*in.Body)
	if err != nil {
		return nil, err
	}
	note(ctx, "rule", in.Body)
	var id int64
	err = s.changeRules(ctx, func(q *db.Queries) error {
		id, err = addRule(ctx, q, r)
		return err
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateFirewallRule200JSONResponse{ID: id}, s.firewallChanged(ctx)
}

// changeRules records what change does to the rules.
func (s *Server) changeRules(ctx context.Context, change func(q *db.Queries) error) error {
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		return jobs.ChangeFirewall(ctx, q, s.Box, func() error { return change(q) })
	})
}

func addRule(ctx context.Context, q *db.Queries, r db.UpdateFirewallRuleParams) (int64, error) {
	n, err := q.CountFirewallRules(ctx)
	if err != nil {
		return 0, err
	}
	if n >= maxFirewallRules {
		return 0, problem(http.StatusConflict, "too_many", "There are %d rules already, which is the limit. Combine some of them.", n)
	}
	return q.CreateFirewallRule(ctx, db.CreateFirewallRuleParams{
		Port: r.Port, PortEnd: r.PortEnd, Protocol: r.Protocol, Sources: r.Sources, RatePerMinute: r.RatePerMinute, Comment: r.Comment, Enabled: r.Enabled,
	})
}

// ownRule loads a rule that people may change.
func (s *Server) ownRule(ctx context.Context, id int64) (db.FirewallRule, error) {
	r, err := s.Store.GetFirewallRule(ctx, id)
	if err != nil {
		return r, notFoundOr(err)
	}
	if r.StackID != nil {
		return r, problem(http.StatusConflict, "stack_rule", "This rule belongs to a Docker stack. Change the ports of the stack instead.")
	}
	return r, nil
}

func (s *Server) UpdateFirewallRule(ctx context.Context, in apigen.UpdateFirewallRuleRequestObject) (apigen.UpdateFirewallRuleResponseObject, error) {
	r, err := cleanRule(*in.Body)
	if err != nil {
		return nil, err
	}
	if _, err := s.ownRule(ctx, in.ID); err != nil {
		return nil, err
	}
	note(ctx, "rule", in.Body)
	r.ID = in.ID
	if err := s.changeRules(ctx, func(q *db.Queries) error { return q.UpdateFirewallRule(ctx, r) }); err != nil {
		return nil, err
	}
	return apigen.UpdateFirewallRule204Response{}, s.firewallChanged(ctx)
}

func (s *Server) DeleteFirewallRule(ctx context.Context, in apigen.DeleteFirewallRuleRequestObject) (apigen.DeleteFirewallRuleResponseObject, error) {
	r, err := s.ownRule(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	note(ctx, "rule", ruleName(r))
	if err := s.changeRules(ctx, func(q *db.Queries) error { return q.DeleteFirewallRule(ctx, in.ID) }); err != nil {
		return nil, err
	}
	return apigen.DeleteFirewallRule204Response{}, s.firewallChanged(ctx)
}

func (s *Server) firewallChanged(ctx context.Context) error {
	return events.Publish(ctx, s.Store, events.Event{Type: "firewall", AdminOnly: true, Data: map[string]any{}})
}
