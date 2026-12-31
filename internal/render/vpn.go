package render

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/vpn"
)

const (
	// VPNRulesUnit loads the rules and takes the port before anything else runs, VPNUnit does the rest once the network is there.
	VPNRulesUnit = "bulwarkcp-vpn-rules.service"
	VPNUnit      = "bulwarkcp-vpn.service"
	VPNRulesPath = ConfigDir + "firewall/vpn.nft"
	// VPNDropIn comes before 50-bulwarkcp.conf by its name.
	VPNDropIn = NftablesDropInDir + "/40-bulwarkcp-vpn.conf"
)

// interfaceName: Linux allows nearly everything, also quotes and the "*" of nftables.
var interfaceName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._@:-]{0,14}$`)

// VPNRules describes who may talk to whom through the VPN.
type VPNRules struct {
	Network netip.Prefix
	// Everything are the numbers of the devices that reach the internet through the server; empty: nothing is forwarded.
	Everything []int
	SSH        []int
	// Mapped are public addresses that somebody in front of this server maps to it. A device asks for the panel there, by its usual name.
	Mapped []netip.Addr
	// Uplinks are the interfaces that forward for the VPN alone: none while somebody else has switched on forwarding for the whole server, two
	// while the default route changes.
	Uplinks []string
}

// VPNRulesFile renders the rules for a server whose firewall is off: that is the stricter case, and the only one that is stored.
func VPNRulesFile(r VPNRules) (File, error) {
	if _, err := vpn.ParseNetwork(r.Network.String()); err != nil {
		return File{}, err
	}
	addresses := []string{}
	for _, host := range slices.Sorted(slices.Values(r.Everything)) {
		if host < vpn.FirstHost || host >= vpn.FirstHost+vpn.MaxDevices {
			return File{}, errors.New("not the number of a device: " + strconv.Itoa(host))
		}
		addresses = append(addresses, vpn.Address(r.Network, host).String())
	}
	uplinks := []string{}
	for _, name := range r.Uplinks {
		if !interfaceName.MatchString(name) {
			return File{}, fmt.Errorf("the VPN can't use a network interface with the name %q", name)
		}
		uplinks = append(uplinks, `"`+name+`"`)
	}
	ports := []string{}
	for _, p := range slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(r.SSH), 80, 443, validate.LDBPort)))) {
		if p < 1 || p > 65535 {
			return File{}, errors.New("not a port: " + strconv.Itoa(p))
		}
		ports = append(ports, strconv.Itoa(p))
	}
	mapped := []string{}
	for _, a := range r.Mapped {
		if !a.Is4() || !vpn.Public(a) {
			return File{}, fmt.Errorf("not a public IPv4 address: %s", a)
		}
		mapped = append(mapped, a.String())
	}
	content, err := execute("vpn.tmpl", map[string]any{
		"Interface": vpn.Interface, "Network": r.Network, "Network6": vpn.Network6(r.Network), "Server": vpn.Server(r.Network),
		"Closed": ofFamily(validate.ClosedNetworks, true), "Everything": strings.Join(addresses, ", "), "Ports": strings.Join(ports, ", "), "Uplinks": strings.Join(uplinks, ", "), "Mapped": strings.Join(mapped, ", "), "LDB": validate.LDBPort,
	})
	return File{Path: VPNRulesPath, Content: content, Mode: 0o600}, err
}

// VPNUnits are there only while there is a VPN.
func VPNUnits() ([]File, error) {
	return renderAll([]item{
		{true, "vpn-rules-service.tmpl", File{Path: UnitDir + VPNRulesUnit}},
		{true, "vpn-service.tmpl", File{Path: UnitDir + VPNUnit}},
		{true, "vpn-nftables.tmpl", File{Path: VPNDropIn}},
	}, nil)
}

// VPNPeer is a device as the kernel knows it.
type VPNPeer struct {
	PublicKey, PresharedKey string
	Host                    int
}

// WireGuard is what "wg syncconf" reads. Each device gets exactly its own addresses, so none can pretend to be another one.
func WireGuard(privateKey string, port int, network netip.Prefix, peers []VPNPeer) (string, error) {
	if validate.WireGuardKey(privateKey) != nil || port < 1 || port > 65535 {
		return "", errors.New("not the settings of a VPN")
	}
	var b strings.Builder
	b.WriteString("[Interface]\nPrivateKey = " + privateKey + "\nListenPort = " + strconv.Itoa(port) + "\n")
	for _, p := range peers {
		if validate.WireGuardKey(p.PublicKey) != nil || validate.WireGuardKey(p.PresharedKey) != nil || p.Host < vpn.FirstHost || p.Host >= vpn.FirstHost+vpn.MaxDevices {
			return "", errors.New("not a device of the VPN")
		}
		b.WriteString("\n[Peer]\nPublicKey = " + p.PublicKey + "\nPresharedKey = " + p.PresharedKey +
			"\nAllowedIPs = " + vpn.Address(network, p.Host).String() + "/32, " + vpn.Address6(network, p.Host).String() + "/128\n")
	}
	return b.String(), nil
}
