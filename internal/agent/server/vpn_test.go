package server

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/vpn"
)

const (
	vpnKeyA = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	vpnKeyB = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA="
	// Default route through eth0, a private network behind br0, one of the VPN itself.
	vpnRoutes = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\n" +
		"eth1\t00000000\t0100000A\t0003\t0\t0\t200\t00000000\t0\t0\t0\n" +
		"eth0\t00000000\t017100CB\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"br0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n" +
		"bcp-vpn\t00004D0A\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n"
)

// fakeKernel writes down what happens in which order.
type fakeKernel struct {
	files  map[string]string
	steps  []string
	fail   string // the step that fails
	failed error
	stdin  string
	rules  render.File
	args   []string
}

func (f *fakeKernel) step(name string) error {
	f.steps = append(f.steps, name)
	if f.fail != "" && strings.HasPrefix(name, f.fail) {
		return f.failed
	}
	return nil
}

func (f *fakeKernel) kernel(state *ops.VpnApplyIn) vpnKernel {
	return vpnKernel{
		run: func(_ context.Context, c exec.Cmd) (string, error) {
			f.args = append(f.args, c.Args...)
			if c.Stdin != nil {
				text, _ := io.ReadAll(c.Stdin)
				f.stdin = string(text)
			}
			name := strings.Join(c.Args[:2], " ")
			switch err := f.step(name); {
			case err != nil:
				return "", err
			case name == "link add":
				f.files[vpnDevice+"/ifindex"] = "7"
			case name == "link delete":
				delete(f.files, vpnDevice+"/ifindex")
			case name == "-json route":
				return `[{"dst":"10.77.0.2","dev":"bcp-vpn"}]`, nil
			}
			return "", nil
		},
		rules:  func(_ context.Context, _ int, file render.File) error { f.rules = file; return f.step("rules") },
		unload: func(context.Context) error { return f.step("no rules") },
		forget: func(context.Context) error { delete(f.files, vpnForwarding); return nil },
		read:   func(path string) string { return f.files[path] },
		write: func(path, value string) error {
			f.files[path] = value
			return f.step("write " + strings.TrimPrefix(path, "/proc/sys/net/ipv4/conf/") + " " + value)
		},
		state: func() (*ops.VpnApplyIn, *vpnServer, error) {
			return state, &vpnServer{PrivateKey: vpnKeyA, Network: netip.MustParsePrefix("10.77.0.0/24")}, nil
		},
	}
}

func newFakeKernel() *fakeKernel {
	return &fakeKernel{failed: errors.New("no"), files: map[string]string{routeTable: vpnRoutes, forwardAll: "0", forwardingOf("eth0"): "0", forwardingOf(vpn.Interface): "0"}}
}

func vpnState(internet, everything bool) *ops.VpnApplyIn {
	return &ops.VpnApplyIn{Port: 51820, Internet: internet, Devices: []ops.VPNDevice{{PublicKey: vpnKeyB, PresharedKey: vpnKeyA, Host: 2, Everything: everything}}}
}

func (f *fakeKernel) at(name string) int {
	return slices.IndexFunc(f.steps, func(s string) bool { return strings.HasPrefix(s, name) })
}

// ADR 052, decision 9.
func TestVPNOrder(t *testing.T) {
	f := newFakeKernel()
	k := f.kernel(vpnState(true, true))
	if _, err := k.up(t.Context()); err != nil {
		t.Fatal(err)
	}
	rules, link, forward := f.at("rules"), f.at("link add"), f.at("write eth0/forwarding 1")
	if rules < 0 || link < rules || f.at("syncconf") < link || f.at("link set") < f.at("syncconf") || forward < f.at("link set") {
		t.Error("up:", f.steps)
	}
	if note := f.at("write " + vpnForwarding); note < 0 || note > forward {
		t.Error("nobody would know whose forwarding this is:", f.steps)
	}
	if strings.Contains(strings.Join(f.args, " "), vpnKeyA) || !strings.Contains(f.stdin, vpnKeyA) {
		t.Error("a key is among the arguments, or missing in stdin")
	}
	if f.files[forwardingOf("eth1")] != "" {
		t.Error("forwarding of a second interface was switched on")
	}
	f.steps = nil
	if err := k.down(t.Context()); err != nil {
		t.Fatal(err)
	}
	if off := f.at("write eth0/forwarding 0"); off < 0 || f.at("link delete") < off || f.at("no rules") < f.at("link delete") {
		t.Error("down:", f.steps)
	}
	if f.files[vpnForwarding] != "" || f.files[forwardingOf(vpn.Interface)] != "0" {
		t.Error("something stays behind:", f.files)
	}
}

func TestVPNForwardsOnlyWhenWanted(t *testing.T) {
	for name, state := range map[string]*ops.VpnApplyIn{"switched off": vpnState(false, true), "no such device": vpnState(true, false)} {
		f := newFakeKernel()
		f.files[vpnForwarding], f.files[forwardingOf("eth0")], f.files[forwardingOf(vpn.Interface)] = "eth0", "1", "1" // from before
		if _, err := f.kernel(state).up(t.Context()); err != nil {
			t.Fatal(name, err)
		}
		if f.files[forwardingOf("eth0")] != "0" || f.files[forwardingOf(vpn.Interface)] != "0" || f.at("write eth0/forwarding 0") > f.at("rules") {
			t.Error(name, f.steps)
		}
		if strings.Contains(f.rules.Content, "masquerade") {
			t.Error(name, "masquerades")
		}
	}
}

// Docker switches it on for the whole server and needs it.
func TestVPNLeavesForwardingOfOthers(t *testing.T) {
	f := newFakeKernel()
	f.files[forwardAll], f.files[forwardingOf("eth0")], f.files[forwardingOf(vpn.Interface)] = "1", "1", "1"
	k := f.kernel(vpnState(true, true))
	if _, err := k.up(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.rules.Content, "for the VPN alone") {
		t.Error("the traffic of Docker would be dropped")
	}
	if err := k.down(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.files[forwardingOf("eth0")] != "1" || f.at("write") >= 0 {
		t.Error("forwarding of others was changed:", f.steps)
	}
}

func TestVPNFailures(t *testing.T) {
	for _, step := range []string{"syncconf", "address replace", "link set", "rule add"} {
		f := newFakeKernel()
		f.fail = step
		_, err := f.kernel(vpnState(true, true)).up(t.Context())
		if step == "address replace" && err == nil {
			t.Error("no address, no error")
		}
		if err == nil || f.files[vpnDevice+"/ifindex"] != "" || f.at("write eth0/forwarding 1") >= 0 {
			t.Errorf("%s: %v, %v", step, err, f.steps)
		}
	}
	f := newFakeKernel()
	f.fail = "rules"
	if _, err := f.kernel(vpnState(true, true)).up(t.Context()); err == nil || f.at("link add") >= 0 {
		t.Error("an interface without rules:", f.steps)
	}
	f = newFakeKernel()
	f.files[routeTable] = ""
	if _, err := f.kernel(vpnState(true, true)).up(t.Context()); err == nil || !strings.Contains(err.Error(), "no way to the internet") {
		t.Error(err)
	}
	f = newFakeKernel()
	f.fail, f.failed = "link add", errors.New("Error: Unknown device type.")
	if _, err := f.kernel(vpnState(false, false)).up(t.Context()); err == nil || !strings.Contains(err.Error(), "has no WireGuard") {
		t.Error(err)
	}
	if _, err := newFakeKernel().kernel(nil).up(t.Context()); err == nil {
		t.Error("came up without a record")
	}
}

func TestVPNRoutes(t *testing.T) {
	routes := parseRoutes(vpnRoutes)
	if got := defaultRoute(routes); got != "eth0" {
		t.Error("the lower metric counts, not", got)
	}
	if got := otherNetworks(routes); len(got) != 1 || got[0].String() != "172.17.0.0/16" {
		t.Error(got)
	}
	if defaultRoute(parseRoutes("nonsense\n")) != "" {
		t.Error("a route out of nothing")
	}
}

func TestVPNPeers(t *testing.T) {
	got := map[string]vpnPeer{}
	addPeers(got, vpnKeyA+"\t1767000000\n"+vpnKeyB+"\t0\n")
	addPeers(got, vpnKeyA+"\t1024\t2048\n\n")
	if got[vpnKeyA] != (vpnPeer{1767000000, 1024, 2048}) || got[vpnKeyB] != (vpnPeer{}) {
		t.Error(got)
	}
}

func TestVPNWarnings(t *testing.T) {
	const chains = `{"nftables": [{"metainfo": {}},
		{"chain": {"family": "ip", "table": "filter", "name": "INPUT", "hook": "input", "policy": "drop"}},
		{"chain": {"family": "ip6", "table": "filter", "name": "FORWARD", "hook": "forward", "policy": "drop"}},
		{"chain": {"family": "ip", "table": "docker", "name": "FORWARD", "hook": "forward", "policy": "accept"}},
		{"chain": {"family": "inet", "table": "bulwarkcp", "name": "input", "hook": "input", "policy": "drop"}}]}`
	if got := closingTables(chains, "input"); !slices.Equal(got, []nftTable{{"ip", "filter"}}) {
		t.Error("input:", got)
	}
	if got := closingTables(chains, "forward"); len(got) != 0 {
		t.Error("forward:", got)
	}
	look := func(rules, way string) []string {
		k := vpnKernel{run: func(_ context.Context, c exec.Cmd) (string, error) {
			switch {
			case slices.Contains(c.Args, "route"):
				return way, nil
			case slices.Contains(c.Args, "chains"):
				return chains, nil
			}
			return rules, nil
		}}
		return k.warnings(t.Context(), *vpnState(true, true), netip.MustParsePrefix("172.17.3.0/24"), parseRoutes(vpnRoutes), true)
	}
	if got := look("udp dport 5182 accept", `[{"dev":"eth0"}]`); !slices.Equal(got, []string{vpn.NetworkTaken, vpn.OtherRoute, vpn.PortClosed}) {
		t.Error(got)
	}
	if got := look("meta l4proto udp udp dport 51820 accept", `[{"dev":"bcp-vpn"}]`); !slices.Equal(got, []string{vpn.NetworkTaken}) {
		t.Error(got)
	}
}

func TestCheckVPNPort(t *testing.T) {
	claims := portClaims{siteUser("shop"): {{Protocol: "tcp", Port: 25565}}}
	const udp = "  sl  local_address\n  1: 00000000:CA6D 00000000:0000 07\n" // 51821
	for port, ok := range map[int]bool{51820: true, 51821: false, 25565: false, 2222: false, 3306: false} {
		err := checkVPNPort(port, []int{22, 2222}, claims, udp)
		if (err == nil) != ok {
			t.Error(port, err)
		}
		if e, is := errors.AsType[*proto.Error](err); err != nil && (!is || e.Code != codePortTaken) {
			t.Error(port, "has another code:", err)
		}
	}
}

func TestCheckVPNDevices(t *testing.T) {
	a := ops.VPNDevice{PublicKey: vpnKeyA, Host: 2}
	if err := checkVPNDevices([]ops.VPNDevice{a, {PublicKey: vpnKeyB, Host: 3}}); err != nil {
		t.Error(err)
	}
	if checkVPNDevices([]ops.VPNDevice{a, {PublicKey: vpnKeyA, Host: 3}}) == nil || checkVPNDevices([]ops.VPNDevice{a, {PublicKey: vpnKeyB, Host: 2}}) == nil {
		t.Error("a device can push another one out")
	}
}

func TestVPNPortInRules(t *testing.T) {
	// The comment of a rule that a person wrote looks like the line of the VPN.
	rules, err := renderFirewall([]ops.FirewallRule{{Port: 4000, Protocol: "udp", Comment: "VPN of the panel"}}, []uint16{22}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const line = "\t\tudp dport 51820 accept comment \"VPN of the panel\"\n"
	open := withVPNPort(rules, 51820)
	if strings.Count(open, line) != 1 || strings.Index(open, line) > strings.Index(open, "dport 4000") {
		t.Error("the port isn't open:\n" + open)
	}
	if withVPNPort(open, 51820) != open {
		t.Error("it grows each time")
	}
	if moved := withVPNPort(open, 51999); strings.Contains(moved, "51820") || !strings.Contains(moved, "udp dport 51999 accept") {
		t.Error("the old port stays open")
	}
	if withVPNPort(open, 0) != rules {
		t.Error("closing it changes other rules")
	}
}

func TestVPNKey(t *testing.T) {
	server, err := newVPNServer(netip.MustParsePrefix("10.77.0.0/24"))
	if err != nil {
		t.Fatal(err)
	}
	if public, err := server.publicKey(); err != nil || public == server.PrivateKey || len(public) != 44 {
		t.Error(public, err)
	}
	for _, bad := range []string{"", "x", "AAAA"} {
		if _, err := (vpnServer{PrivateKey: bad}).publicKey(); err == nil {
			t.Errorf("%q is a key", bad)
		}
	}
}
