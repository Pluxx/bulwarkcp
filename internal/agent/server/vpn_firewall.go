package server

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/vpn"
)

// The rules of the VPN limit devices to a few ports while the panel's firewall is off. They are stored that way; whoever loads or removes
// the firewall tells them in the same step, so there is no moment in which nobody decides about the ports.
const (
	vpnSwitch = "add table inet bulwarkcp_vpn\nadd set inet bulwarkcp_vpn firewall { type ifname; }\n"
	removeVPN = "add table inet bulwarkcp_vpn\ndelete table inet bulwarkcp_vpn\n"
)

// vpnFollows is what the rules of the VPN have to know about the firewall, or nothing without a VPN.
func vpnFollows(firewall bool) string {
	switch {
	case !exists(render.VPNRulesPath):
		return ""
	case firewall:
		return vpnSwitch + `add element inet bulwarkcp_vpn firewall { "` + vpn.Interface + `" }` + "\n"
	}
	return vpnSwitch + "flush set inet bulwarkcp_vpn firewall\n"
}

// followFirewall is for the moments in which the tables were loaded one after the other. The caller holds the lock of the firewall.
func followFirewall(ctx context.Context, nft nftRunner) error {
	if !exists(render.VPNRulesPath) {
		return nil
	}
	on, err := hasFirewall(ctx, nft)
	if err != nil {
		return err // the stored rules are the stricter ones
	}
	if _, err := nft(ctx, vpnFollows(on), "-f", "-"); err != nil {
		return fmt.Errorf("fit the rules of the VPN to the firewall: %w", err)
	}
	return nil
}

const vpnPortMark = ` accept comment "VPN of the panel"`

// The lines that come before the one that opens the port: in the firewall, and in the blocked networks. Somebody abroad could lock
// themselves out otherwise, and WireGuard answers no stranger.
var vpnPortAfter = []string{"\t\tudp dport 443 accept comment \"HTTP/3\"\n", "\t\tip6 saddr fe80::/10 accept\n"}

// withVPNPort opens this port, and no other one of an earlier VPN, in rules that this package has rendered, also in an older version.
func withVPNPort(rules string, port int) string {
	var out strings.Builder
	after := false
	for line := range strings.Lines(rules) {
		if after && strings.HasPrefix(line, "\t\tudp dport ") && strings.HasSuffix(line, vpnPortMark+"\n") {
			continue
		}
		out.WriteString(line)
		if after = slices.Contains(vpnPortAfter, line); after && port > 0 {
			fmt.Fprintf(&out, "\t\tudp dport %d%s\n", port, vpnPortMark)
		}
	}
	return out.String()
}

// openVPNPort brings the stored rules in line with the port, and loads them again if that changed something. 0 closes it. The caller
// holds the lock of the firewall.
func openVPNPort(ctx context.Context, nft nftRunner, port int, enabled func(unit string) bool) error {
	changed := false
	for _, path := range []string{firewallRules, blocksFile} {
		rules, err := os.ReadFile(path)
		if err != nil {
			if err = ignoreMissing(err); err != nil {
				return err
			}
			continue
		}
		next := withVPNPort(string(rules), port)
		if next == string(rules) {
			continue
		}
		if err := fsx.WriteFile(path, []byte(next), 0o600, 0); err != nil {
			return fmt.Errorf("save the port of the VPN: %w", err)
		}
		changed = true
	}
	pending, err := readPending()
	if err != nil {
		return err
	}
	if pending != nil {
		if next := withVPNPort(pending.Rules, port); next != pending.Rules {
			pending.Rules, changed = next, true
			if err := writePending(*pending); err != nil {
				return err
			}
		}
	}
	if !changed {
		return nil
	}
	return firewallAgain(ctx, nft, enabled)
}
