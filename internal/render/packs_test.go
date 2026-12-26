package render

import (
	"net/netip"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/validate"
)

func addresses(list ...string) (out []netip.Addr) {
	for _, a := range list {
		out = append(out, netip.MustParseAddr(a))
	}
	return out
}

func TestPackUnits(t *testing.T) {
	for name, in := range map[string]Pack{
		"pack":        {Name: "llm", Resolvers: addresses("127.0.0.53")},
		"pack-script": {Name: ScriptRunner, Resolvers: addresses("127.0.0.53")},
		"pack-own-server": {
			Name: "llm", Resolvers: addresses("192.168.1.1", "fd00::53", "192.168.1.1"), Server: addresses("127.0.0.1", "::ffff:192.168.1.9"),
			Own: addresses("2001:db8:1::5", "203.0.113.7", "10.0.0.5", "fd00::5"),
		},
	} {
		files, err := PackUnits(in)
		if err != nil {
			t.Fatal(err)
		}
		golden(t, name, files)
	}
}

func TestPackUnitsRefuse(t *testing.T) {
	for name, in := range map[string]Pack{
		"path as name":  {Name: "../llm"},
		"no name":       {},
		"line break":    {Name: "llm\nUser=root"},
		"specifier":     {Name: "llm%i"},
		"no address":    {Name: "llm", Server: []netip.Addr{{}}},
		"zone":          {Name: "llm", Resolvers: addresses("fe80::1%eth0")},
		"text as zone":  {Name: "llm", Server: addresses("fe80::1%x\nUser=root")},
		"own with zone": {Name: "llm", Own: addresses("fe80::1%n")},
	} {
		if files, err := PackUnits(in); err == nil {
			t.Errorf("%s was accepted:\n%s", name, files[1].Content)
		}
	}
}

// The networks that must never get out of the list.
func TestPackNetworks(t *testing.T) {
	files, err := PackUnits(Pack{Name: "llm"})
	if err != nil {
		t.Fatal(err)
	}
	for _, closed := range addresses("127.0.0.1", "10.1.2.3", "172.31.0.1", "192.168.0.1", "169.254.169.254", "100.100.100.200", "168.63.129.16",
		"224.0.0.1", "255.255.255.255", "0.0.0.0", "::1", "::", "::ffff:127.0.0.1", "64:ff9b::7f00:1", "fd00:ec2::254", "fe80::1", "ff02::1", "2002:7f00:1::") {
		found := false
		for _, n := range validate.ClosedNetworks {
			found = found || n.Contains(closed)
		}
		if !found {
			t.Errorf("%s is open", closed)
		}
	}
	if strings.Contains(files[1].Content, "IPAddressAllow") {
		t.Error("an exception without a reason")
	}
}
