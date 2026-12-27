package render

import (
	"fmt"
	"net/netip"
	"slices"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/modules"
)

// ScriptRunner is the name that the runner for modules has among the packs. It uses the same units, but comes with the panel (ADR 032).
const ScriptRunner = modules.RunnerName

// Pack is what the units of an optional package depend on, see ADR 029.
type Pack struct {
	Name string
	// Resolvers are the DNS servers of this server, Server the addresses of the owner's own server. Of all addresses in the closed
	// networks the pack reaches only these.
	Resolvers, Server []netip.Addr
	// Own are the addresses of this server. Those that are public belong to no closed network.
	Own []netip.Addr
}

var packName = lazyre.New(`\A[a-z]{1,16}\z`)

func PackSocketUnit(name string) string  { return "bulwarkcp-pack-" + name + ".socket" }
func PackServiceUnit(name string) string { return "bulwarkcp-pack-" + name + "@.service" }

// PackInstances matches the service of every connection.
func PackInstances(name string) string { return "bulwarkcp-pack-" + name + "@*.service" }
func PackSocket(name string) string    { return "/run/bulwarkcp/pack-" + name + ".sock" }
func PackFolder(name string) string    { return "/usr/lib/bulwarkcp/packs/" + name }

// PackProgram never comes from the pack itself.
func PackProgram(name string) string {
	if name == ScriptRunner {
		return "/usr/lib/bulwarkcp/bulwarkcp-script"
	}
	return PackFolder(name) + "/bulwarkcp-pack-" + name
}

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

// Files is all that the process sees of the panel.
func (p Pack) Files() string {
	if p.Name == ScriptRunner { // the other programs of the panel are none of its business
		return PackProgram(p.Name)
	}
	return PackFolder(p.Name)
}

func (p Pack) Title() string {
	if p.Name == ScriptRunner {
		return "runner for modules"
	}
	return "pack " + p.Name
}

func (p Pack) Allowed() []netip.Addr { return sortedAddresses(slices.Concat(p.Resolvers, p.Server)) }

func (p Pack) Closed() []netip.Prefix { return validate.ClosedNetworks }

// OwnPublic: a connection to one of them never leaves the server, and the panel, databases and mail servers may listen there.
func (p Pack) OwnPublic() []netip.Addr {
	return slices.DeleteFunc(sortedAddresses(p.Own), func(a netip.Addr) bool {
		return slices.ContainsFunc(validate.ClosedNetworks, func(n netip.Prefix) bool { return n.Contains(a) })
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
