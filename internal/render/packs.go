package render

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
)

// Pack is what the units of an optional package depend on, see ADR 029.
type Pack struct {
	Name string
	// Resolvers are the DNS servers of this server, Server the addresses of the owner's own server. Of all addresses in the closed
	// networks the pack reaches only these.
	Resolvers, Server []netip.Addr
	// Own are the addresses of this server. Those that are public belong to no closed network.
	Own []netip.Addr
}

var packName = regexp.MustCompile(`\A[a-z]{1,16}\z`)

// closedToPacks: this server, its network, the metadata of cloud servers and every way to write such an address in IPv6.
var closedToPacks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("168.63.129.16/32"), netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("224.0.0.0/4"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"), netip.MustParsePrefix("::ffff:0:0/96"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"), netip.MustParsePrefix("fec0::/10"), netip.MustParsePrefix("ff00::/8"),
}

func PackSocketUnit(name string) string  { return "bulwarkcp-pack-" + name + ".socket" }
func PackServiceUnit(name string) string { return "bulwarkcp-pack-" + name + "@.service" }

// PackInstances matches the service of every connection.
func PackInstances(name string) string { return "bulwarkcp-pack-" + name + "@*.service" }
func PackSocket(name string) string    { return "/run/bulwarkcp/pack-" + name + ".sock" }
func PackFolder(name string) string    { return "/usr/lib/bulwarkcp/packs/" + name }

// PackProgram never comes from the pack itself.
func PackProgram(name string) string { return PackFolder(name) + "/bulwarkcp-pack-" + name }

// PackUnits renders the socket and the service that systemd starts for each connection.
func PackUnits(p Pack) ([]File, error) {
	if !packName.MatchString(p.Name) {
		return nil, fmt.Errorf("not the name of a pack: %q", p.Name)
	}
	for _, a := range slices.Concat(p.Resolvers, p.Server, p.Own) {
		if !a.IsValid() || a.Zone() != "" { // a zone may hold any text
			return nil, fmt.Errorf("not an address for a unit: %q", a)
		}
	}
	files := make([]File, 0, 2)
	for _, unit := range []struct{ name, template string }{{PackSocketUnit(p.Name), "pack-socket.tmpl"}, {PackServiceUnit(p.Name), "pack-service.tmpl"}} {
		text, err := execute(unit.template, p)
		if err != nil {
			return nil, err
		}
		files = append(files, File{Path: UnitDir + unit.name, Content: text, Mode: 0o644})
	}
	return files, nil
}

// The methods below are used by the templates.

func (p Pack) Socket() string  { return PackSocket(p.Name) }
func (p Pack) Program() string { return PackProgram(p.Name) }
func (p Pack) Folder() string  { return PackFolder(p.Name) }

func (p Pack) Allowed() []netip.Addr { return sortedAddresses(slices.Concat(p.Resolvers, p.Server)) }

func (p Pack) Closed() []netip.Prefix { return closedToPacks }

// OwnPublic: a connection to one of them never leaves the server, and the panel, databases and mail servers may listen there.
func (p Pack) OwnPublic() []netip.Addr {
	return slices.DeleteFunc(sortedAddresses(p.Own), func(a netip.Addr) bool {
		return slices.ContainsFunc(closedToPacks, func(n netip.Prefix) bool { return n.Contains(a) })
	})
}

func sortedAddresses(in []netip.Addr) []netip.Addr {
	out := make([]netip.Addr, 0, len(in))
	for _, a := range in {
		out = append(out, a.Unmap())
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out)
}
