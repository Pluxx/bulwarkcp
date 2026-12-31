package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/vpn"
)

// warnings name what others on this server have in the way. The panel never changes their settings. They are hints: a look that fails
// stays without one.
func (k vpnKernel) warnings(ctx context.Context, state ops.VpnApplyIn, network netip.Prefix, routes []route, forwards bool) []string {
	out := []string{}
	if slices.ContainsFunc(otherNetworks(routes), network.Overlaps) {
		out = append(out, vpn.NetworkTaken)
	}
	if way, err := k.run(ctx, exec.Cmd{Bin: exec.IP, Args: []string{"-json", "route", "get", vpn.Address(network, vpn.FirstHost).String()}}); err == nil && !leadsToVPN(way) {
		out = append(out, vpn.OtherRoute)
	}
	list, err := k.run(ctx, exec.Cmd{Bin: exec.Nft, Args: []string{"--json", "--terse", "list", "chains"}})
	if err != nil {
		return out
	}
	open := regexp.MustCompile(fmt.Sprintf(`dport [^\n]*\b%d\b`, state.Port))
	if k.closed(ctx, list, "input", open.MatchString) {
		out = append(out, vpn.PortClosed)
	}
	if forwards && k.closed(ctx, list, "forward", func(rules string) bool { return strings.Contains(rules, `"`+vpn.Interface+`"`) }) {
		out = append(out, vpn.ForwardDropped)
	}
	return out
}

func leadsToVPN(answer string) bool {
	var ways []struct{ Dev string }
	return json.Unmarshal([]byte(answer), &ways) == nil && len(ways) > 0 && ways[0].Dev == vpn.Interface
}

type nftTable struct{ Family, Table string }

// closed reports whether a table of somebody else, such as ufw's, drops at this place what it doesn't know, and doesn't name the VPN.
func (k vpnKernel) closed(ctx context.Context, chains, hook string, knows func(rules string) bool) bool {
	for _, t := range closingTables(chains, hook) {
		rules, err := k.run(ctx, exec.Cmd{Bin: exec.Nft, Args: []string{"--stateless", "--terse", "list", "table", t.Family, t.Table}})
		if err == nil && !knows(rules) {
			return true
		}
	}
	return false
}

func closingTables(chains, hook string) (out []nftTable) {
	var list struct {
		Nftables []struct {
			Chain struct {
				nftTable
				Hook, Policy string
			}
		}
	}
	if json.Unmarshal([]byte(chains), &list) != nil {
		return nil
	}
	for _, entry := range list.Nftables {
		// An "ip6" table never sees a packet of the VPN, but one could connect to the port over IPv6.
		c := entry.Chain
		if c.Hook == hook && c.Policy == "drop" && !strings.HasPrefix(c.Table, "bulwarkcp") && (hook == "input" || c.Family != "ip6") {
			out = append(out, c.nftTable)
		}
	}
	return out
}
