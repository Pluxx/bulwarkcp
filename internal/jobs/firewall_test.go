package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"bulwarkcp/internal/store/db"
)

func TestSSHSources(t *testing.T) {
	stack := int64(1)
	rule := func(port, end int64, protocol, sources string) db.FirewallRule {
		return db.FirewallRule{Port: port, PortEnd: end, Protocol: protocol, Sources: sources}
	}
	office, ofStack := rule(22, 0, "tcp", `["203.0.113.0/24"]`), rule(20, 30, "tcp", "[]")
	ofStack.StackID = &stack
	for name, c := range map[string]struct {
		rules []db.FirewallRule
		want  []string
	}{
		"no rule":             {nil, nil},
		"one":                 {[]db.FirewallRule{office}, []string{"203.0.113.0/24"}},
		"two add up":          {[]db.FirewallRule{office, rule(20, 30, "tcp", `["198.51.100.7","203.0.113.0/24"]`)}, []string{"198.51.100.7", "203.0.113.0/24"}},
		"another one opens":   {[]db.FirewallRule{office, rule(1, 65535, "tcp", "[]")}, nil},
		"a stack can't open":  {[]db.FirewallRule{office, ofStack}, []string{"203.0.113.0/24"}},
		"UDP and other ports": {[]db.FirewallRule{rule(22, 0, "udp", `["10.0.0.0/8"]`), rule(23, 0, "tcp", `["10.0.0.0/8"]`)}, nil},
	} {
		if got := SSHSources(c.rules, []int{22, 2222}); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func fixedRules(rules []db.FirewallRule) RuleSource {
	return func(context.Context, *db.Queries) ([]db.FirewallRule, error) { return rules, nil }
}

func TestSSHPorts(t *testing.T) {
	const table = "table inet bulwarkcp {\n\tset ssh_ports {\n\t\ttype inet_service\n\t\telements = { 22, 2222 }\n\t}\n}\n"
	for ruleset, want := range map[string][]int{table: {22, 2222}, "": {22}, "table inet bulwarkcp {\n\tset ssh_ports {\n\t\ttype inet_service\n\t}\n}": nil} {
		if got := SSHPorts(ruleset); !slices.Equal(got, want) {
			t.Errorf("%q: %v", ruleset, got)
		}
	}
}

// The first rules are written without knowing the SSH port, and only the loaded ones name it.
func TestFirstRulesLimitTheRealSSHPort(t *testing.T) {
	r, agent := newRun(t)
	agent.on("firewall.show", func(map[string]any) (any, error) {
		if agent.count("firewall.apply") == 0 {
			return map[string]any{}, nil
		}
		return map[string]any{"ruleset": "set ssh_ports { type inet_service; elements = { 2222 } }"}, nil
	})
	rules := []db.FirewallRule{{Port: 2222, Protocol: "tcp", Sources: `["203.0.113.9"]`}}
	if _, err := LoadFirewall(t.Context(), r.Store, r.Agent, r.Box, fixedRules(rules)); err != nil {
		t.Fatal(err)
	}
	if calls := agent.inputs("firewall.apply", "ssh_sources"); len(calls) != 2 || fmt.Sprint(calls[1]) != "[203.0.113.9]" {
		t.Fatalf("SSH sources: %v", calls)
	}
}

// Every order of confirming SSH and the firewall must leave the limit in place, also when the panel stops in between.
func TestLimitSurvivesAMoveOfSSH(t *testing.T) {
	for name, steps := range map[string]func(r *Run, firewall func() string, confirm func(token string), sshConfirmed func(), follow func()){
		"the panel stops after the confirmation": func(_ *Run, firewall func() string, confirm func(string), sshConfirmed func(), _ func()) {
			sshConfirmed()
			confirm(firewall())
		},
		"the firewall waits while SSH is confirmed": func(_ *Run, firewall func() string, confirm func(string), sshConfirmed func(), follow func()) {
			token := firewall()
			sshConfirmed()
			follow()
			confirm(token)
		},
	} {
		r, agent := newRun(t)
		ports, now, until := "22", 22, 0
		agent.on("firewall.show", func(map[string]any) (any, error) {
			return map[string]any{"ruleset": "set ssh_ports { type inet_service; elements = { " + ports + " } }"}, nil
		})
		agent.on("ssh.show", func(map[string]any) (any, error) {
			return map[string]any{"installed": true, "port": now, "pending_until": until, "admins": []any{}}, nil
		})
		if _, err := r.Store.CreateFirewallRule(t.Context(), db.CreateFirewallRuleParams{Port: 22, Protocol: "tcp", Sources: `["203.0.113.9"]`, Enabled: 1}); err != nil {
			t.Fatal(err)
		}
		check := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		firewall := func() string {
			token, err := LoadFirewall(t.Context(), r.Store, r.Agent, r.Box, WantedRules)
			check(err)
			return token
		}
		confirm := func(token string) { check(ConfirmFirewall(t.Context(), r.Store, r.Agent, token)) }
		confirm(firewall())
		check(RememberSSHMove(t.Context(), r.Store, SSHMove{From: 22, To: 222}))
		ports, now, until = "22, 222", 222, 99
		steps(r, firewall, confirm, func() { ports, until = "222", 0 }, func() { check(SettleSSHMove(t.Context(), r.Store, r.Agent, r.Box)) })
		check(syncStackRules(t.Context(), r)) // loads the kept rules again, long after
		for i, sources := range agent.inputs("firewall.apply", "ssh_sources") {
			if fmt.Sprint(sources) != "[203.0.113.9]" {
				t.Errorf("%s: load %d lets %v reach SSH", name, i, sources)
			}
		}
		if rules, err := WantedRules(t.Context(), r.Store.Queries); err != nil || rules[0].Port != 222 {
			t.Errorf("%s: %+v %v", name, rules, err)
		}
	}
}

// Rules that nobody has tried must not count as confirmed, or the next change of a stack loads them without a trial.
func TestConfirmationIsForItsOwnRules(t *testing.T) {
	r, agent := newRun(t)
	agent.on("firewall.show", func(map[string]any) (any, error) { return map[string]any{"ruleset": ""}, nil })
	load := func(port int64) string {
		token, err := LoadFirewall(t.Context(), r.Store, r.Agent, r.Box, fixedRules([]db.FirewallRule{{Port: port, Protocol: "tcp", Sources: "[]", Enabled: 1}}))
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	first, second := load(80), ""
	agent.on("firewall.confirm", func(map[string]any) (any, error) {
		if second == "" {
			second = load(81) // somebody else, at the same moment
		}
		return map[string]any{}, nil
	})
	if err := ConfirmFirewall(t.Context(), r.Store, r.Agent, first); err == nil {
		t.Error("the rules of somebody else were confirmed")
	}
	if kept, err := KeptRules(t.Context(), r.Store); err != nil || kept != nil {
		t.Errorf("%+v %v", kept, err)
	}
	if err := ConfirmFirewall(t.Context(), r.Store, r.Agent, second); err != nil {
		t.Error(err)
	}
	if kept, err := KeptRules(t.Context(), r.Store); err != nil || kept == nil || kept.Rules[0].Port != 81 {
		t.Errorf("%+v %v", kept, err)
	}
}

func TestSSHMoveKeepsSources(t *testing.T) {
	rule := func(port, end int64, sources string) db.FirewallRule {
		return db.FirewallRule{Port: port, PortEnd: end, Protocol: "tcp", Sources: sources}
	}
	const office, home = `["203.0.113.0/24"]`, `["198.51.100.7"]`
	for name, c := range map[string]struct {
		rules []db.FirewallRule
		want  bool
	}{
		"no rules":                    {nil, true},
		"a rule moves along":          {[]db.FirewallRule{rule(22, 0, office)}, true},
		"an old rule waits there":     {[]db.FirewallRule{rule(222, 0, office)}, false},
		"it adds an address":          {[]db.FirewallRule{rule(22, 0, home), rule(222, 0, office)}, false},
		"it opens SSH":                {[]db.FirewallRule{rule(22, 0, home), rule(222, 0, "[]")}, false},
		"a range stays":               {[]db.FirewallRule{rule(22, 0, office), rule(20, 30, home)}, false},
		"a range stays, but is there": {[]db.FirewallRule{rule(22, 0, office), rule(20, 30, home), rule(222, 0, home)}, true},
		"a range has both":            {[]db.FirewallRule{rule(1, 1000, home)}, true},
	} {
		if got := (SSHMove{From: 22, To: 222}).keepsSources(c.rules); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	// The rules in force can differ from those that people see.
	r, _ := newRun(t)
	if err := setLoadedRules(t.Context(), r.Store.Queries, settingFirewallKept, &LoadedRules{Rules: []db.FirewallRule{rule(20, 30, home)}}); err != nil {
		t.Fatal(err)
	}
	if same, err := (SSHMove{From: 22, To: 222}).KeepsSources(t.Context(), r.Store); same || err != nil {
		t.Errorf("the limit in force is lifted: %v", err)
	}
}

// The rule for the old port must leave the kernel, too. A failure is repeated with the next confirmation.
func TestOldSSHPortIsClosed(t *testing.T) {
	r, agent := newRun(t)
	broken := true
	agent.on("firewall.show", func(map[string]any) (any, error) {
		if broken {
			return nil, errors.New("nft is broken")
		}
		return map[string]any{"ruleset": "set ssh_ports { type inet_service; elements = { 222 } }"}, nil
	})
	agent.on("ssh.show", func(map[string]any) (any, error) {
		return map[string]any{"installed": true, "port": 222, "admins": []any{}}, nil
	})
	rules := []db.FirewallRule{{Port: 22, Protocol: "tcp", Sources: `["203.0.113.9"]`}, {Port: 9000, Protocol: "tcp", Sources: "[]"}}
	if err := errors.Join(
		setLoadedRules(t.Context(), r.Store.Queries, settingFirewallKept, &LoadedRules{Rules: rules}),
		RememberSSHMove(t.Context(), r.Store, SSHMove{From: 22, To: 222}),
	); err != nil {
		t.Fatal(err)
	}
	follow := func() error { return FollowSSHMove(t.Context(), r.Store, r.Agent, r.Box) }
	if follow() == nil {
		t.Fatal("nobody is told that the port stays open")
	}
	if kept, err := KeptRules(t.Context(), r.Store); err != nil || !kept.Outdated || kept.Rules[0].Port != 222 {
		t.Fatalf("%+v %v", kept, err)
	}
	broken = false
	if err := errors.Join(follow(), follow()); err != nil {
		t.Fatal(err)
	}
	loads := agent.inputs("firewall.apply", "rules")
	if len(loads) != 1 || agent.count("firewall.confirm") != 1 || fmt.Sprint(agent.inputs("firewall.apply", "ssh_sources")) != "[[203.0.113.9]]" {
		t.Fatalf("%v", loads)
	}
	if first := loads[0].([]any)[0].(map[string]any); first["port"] != float64(222) {
		t.Errorf("the old port stays open: %v", loads)
	}
	if kept, err := KeptRules(t.Context(), r.Store); err != nil || kept.Outdated {
		t.Errorf("%+v %v", kept, err)
	}
}

func TestLimitStaysClosedWithoutAnAnswer(t *testing.T) {
	r, agent := newRun(t)
	agent.on("firewall.show", func(map[string]any) (any, error) { return map[string]any{}, nil })
	agent.on("ssh.show", func(map[string]any) (any, error) { return nil, errors.New("sshd is broken") })
	if err := RememberSSHMove(t.Context(), r.Store, SSHMove{From: 22, To: 222}); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFirewall(t.Context(), r.Store, r.Agent, r.Box, WantedRules); err == nil || len(agent.inputs("firewall.apply", "rules")) != 0 {
		t.Errorf("rules were loaded: %v", err)
	}
}
