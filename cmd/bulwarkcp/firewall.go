package main

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/vpn"
)

// alwaysOpen are the ports that every version of the firewall leaves open besides SSH. The last two are for DHCP, which has rules of its own.
var alwaysOpen = []string{"80/tcp", "443/tcp", "443/udp", "844/tcp", "68/udp", "546/udp"}

const useThePage = "Switch it on in the panel under Firewall: there the old rules come back unless you confirm."

// protect switches the firewall on. In the panel a person confirms that they still get in; here nobody may be there to do so, so anything
// doubtful leaves it off. A failure must not undo the rest of the setup.
func protect(ctx context.Context, p *panel, agent *ops.Client) {
	note, err := startFirewall(ctx, p, agent)
	if err != nil {
		note = fmt.Sprintf("The firewall is off, because this failed: %v\n%s", err, useThePage)
	}
	fmt.Println("\n" + note)
}

func startFirewall(ctx context.Context, p *panel, agent *ops.Client) (string, error) {
	shown, err := agent.FirewallShow(ctx, ops.FirewallShowIn{})
	if err != nil {
		return "", err
	}
	if shown.Ruleset != "" {
		return "The firewall is on already; its rules stay as they are.", nil
	}
	ssh, err := agent.SSHShow(ctx, ops.SSHShowIn{})
	if err != nil {
		return "", err
	}
	rules, err := jobs.WantedRules(ctx, p.st.Queries)
	if err != nil {
		return "", err
	}
	port, err := jobs.VPNPort(ctx, p.st.Queries)
	if err != nil {
		return "", err
	}
	if port != 0 { // the agent opens it by itself
		rules = append(rules, db.FirewallRule{Port: int64(port), Protocol: "udp"})
	}
	if doubt := lockOut(ssh, rules, metrics.Listeners("/"), metrics.ConnectedPorts("/"), hasVPN("/")); doubt != "" {
		return "The firewall is off: " + doubt + " " + useThePage, nil
	}
	token, err := jobs.LoadFirewall(ctx, p.st, agent, p.box, jobs.WantedRules)
	if err != nil {
		return "", err
	}
	if err := jobs.ConfirmFirewall(ctx, p.st, agent, token); err != nil {
		return "", err
	}
	open, err := agent.FirewallShow(ctx, ops.FirewallShowIn{})
	if err != nil {
		return "", err
	}
	note := "The firewall is on. Open from outside: SSH, web (80, 443), LDB (844)."
	if closed := closedPorts(metrics.Listeners("/"), jobs.SSHPorts(open.Ruleset), rules); len(closed) > 0 {
		note += "\nNo longer reachable from outside: " + strings.Join(closed, ", ") + ". Add a rule in the panel under Firewall for what should be."
	}
	return note, nil
}

// lockOut says why the person at the keyboard could lose their connection.
func lockOut(ssh ops.SSHShowOut, rules []db.FirewallRule, listeners []metrics.Listener, connected map[int]bool, vpn bool) string {
	ports := []int{}
	if ssh.Installed {
		ports = append(ports, ssh.Port)
	}
	if len(jobs.SSHSources(rules, ports)) > 0 {
		return "one of its rules limits who can sign in over SSH."
	}
	for _, closed := range closedPorts(listeners, ports, rules) {
		number, protocol, _ := strings.Cut(closed, "/")
		if port, _ := strconv.Atoi(number); protocol == "tcp" && connected[port] {
			return fmt.Sprintf("somebody is connected through port %d, which it would close.", port)
		} else if protocol == "udp" && (vpn || port == 500 || port == 4500) { // the last two are IPsec, which has no interface
			return fmt.Sprintf("this server seems to run a VPN, and it would close port %d/udp.", port)
		}
	}
	return ""
}

// hasVPN finds the interfaces of WireGuard, OpenVPN and the like. That of the panel is no doubt: its port opens together with the firewall.
func hasVPN(root string) bool {
	tunnels, _ := filepath.Glob(filepath.Join(root, "sys/class/net/*/tun_flags")) // the pattern is valid
	if len(tunnels) > 0 {
		return true
	}
	devices, _ := filepath.Glob(filepath.Join(root, "sys/class/net/*/uevent"))
	return slices.ContainsFunc(devices, func(file string) bool {
		if filepath.Base(filepath.Dir(file)) == vpn.Interface {
			return false
		}
		about, _ := os.ReadFile(file)
		return bytes.Contains(about, []byte("DEVTYPE=wireguard"))
	})
}

// closedPorts are those that programs open to other computers and that the firewall closes.
func closedPorts(listeners []metrics.Listener, ssh []int, rules []db.FirewallRule) []string {
	var out []string
	for _, l := range listeners {
		name := fmt.Sprintf("%d/%s", l.Port, l.Protocol)
		address, err := netip.ParseAddr(l.Address)
		if err != nil || address.IsLoopback() || slices.Contains(alwaysOpen, name) || l.Protocol == "tcp" && slices.Contains(ssh, l.Port) {
			continue
		}
		if slices.ContainsFunc(rules, func(r db.FirewallRule) bool {
			return r.Protocol == l.Protocol && int64(l.Port) >= r.Port && int64(l.Port) <= max(r.Port, r.PortEnd)
		}) {
			continue
		}
		out = append(out, name)
	}
	return slices.Compact(out)
}
