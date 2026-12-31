package render

import (
	"net/netip"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

var vpnNetwork = netip.MustParsePrefix("10.77.0.0/24")

func TestVPNFiles(t *testing.T) {
	units, err := VPNUnits()
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "vpn-units", units)
	for name, in := range map[string]VPNRules{
		"vpn-server-only": {Network: vpnNetwork, SSH: []int{22}},
		"vpn-internet":    {Network: vpnNetwork, Everything: []int{7, 2}, SSH: []int{222, 22, 443}, Uplinks: []string{"eth0", "_wan0"}, Mapped: []netip.Addr{netip.MustParseAddr("9.9.9.10")}},
		"vpn-with-docker": {Network: vpnNetwork, Everything: []int{2}},
	} {
		file, err := VPNRulesFile(in)
		if err != nil {
			t.Fatal(err)
		}
		golden(t, name, []File{file})
	}
}

// Each site starts after basic.target or later, and the network can take minutes.
func TestVPNTakesItsPortBeforeAnySite(t *testing.T) {
	units, err := VPNUnits()
	if err != nil {
		t.Fatal(err)
	}
	text := map[string]string{}
	for _, u := range units {
		text[strings.TrimPrefix(u.Path, UnitDir)] = u.Content
	}
	early := text[VPNRulesUnit]
	if !strings.Contains(early, "\nBefore=network-pre.target basic.target ") || !strings.Contains(early, "bulwarkcp-agent vpn-early\n") || strings.Contains(early, "network-online") ||
		!strings.Contains(early, "\nConditionPathExists="+VPNRulesPath+"\n") ||
		strings.Index(early, "vpn-early") < strings.Index(early, "/usr/sbin/nft") {
		t.Error(early)
	}
	if strings.Contains(text[VPNUnit], "RemainAfterExit") || !strings.Contains(text[VPNUnit], "\nAfter=docker.service ") || !strings.Contains(text[VPNUnit], "\nWantedBy=docker.service ") {
		t.Error("a later start of Docker isn't noticed:\n", text[VPNUnit])
	}
}

func TestVPNRulesRefuseNonsense(t *testing.T) {
	for name, in := range map[string]VPNRules{
		"no network":        {},
		"a public network":  {Network: netip.MustParsePrefix("9.9.9.0/24")},
		"a wide network":    {Network: netip.MustParsePrefix("10.0.0.0/8")},
		"not its start":     {Network: netip.MustParsePrefix("10.77.0.5/24")},
		"IPv6":              {Network: netip.MustParsePrefix("fd00::/24")},
		"the server":        {Network: vpnNetwork, Everything: []int{1}},
		"another network":   {Network: vpnNetwork, Everything: []int{256}},
		"port":              {Network: vpnNetwork, SSH: []int{0}},
		"a private address": {Network: vpnNetwork, Mapped: []netip.Addr{netip.MustParseAddr("10.0.0.5")}},
		"an IPv6 address":   {Network: vpnNetwork, Mapped: []netip.Addr{netip.MustParseAddr("2a01:4f8::1")}},
		"a quote":           {Network: vpnNetwork, Uplinks: []string{`eth0" accept`}},
		"all interfaces":    {Network: vpnNetwork, Uplinks: []string{"eth*"}},
		"a new line":        {Network: vpnNetwork, Uplinks: []string{"eth0\n"}},
	} {
		if file, err := VPNRulesFile(in); err == nil {
			t.Errorf("%s was accepted:\n%s", name, file.Content)
		}
	}
}

// ADR 052, decision 7: a packet of the VPN comes through its interface or not at all, also from a program on this server.
func TestVPNRulesTrustNoOtherInterface(t *testing.T) {
	file, err := VPNRulesFile(VPNRules{Network: vpnNetwork})
	if err != nil {
		t.Fatal(err)
	}
	_, forged, _ := strings.Cut(file.Content, "chain forged {")
	forged, _, _ = strings.Cut(forged, "}")
	if strings.Count(forged, "accept\n") != 1 || !strings.Contains(forged, "\t\tiifname \"bcp-vpn\" accept\n") || strings.Count(forged, " drop\n") != 4 {
		t.Error(forged)
	}
}

func TestWireGuard(t *testing.T) {
	const key, other = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA="
	got, err := WireGuard(key, 51820, vpnNetwork, []VPNPeer{{PublicKey: other, PresharedKey: key, Host: 2}})
	want := "[Interface]\nPrivateKey = " + key + "\nListenPort = 51820\n\n[Peer]\nPublicKey = " + other + "\nPresharedKey = " + key +
		"\nAllowedIPs = 10.77.0.2/32, fd62:6370:766e:4d00::2/128\n"
	if err != nil || got != want {
		t.Errorf("%v\n%s", err, got)
	}
	for name, peer := range map[string]VPNPeer{
		"a line in a key":    {PublicKey: other + "\nAllowedIPs = 0.0.0.0/0", PresharedKey: key, Host: 2},
		"a line in a secret": {PublicKey: other, PresharedKey: "x\n[Peer]", Host: 2},
		"no secret":          {PublicKey: other, Host: 2},
		"the server":         {PublicKey: other, PresharedKey: key, Host: 1},
		"too many":           {PublicKey: other, PresharedKey: key, Host: 52},
	} {
		if text, err := WireGuard(key, 51820, vpnNetwork, []VPNPeer{peer}); err == nil {
			t.Errorf("%s was accepted:\n%s", name, text)
		}
	}
	if _, err := WireGuard("", 51820, vpnNetwork, nil); err == nil {
		t.Error("a server without a key was accepted")
	}
}

func TestVPNPortIsKeptFree(t *testing.T) {
	file, err := LocalPortsFile(LocalPorts{VPN: 51820, SSH: []int{22}})
	if err != nil || !strings.Contains(file.Content, "5432, 8443, 17422, 17423, 51820 }") {
		t.Errorf("%v\n%s", err, file.Content)
	}
	for _, protocol := range []string{"tcp", "udp"} { // an answer from it would be dropped
		if _, err := LocalPortsFile(LocalPorts{VPN: 51820, Ports: []OwnedPort{{1001, protocol, 51820}}}); err == nil {
			t.Error("a site has the port of the VPN over", protocol)
		}
	}
}

// nginx takes the first line that fits: a larger network in the list must not let in a device that may not.
func TestPanelIsClosedForTheVPN(t *testing.T) {
	in := ops.PanelExposeIn{Hostname: "panel.example.com", Certificate: "panel", AllowIPs: []string{"10.0.0.0/8"}}
	for want, devices := range map[string]PanelVPN{
		"\n    allow 10.0.0.0/8;\n    deny all;":                                                        {},
		"\n    deny 10.77.0.0/24;\n    allow 10.0.0.0/8;\n    deny all;":                                {Network: vpnNetwork},
		"\n    allow 10.77.0.2;\n    deny 10.77.0.0/24;\n    allow 10.0.0.0/8;\n    deny all;\n    add": {Network: vpnNetwork, Devices: []string{"10.77.0.2"}},
	} {
		file, err := Panel(in, devices, Server{User: "www-data"}, true)
		if err != nil || !strings.Contains(file.Content, want) || strings.Count(file.Content, "deny 10.77") != strings.Count(want, "deny 10.77")*2 {
			t.Errorf("%v: %v\n%s", devices, err, file.Content)
		}
	}
}

func TestPanelHasNoHTTP3(t *testing.T) {
	file, err := Panel(ops.PanelExposeIn{Hostname: "panel.example.com", Certificate: "panel"}, PanelVPN{}, Server{User: "www-data", IPv6: true, HTTP3: true}, true)
	if err != nil || strings.Contains(file.Content, "quic") {
		t.Errorf("%v\n%s", err, file.Content)
	}
}
