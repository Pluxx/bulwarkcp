package server

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/sshports"
	"bulwarkcp/internal/vpn"
)

// This part runs in the network of the server, as a helper: at boot through a unit, otherwise in a unit of the agent. "vpn-up" can be
// repeated at any time and then puts right what others have changed; "vpn-show" changes nothing.
const (
	vpnLock = "/run/bulwarkcp-vpn.lock"
	// vpnForwarding names the interfaces whose forwarding the VPN has switched on. Like the settings themselves, it is gone after a restart.
	vpnForwarding = "/run/bulwarkcp-vpn.forwarding"

	forwardAll = "/proc/sys/net/ipv4/ip_forward"
	routeTable = "/proc/net/route"
	vpnDevice  = "/sys/class/net/" + vpn.Interface
	// vpnRule comes before the rules of servers with several addresses, which choose the way by the source of a packet.
	vpnRule = "77"
)

var vpnSandbox = []string{
	"CapabilityBoundingSet=CAP_NET_ADMIN", "NoNewPrivileges=yes", "ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes",
}

var vpnWrites = append([]string{"ReadWritePaths=/etc/bulwarkcp/firewall /run"}, vpnSandbox...)

func init() {
	Helpers["vpn-show"] = func([]string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		report, err := serverVPN().show(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	// Long before the network is there, so that no site can take the port. Without a VPN there is nothing to do.
	Helpers["vpn-early"] = func([]string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		unlock, err := lockVPN()
		if err != nil {
			return err
		}
		defer unlock()
		return serverVPN().early(ctx)
	}
	// Shuts out the devices that aren't in the record any more, whatever else is wrong with the VPN.
	Helpers["vpn-sync"] = func([]string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		unlock, err := lockVPN()
		if err != nil {
			return err
		}
		defer unlock()
		return serverVPN().sync(ctx)
	}
	Helpers["vpn-up"] = func(args []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		unlock, err := lockVPN()
		if err != nil {
			return err
		}
		defer unlock()
		report, err := serverVPN().up(ctx)
		if err != nil || !slices.Contains(args, "report") {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	// Also for the removal of the package.
	Helpers["vpn-down"] = func([]string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		unlock, err := lockVPN()
		if err != nil {
			return err
		}
		defer unlock()
		return serverVPN().down(ctx)
	}
}

func lockVPN() (unlock func(), err error) {
	f, err := os.OpenFile(vpnLock, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock the VPN: %w", err)
	}
	return func() { f.Close() }, nil
}

// vpnReport is what the agent, which has no network of its own, can't see.
type vpnReport struct {
	Up        bool               `json:"up"`
	Warnings  []string           `json:"warnings"`
	Addresses []netip.Addr       `json:"addresses"`
	Mapped    []netip.Addr       `json:"mapped"`
	Peers     map[string]vpnPeer `json:"peers"` // by public key
}

type vpnPeer struct{ Handshake, Received, Sent int64 }

// vpnKernel is replaced in tests.
type vpnKernel struct {
	run   func(ctx context.Context, c exec.Cmd) (string, error)
	rules func(ctx context.Context, port int, file render.File) error
	unload,
	forget func(ctx context.Context) error
	read  func(path string) string
	write func(path, value string) error
	state func() (*ops.VpnApplyIn, *vpnServer, error)
}

func serverVPN() vpnKernel {
	return vpnKernel{
		run: exec.Run, rules: loadVPNRules, unload: unloadVPNRules,
		forget: func(context.Context) error { return ignoreMissing(os.Remove(vpnForwarding)) },
		read: func(path string) string {
			text, _ := os.ReadFile(path) // what isn't there is empty
			return strings.TrimSpace(string(text))
		},
		write: func(path, value string) error {
			if path == vpnForwarding {
				return fsx.WriteFile(path, []byte(value+"\n"), 0o644, 0)
			}
			return os.WriteFile(path, []byte(value), 0) //nolint:forbidigo,gosec // a setting of the kernel
		},
		state: func() (*ops.VpnApplyIn, *vpnServer, error) {
			state, err1 := readVPN()
			server, err2 := readVPNServer()
			return state, server, errors.Join(err1, err2)
		},
	}
}

func loadVPNRules(ctx context.Context, port int, file render.File) error {
	unlock, err := lockFirewall()
	if err != nil {
		return err
	}
	defer unlock()
	var tx fsx.Txn
	if err := writeRendered(&tx, file); err != nil {
		return err
	}
	on, err := hasFirewall(ctx, directNft)
	if err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if _, err := directNft(ctx, file.Content+vpnFollows(on), "-f", "-"); err != nil {
		return errors.Join(fmt.Errorf("load the rules of the VPN: %w", err), tx.Rollback())
	}
	tx.Commit()
	return openVPNPort(ctx, directNft, port, unitEnabled(ctx))
}

func unloadVPNRules(ctx context.Context) error {
	unlock, err := lockFirewall()
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := directNft(ctx, removeVPN, "-f", "-"); err != nil {
		return fmt.Errorf("remove the rules of the VPN: %w", err)
	}
	return errors.Join(ignoreMissing(os.Remove(render.VPNRulesPath)), openVPNPort(ctx, directNft, 0, unitEnabled(ctx)))
}

func (k vpnKernel) up(ctx context.Context) (vpnReport, error) {
	state, server, err := k.state()
	if err != nil {
		return vpnReport{}, err
	}
	if state == nil || server == nil {
		return vpnReport{}, errors.New("there is no VPN")
	}
	if err := k.bringUp(ctx, *state, *server); err != nil {
		return vpnReport{}, err
	}
	return k.look(ctx, *state, *server)
}

// early needs no network, and nothing is forwarded yet. The rules are loaded by then.
func (k vpnKernel) early(ctx context.Context) error {
	state, server, err := k.state()
	if err != nil || state == nil || server == nil {
		return err
	}
	return k.connect(ctx, *state, *server)
}

// sync changes nothing but the devices. While the interface isn't there, nobody has to be shut out.
func (k vpnKernel) sync(ctx context.Context) error {
	state, server, err := k.state()
	if err != nil || state == nil || server == nil || k.read(vpnDevice+"/ifindex") == "" {
		return err
	}
	return k.configure(ctx, *state, *server)
}

// show reports how things are.
func (k vpnKernel) show(ctx context.Context) (vpnReport, error) {
	state, server, err := k.state()
	if err != nil {
		return vpnReport{}, err
	}
	if state == nil || server == nil || k.read(vpnDevice+"/ifindex") == "" {
		return vpnReport{Warnings: []string{}, Addresses: publicAddresses()}, nil
	}
	return k.look(ctx, *state, *server)
}

func (k vpnKernel) look(ctx context.Context, state ops.VpnApplyIn, server vpnServer) (report vpnReport, err error) {
	routes := parseRoutes(k.read(routeTable))
	uplink, forwards := defaultRoute(routes), len(onwardDevices(state)) > 0
	connected := k.read(vpnDevice+"/carrier") == "1" // unreadable while the interface is down
	report.Up = connected && (!forwards || k.read(forwardingOf(uplink)) == "1" && k.read(forwardingOf(vpn.Interface)) == "1")
	report.Warnings = k.warnings(ctx, state, server.Network, routes, forwards)
	report.Addresses = publicAddresses()
	report.Mapped = mappedAddresses(state.Addresses, report.Addresses)
	report.Peers, err = k.peers(ctx)
	return report, err
}

// bringUp: first the rules, then the interface, then forwarding, so that nothing gets through without rules.
func (k vpnKernel) bringUp(ctx context.Context, state ops.VpnApplyIn, server vpnServer) error {
	onwards, uplink := onwardDevices(state), defaultRoute(parseRoutes(k.read(routeTable)))
	if len(onwards) == 0 || uplink == "" { // before the rules that keep others from using it
		if err := k.forward(ctx, ""); err != nil {
			return err
		}
	}
	wanted := render.VPNRules{Network: server.Network, Everything: onwards, SSH: sshports.Read(), Mapped: mappedAddresses(state.Addresses, publicAddresses())}
	if len(onwards) > 0 && k.read(forwardAll) != "1" {
		wanted.Uplinks = k.ownUplinks(uplink)
	}
	rules, err := render.VPNRulesFile(wanted)
	if err != nil {
		return err
	}
	if err := k.rules(ctx, state.Port, rules); err != nil {
		return err
	}
	if err := k.connect(ctx, state, server); err != nil {
		return err
	}
	if len(onwards) == 0 {
		return nil
	}
	if uplink == "" {
		return errors.New("this server has no way to the internet over IPv4, so devices can't use it for theirs")
	}
	return k.forward(ctx, uplink)
}

// ownUplinks forward for the VPN alone: the one from before, until it is switched off, and the one from now on, unless somebody else has
// switched it on.
func (k vpnKernel) ownUplinks(uplink string) []string {
	ours := strings.Fields(k.read(vpnForwarding))
	if uplink != "" && !slices.Contains(ours, uplink) && k.read(forwardingOf(uplink)) != "1" {
		ours = append(ours, uplink)
	}
	return ours
}

// down goes the other way round. It also works after half of an attempt.
func (k vpnKernel) down(ctx context.Context) error {
	if err := k.forward(ctx, ""); err != nil {
		return err
	}
	if k.read(vpnDevice+"/ifindex") != "" {
		if _, err := k.run(ctx, exec.Cmd{Bin: exec.IP, Args: []string{"link", "delete", "dev", vpn.Interface}}); err != nil {
			return fmt.Errorf("remove the interface of the VPN: %w", err)
		}
	}
	if _, server, err := k.state(); err == nil && server != nil {
		_, _ = k.run(ctx, exec.Cmd{Bin: exec.IP, Args: vpnRuleArgs("del", server.Network)}) // fails when it was never there
	}
	return k.unload(ctx)
}

func onwardDevices(state ops.VpnApplyIn) (hosts []int) {
	if !state.Internet {
		return nil
	}
	for _, d := range state.Devices {
		if d.Everything {
			hosts = append(hosts, d.Host)
		}
	}
	return hosts
}

func vpnRuleArgs(what string, network netip.Prefix) []string {
	return []string{"rule", what, "to", network.String(), "lookup", "main", "priority", vpnRule}
}

// connect makes the interface or changes the one that is there, without interrupting other devices. If that fails, it is made anew, unless
// it should have moved to another port: it still holds the old one, which would be free for a site before the old settings are back.
func (k vpnKernel) connect(ctx context.Context, state ops.VpnApplyIn, server vpnServer) error {
	was := k.read(vpnDevice+"/ifindex") != ""
	held := ""
	if was {
		held, _ = k.run(ctx, exec.Cmd{Bin: exec.Wg, Args: []string{"show", vpn.Interface, "listen-port"}})
	}
	err := k.setUp(ctx, state, server)
	if err == nil || !was || strings.TrimSpace(held) != strconv.Itoa(state.Port) {
		return err
	}
	if _, gone := k.run(ctx, exec.Cmd{Bin: exec.IP, Args: []string{"link", "delete", "dev", vpn.Interface}}); gone != nil {
		return errors.Join(err, gone)
	}
	return k.setUp(ctx, state, server)
}

func (k vpnKernel) setUp(ctx context.Context, state ops.VpnApplyIn, server vpnServer) (err error) {
	if k.read(vpnDevice+"/ifindex") == "" {
		if _, err := k.run(ctx, exec.Cmd{Bin: exec.IP, Args: []string{"link", "add", "dev", vpn.Interface, "type", "wireguard"}}); err != nil {
			return noWireGuard(err)
		}
		defer func() {
			if err != nil {
				undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				defer cancel()
				_, undone := k.run(undo, exec.Cmd{Bin: exec.IP, Args: []string{"link", "delete", "dev", vpn.Interface}})
				err = errors.Join(err, undone)
			}
		}()
	}
	if err := k.configure(ctx, state, server); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"address", "replace", vpn.Server(server.Network).String() + "/24", "dev", vpn.Interface},
		{"link", "set", "dev", vpn.Interface, "mtu", strconv.Itoa(vpn.MTU), "up"},
	} {
		if _, err := k.run(ctx, exec.Cmd{Bin: exec.IP, Args: args}); err != nil {
			return fmt.Errorf("set up the interface of the VPN: %w", err)
		}
	}
	// Only so that IPv6 can be refused at once. A server without IPv6 stays silent instead.
	_, _ = k.run(ctx, exec.Cmd{Bin: exec.IP, Args: []string{"address", "replace", vpn.Server6(server.Network).String() + "/64", "dev", vpn.Interface, "nodad"}})
	if _, err := k.run(ctx, exec.Cmd{Bin: exec.IP, Args: vpnRuleArgs("add", server.Network)}); err != nil && !strings.Contains(err.Error(), "File exists") {
		return fmt.Errorf("choose the way of answers to devices: %w", err)
	}
	return nil
}

func (k vpnKernel) configure(ctx context.Context, state ops.VpnApplyIn, server vpnServer) error {
	peers := make([]render.VPNPeer, len(state.Devices))
	for i, d := range state.Devices {
		peers[i] = render.VPNPeer{PublicKey: d.PublicKey, PresharedKey: d.PresharedKey, Host: d.Host}
	}
	settings, err := render.WireGuard(server.PrivateKey, state.Port, server.Network, peers)
	if err != nil {
		return err
	}
	// The keys go through stdin: every user can read the arguments of a process.
	if _, err := k.run(ctx, exec.Cmd{Bin: exec.Wg, Args: []string{"syncconf", vpn.Interface, "/dev/stdin"}, Stdin: strings.NewReader(settings)}); err != nil {
		return fmt.Errorf("set up WireGuard: %w", err)
	}
	return nil
}

func noWireGuard(err error) error {
	text := err.Error()
	if strings.Contains(text, "Unknown device type") || strings.Contains(text, "not supported") {
		return errors.New("the kernel of this server has no WireGuard. Those of Ubuntu and Debian have it, but some providers use a kernel of their own, above all for containers")
	}
	return fmt.Errorf("add the interface of the VPN: %w", err)
}

func forwardingOf(name string) string { return "/proc/sys/net/ipv4/conf/" + name + "/forwarding" }

// forward lets packets pass between the VPN and this interface alone; "" ends it. What somebody else has switched on stays as it is.
func (k vpnKernel) forward(ctx context.Context, uplink string) error {
	shared, ours := k.read(forwardAll) == "1", strings.Fields(k.read(vpnForwarding))
	for _, name := range ours {
		if name != uplink && !shared && k.read(forwardingOf(name)) == "1" {
			if err := k.write(forwardingOf(name), "0"); err != nil {
				return fmt.Errorf("switch off forwarding of %s: %w", name, err)
			}
		}
	}
	if uplink == "" {
		if !shared && k.read(forwardingOf(vpn.Interface)) == "1" {
			if err := k.write(forwardingOf(vpn.Interface), "0"); err != nil {
				return fmt.Errorf("switch off forwarding of the VPN: %w", err)
			}
		}
		return k.forget(ctx)
	}
	if !slices.Contains(ours, uplink) { // the note of an interface that is off now
		if err := k.forget(ctx); err != nil {
			return err
		}
	}
	for _, name := range []string{vpn.Interface, uplink} {
		if k.read(forwardingOf(name)) == "1" {
			continue
		}
		if name == uplink { // first the note: without it nobody would switch it off again
			if err := k.write(vpnForwarding, uplink); err != nil {
				return fmt.Errorf("remember the forwarding of %s: %w", name, err)
			}
		}
		if err := k.write(forwardingOf(name), "1"); err != nil {
			return fmt.Errorf("switch on forwarding of %s: %w", name, err)
		}
	}
	return nil
}

type route struct {
	device string
	to     netip.Prefix
	metric int
}

// parseRoutes reads /proc/net/route, where addresses are written in the order of the processor.
func parseRoutes(table string) (out []route) {
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) < 8 {
			continue
		}
		to, err1 := routeAddress(f[1])
		mask, err2 := routeAddress(f[7])
		metric, err3 := strconv.Atoi(f[6])
		if err1 != nil || err2 != nil || err3 != nil {
			continue // the line with the names
		}
		bits, _ := net.IPMask(mask.AsSlice()).Size()
		out = append(out, route{device: f[0], to: netip.PrefixFrom(to, bits), metric: metric})
	}
	return out
}

func routeAddress(text string) (netip.Addr, error) {
	raw, err := hex.DecodeString(text)
	if err != nil || len(raw) != 4 {
		return netip.Addr{}, errors.New("not an address")
	}
	var a [4]byte
	binary.NativeEndian.PutUint32(a[:], binary.BigEndian.Uint32(raw))
	return netip.AddrFrom4(a), nil
}

// defaultRoute is the interface that leads to the internet.
func defaultRoute(routes []route) string {
	best := route{metric: -1}
	for _, r := range routes {
		if r.to.Bits() == 0 && r.device != vpn.Interface && (best.metric < 0 || r.metric < best.metric) {
			best = r
		}
	}
	return best.device
}

// otherNetworks are those that the server reaches without the VPN.
func otherNetworks(routes []route) (out []netip.Prefix) {
	for _, r := range routes {
		if r.to.Bits() > 0 && r.device != vpn.Interface {
			out = append(out, r.to)
		}
	}
	return out
}

// mappedAddresses are those that don't stand on an interface of this server.
func mappedAddresses(known []string, own []netip.Addr) (out []netip.Addr) {
	for _, text := range known {
		if a, err := netip.ParseAddr(text); err == nil && !slices.Contains(own, a) && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

func publicAddresses() []netip.Addr {
	found, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(reachableAddresses(found), func(a netip.Addr) bool { return !vpn.Public(a) })
}

// peers asks for the two lists that hold no key but the public one. The address a device comes from isn't asked at all.
func (k vpnKernel) peers(ctx context.Context) (map[string]vpnPeer, error) {
	out := map[string]vpnPeer{}
	for _, what := range []string{"latest-handshakes", "transfer"} {
		text, err := k.run(ctx, exec.Cmd{Bin: exec.Wg, Args: []string{"show", vpn.Interface, what}})
		if err != nil {
			return nil, fmt.Errorf("ask for the devices of the VPN: %w", err)
		}
		addPeers(out, text)
	}
	return out, nil
}

func addPeers(out map[string]vpnPeer, text string) {
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		p := out[f[0]]
		first, _ := strconv.ParseInt(f[1], 10, 64)
		if len(f) == 2 {
			p.Handshake = first
		} else {
			p.Received = first
			p.Sent, _ = strconv.ParseInt(f[2], 10, 64)
		}
		out[f[0]] = p
	}
}
