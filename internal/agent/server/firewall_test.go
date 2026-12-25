package server

import (
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestRenderFirewall(t *testing.T) {
	rules, err := renderFirewall([]ops.FirewallRule{
		{Port: 25565, Protocol: "tcp", RatePerMinute: 30, Comment: "Minecraft"},
		{Port: 2456, PortEnd: 2458, Protocol: "udp", Sources: []string{"203.0.113.0/24", "2001:db8::/32", "203.0.113.7"}},
		{Port: 9000, PortEnd: 9000, Protocol: "tcp", Sources: []string{"0.0.0.0/0", "10.0.0.0/8"}},
	}, []uint16{22, 2222}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"add table inet bulwarkcp\ndelete table inet bulwarkcp\ntable inet bulwarkcp {\n",
		"type inet_service; elements = { 22, 2222 } }",
		"policy drop;",
		"set rule0_4 { type ipv4_addr;",
		"tcp dport 25565 ct state new update @rule0_4 { ip saddr limit rate over 30/minute burst 5 packets } drop\n",
		"\t\t tcp dport 25565 accept comment \"Minecraft\"\n",
		"\t\tip saddr { 203.0.113.0/24 } udp dport 2456-2458 accept\n",
		"\t\tip6 saddr { 2001:db8::/32 } udp dport 2456-2458 accept\n",
		"\t\tmeta nfproto ipv4 tcp dport 9000 accept\n",
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("missing %q in\n%s", want, rules)
		}
	}
	if strings.Contains(rules, "rule1_4") {
		t.Error("a rule without a rate limit has a set")
	}
	if strings.Index(rules, "@ssh_ports accept") > strings.Index(rules, "25565 accept") {
		t.Error("a custom rule comes before SSH")
	}
	if !strings.Contains(rules, "\n\t\t tcp dport @ssh_ports accept") || strings.Contains(rules, "@ssh_ports drop") {
		t.Error("SSH is not open for everyone")
	}
}

func TestRenderFirewallLimitsSSH(t *testing.T) {
	open := []ops.FirewallRule{{Port: 1, PortEnd: 65535, Protocol: "tcp"}}
	rules, err := renderFirewall(open, []uint16{22}, []string{"203.0.113.0/24", "203.0.113.9", "2001:db8::1"})
	if err != nil {
		t.Fatal(err)
	}
	const want = `
		ip saddr { 203.0.113.0/24 } tcp dport @ssh_ports accept comment "SSH"
		ip6 saddr { 2001:db8::1/128 } tcp dport @ssh_ports accept comment "SSH"
		tcp dport @ssh_ports drop comment "SSH from elsewhere"
`
	at := strings.Index(rules, want)
	if at < 0 || strings.Count(rules, "@ssh_ports accept") != 2 {
		t.Fatalf("SSH is not limited:\n%s", rules)
	}
	if strings.Index(rules, "dport 1-65535 accept") < at {
		t.Error("another rule opens SSH first")
	}
	if _, err := renderFirewall(nil, []uint16{22}, []string{"10.0.0.0/8 } accept"}); err == nil {
		t.Error("accepted a broken address")
	}
}

func TestRenderFirewallRefuses(t *testing.T) {
	for name, r := range map[string]ops.FirewallRule{
		"reversed range": {Port: 90, PortEnd: 80, Protocol: "tcp"},
		"mapped network": {Port: 90, Protocol: "tcp", Sources: []string{"::ffff:10.0.0.0/104"}},
		"no address":     {Port: 90, Protocol: "tcp", Sources: []string{"10.0.0.0/8 } accept"}},
	} {
		if _, err := renderFirewall([]ops.FirewallRule{r}, nil, nil); err == nil {
			t.Error(name, "was accepted")
		}
	}
}

func TestParseSSHPorts(t *testing.T) {
	config := "port 22\nport 2200\nlistenaddress [::]:22\nlistenaddress 10.0.0.1:2022 rdomain x\nportx 5\nxauthlocation /usr/bin/xauth\n"
	if got := parseSSHPorts(config, "0.0.0.0:22022 (Stream)\n[::]:22022 (Stream)\n/run/x (Datagram)\n"); !slices.Equal(got, []uint16{22, 2022, 2200, 22022}) {
		t.Error(got)
	}
	if got := parseSSHPorts("", "\n"); len(got) != 0 {
		t.Error(got)
	}
}

func TestPendingToken(t *testing.T) {
	p := pendingRules{TokenHash: tokenHash("aaaaaaaaaaaaaaaa")}
	if !p.accepts("aaaaaaaaaaaaaaaa") || p.accepts("aaaaaaaaaaaaaaab") || (pendingRules{}).accepts("") {
		t.Error("wrong token decision")
	}
}
