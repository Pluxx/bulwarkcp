package render

import (
	"strings"
	"testing"
)

func TestLocalPortsFile(t *testing.T) {
	for name, in := range map[string]LocalPorts{
		"local-ports-empty": {},
		"local-ports": {
			Sites:  []UIDRange{{1002, 1002}, {1001, 1001}, {1005, 1005}},
			Stacks: []UIDRange{{1003, 1003}, {165536, 231071}, {100000, 165535}, {200000, 200001}},
			Ports:  []OwnedPort{{1003, "udp", 9000}, {1001, "tcp", 3000}, {1003, "tcp", 9000}, {1001, "tcp", 3000}},

			Builds:   []UIDRange{{66001, 66001}, {66000, 66000}, {2068000000, 2068065535}},
			Loopback: []OwnedPort{{1003, "udp", 9000}, {1003, "tcp", 9000}},

			Workspaces: []int{65601, 65600},
			StorageGID: 997, Reviewer: 995, SSH: []int{222, 2222},
		},
	} {
		file, err := LocalPortsFile(in)
		if err != nil {
			t.Fatal(err)
		}
		golden(t, name, []File{file})
	}
}

func TestLocalPortsRefusesNonsense(t *testing.T) {
	for name, in := range map[string]LocalPorts{
		"root owns a port": {Ports: []OwnedPort{{0, "tcp", 3000}}},
		"protocol":         {Ports: []OwnedPort{{1001, "tcp . 1 }", 3000}}},
		"database":         {Ports: []OwnedPort{{1001, "tcp", 5432}}},
		"SSH":              {Ports: []OwnedPort{{1001, "tcp", 2222}}, SSH: []int{2222}},
		"CrowdSec":         {Ports: []OwnedPort{{1001, "udp", 17422}}},
		"port":             {Ports: []OwnedPort{{1001, "tcp", 65536}}},
		"root is a site":   {Sites: []UIDRange{{0, 0}}},
		"group":            {StorageGID: -1},
		"reviewer":         {Reviewer: -1},
		"root is an agent": {Workspaces: []int{0}},
		"root builds":      {Builds: []UIDRange{{0, 0}}},
		"loopback":         {Loopback: []OwnedPort{{1001, "tcp } } #", 3000}}},
		"backwards":        {Stacks: []UIDRange{{200000, 100000}}},
	} {
		if file, err := LocalPortsFile(in); err == nil {
			t.Errorf("%s was accepted:\n%s", name, file.Content)
		}
	}
}

func TestWorkspaceRulesOrder(t *testing.T) {
	file, err := LocalPortsFile(LocalPorts{Workspaces: []int{65600}, SSH: []int{22}})
	if err != nil {
		t.Fatal(err)
	}
	_, rules, _ := strings.Cut(file.Content, "chain workspace {")
	last := -1
	for _, rule := range []string{
		"ct direction reply goto workspace_answer", "th dport 53 accept", "17423 } fib daddr type local reject", "dport { 80, 443 } fib daddr type local accept",
		"udp fib daddr type local reject", "ct mark set meta skuid", "ip daddr {", "ip6 daddr {", "fib daddr type != unicast reject",
	} {
		at := strings.Index(rules, rule)
		if at <= last {
			t.Errorf("%q is missing or in the wrong place", rule)
		}
		last = at
	}
}

// The rules that must hold no matter which sites exist.
func TestLocalPortsOrder(t *testing.T) {
	file, err := LocalPortsFile(LocalPorts{SSH: []int{22}})
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, rule := range []string{
		"ct direction reply", "th dport 53 accept", "169.254.0.0/16", "fe80::/10", "fib daddr type unicast accept", "fib daddr type != local reject",
		"{ 22, 844, 8443, 17422, 17423 } reject", "th dport @own accept", "th dport @taken reject", "@stacks reject", "th sport @services drop", "th sport @own accept", "th sport @taken drop",
	} {
		at := strings.Index(file.Content, rule)
		if at <= last {
			t.Errorf("%q is missing or in the wrong place", rule)
		}
		last = at
	}
}
