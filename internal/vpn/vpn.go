// Package vpn holds what the agent and the panel must agree on about the VPN: names, addresses and the file for a device. See ADR 052.
package vpn

import (
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/validate"
)

const (
	Interface   = "bcp-vpn"
	DefaultPort = 51820
	DefaultDNS  = "9.9.9.9" // Quad9
	// Owner names it in messages about a port that is taken.
	Owner = "the VPN"

	// The server has the first address of the network.
	serverHost = 1
	FirstHost  = 2
	MaxDevices = 50
	// MTU fits into every network that carries IPv6, also into those of hotels and trains.
	MTU = 1280
)

// Warnings are the fixed words of vpn.apply and vpn.status.
const (
	ForwardDropped = "forward_dropped" // another firewall keeps devices from the internet
	PortClosed     = "port_closed"     // another firewall closes the port
	NetworkTaken   = "network_taken"   // the server has another network with these addresses
	OtherRoute     = "other_route"     // answers to devices leave through another interface
)

// Address is that of a device, or of the server.
func Address(network netip.Prefix, host int) netip.Addr {
	a := network.Masked().Addr().As4()
	a[3] = byte(host) //nolint:gosec // 1 to 51
	return netip.AddrFrom4(a)
}

func Server(network netip.Prefix) netip.Addr { return Address(network, serverHost) }

// Network6 belongs to the IPv4 network. The addresses in it only serve to refuse IPv6 at once, so they need not be random.
func Network6(network netip.Prefix) netip.Prefix {
	four := network.Masked().Addr().As4()
	return netip.PrefixFrom(netip.AddrFrom16([16]byte{0xfd, 0x62, 0x63, 0x70, 0x76, 0x6e, four[1], four[2]}), 64)
}

func Address6(network netip.Prefix, host int) netip.Addr {
	a := Network6(network).Addr().As16()
	a[15] = byte(host) //nolint:gosec // 1 to 51
	return netip.AddrFrom16(a)
}

func Server6(network netip.Prefix) netip.Addr { return Address6(network, serverHost) }

// ParseNetwork refuses what isn't a private /24.
func ParseNetwork(text string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(text)
	if err != nil {
		return p, err
	}
	if !p.Addr().Is4() || p.Bits() != 24 || p != p.Masked() || !p.Addr().IsPrivate() {
		return p, errors.New("not a private /24 network")
	}
	return p, nil
}

// FreeNetwork is the first private /24 that overlaps nothing the server already knows.
func FreeNetwork(taken []netip.Prefix) (netip.Prefix, bool) {
	for _, second := range []byte{77, 177} {
		for third := range 256 {
			p := netip.PrefixFrom(netip.AddrFrom4([4]byte{10, second, byte(third), 0}), 24) //nolint:gosec // below 256
			if !slices.ContainsFunc(taken, p.Overlaps) {
				return p, true
			}
		}
	}
	return netip.Prefix{}, false
}

// FreeHost is the lowest number that no device has.
func FreeHost(used []int) (int, bool) {
	for host := FirstHost; host < FirstHost+MaxDevices; host++ {
		if !slices.Contains(used, host) {
			return host, true
		}
	}
	return 0, false
}

// Client is all that the file for a device is made of. Programs that read it can also run commands from it, so nothing in it is free text.
type Client struct {
	PrivateKey, PresharedKey, ServerKey string
	Network                             netip.Prefix
	Host                                int
	Everything                          bool
	DNS                                 []netip.Addr
	Endpoint                            string // name or address
	Port                                int
	ServerAddresses                     []netip.Addr // the public ones
}

// File is what the app of WireGuard reads.
func (c Client) File() (string, error) {
	for _, key := range []string{c.PrivateKey, c.PresharedKey, c.ServerKey} {
		if validate.WireGuardKey(key) != nil {
			return "", errors.New("not a key of WireGuard")
		}
	}
	if err := validate.DomainOrIP(c.Endpoint); err != nil {
		return "", err
	}
	if c.Host < FirstHost || c.Host >= FirstHost+MaxDevices || c.Port < 1 || c.Port > 65535 || !c.Network.IsValid() {
		return "", errors.New("not a device of the VPN")
	}
	lines := []string{
		"[Interface]", "PrivateKey = " + c.PrivateKey,
		"Address = " + Address(c.Network, c.Host).String() + "/32, " + Address6(c.Network, c.Host).String() + "/128",
	}
	if c.Everything && len(c.DNS) > 0 {
		lines = append(lines, "DNS = "+joinAddresses(c.DNS))
	}
	lines = append(lines, "MTU = "+strconv.Itoa(MTU), "", "[Peer]", "PublicKey = "+c.ServerKey, "PresharedKey = "+c.PresharedKey,
		"AllowedIPs = "+c.allowed(), "Endpoint = "+hostPort(c.Endpoint, c.Port), "PersistentKeepalive = 25", "")
	return strings.Join(lines, "\n"), nil
}

// allowed has the IPv6 addresses, too: the server refuses them in the tunnel, so that programs take IPv4 and nothing goes past it.
func (c Client) allowed() string {
	if c.Everything {
		return "0.0.0.0/0, ::/0"
	}
	parts := []string{Server(c.Network).String() + "/32"}
	for _, a := range c.ServerAddresses {
		if Public(a) {
			parts = append(parts, netip.PrefixFrom(a, a.BitLen()).String())
		}
	}
	return strings.Join(parts, ", ")
}

// Public addresses are those that the internet can reach.
func Public(a netip.Addr) bool {
	return a.IsValid() && a.Zone() == "" && !a.Is4In6() && a.IsGlobalUnicast() &&
		!slices.ContainsFunc(validate.ClosedNetworks, func(n netip.Prefix) bool { return n.Contains(a) })
}

func hostPort(host string, port int) string {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + strconv.Itoa(port)
}

func joinAddresses(list []netip.Addr) string {
	texts := make([]string, len(list))
	for i, a := range list {
		texts[i] = a.String()
	}
	return strings.Join(texts, ", ")
}

// ParseDNS accepts up to two public IPv4 addresses: private ones and IPv6 don't get through the tunnel.
func ParseDNS(text string) ([]netip.Addr, error) {
	var out []netip.Addr
	for field := range strings.SplitSeq(text, ",") {
		a, err := netip.ParseAddr(strings.TrimSpace(field))
		if err != nil || !a.Is4() || !Public(a) {
			return nil, errors.New("not a public IPv4 address")
		}
		out = append(out, a)
	}
	if len(out) > 2 {
		return nil, errors.New("more than two addresses")
	}
	return out, nil
}
