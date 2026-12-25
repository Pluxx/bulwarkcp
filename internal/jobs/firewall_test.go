package jobs

import (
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
	if _, err := LoadFirewall(t.Context(), r.Store, r.Agent, rules); err != nil {
		t.Fatal(err)
	}
	if calls := agent.inputs("firewall.apply", "ssh_sources"); len(calls) != 2 || fmt.Sprint(calls[1]) != "[203.0.113.9]" {
		t.Fatalf("SSH sources: %v", calls)
	}
}
