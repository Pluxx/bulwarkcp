package render

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/vpn"
)

const (
	LocalPortsUnit = "bulwarkcp-local-ports.service"
	LocalPortsPath = ConfigDir + "firewall/local.nft"
	// NftablesDropInDir extends Ubuntu's nftables.service.
	NftablesDropInDir = UnitDir + "nftables.service.d"
)

// UIDRange includes both ends.
type UIDRange struct{ First, Last int }

type OwnedPort struct {
	UID      int
	Protocol string
	Port     int
}

// LocalPorts describes who on this server may talk to which port.
type LocalPorts struct {
	Sites  []UIDRange
	Stacks []UIDRange // with their sub-UIDs
	// Builds are the users that build images from somebody else's code, with their sub-UIDs.
	Builds []UIDRange
	// Workspaces are the users of coding agents: they reach the internet, public websites and their own programs.
	Workspaces []int
	Ports      []OwnedPort
	// Loopback are the ports of stacks that only this server may reach.
	Loopback []OwnedPort
	// StorageGID is the group of root's processes that talk to backup storages; 0: there are none.
	StorageGID int
	// Reviewer runs the second model that reads code of workspaces, with the internet and nothing else; 0: there is none.
	Reviewer int
	// SSH has the ports of sshd, also those of a change that waits.
	SSH []int
	// VPN is the port of the VPN; 0: there is none.
	VPN int
}

func (p LocalPorts) Tenants() []UIDRange { return mergeRanges(slices.Concat(p.Sites, p.Stacks)) }

// ClosedToStorage4 and 6 are what validate keeps backups away from.
func (p LocalPorts) ClosedToStorage4() string { return ofFamily(validate.ClosedToStorage, true) }
func (p LocalPorts) ClosedToStorage6() string { return ofFamily(validate.ClosedToStorage, false) }

// ClosedToFetch4 and 6 are what no program with access to the internet alone may reach.
func (p LocalPorts) ClosedToFetch4() string { return ofFamily(validate.ClosedNetworks, true) }
func (p LocalPorts) ClosedToFetch6() string { return ofFamily(validate.ClosedNetworks, false) }

// ReviewHost and ReviewPort are all of this server that the reviewer reaches: itself.
func (p LocalPorts) ReviewHost() string { return validate.ReviewHost }
func (p LocalPorts) ReviewPort() int    { return validate.ReviewPort }

func ofFamily(networks []netip.Prefix, v4 bool) string {
	var out []string
	for _, n := range networks {
		if n.Addr().Is4() == v4 {
			out = append(out, n.String())
		}
	}
	return strings.Join(out, ", ")
}

// ServicePorts can't be owned by a tenant.
func (p LocalPorts) ServicePorts() []int {
	out := p.withServices(false)
	if p.VPN > 0 {
		out = append(out, p.VPN)
		slices.Sort(out)
	}
	return slices.Compact(out)
}

// ClosedPorts can't even be reached by one. SSH is among them because bans leave out the server itself, so a site could guess
// passwords there without end.
func (p LocalPorts) ClosedPorts() []int {
	return p.withServices(true)
}

func (p LocalPorts) withServices(closedOnly bool) []int {
	out := slices.Clone(p.SSH)
	for _, s := range validate.ServicePorts {
		if s.Closed || !closedOnly {
			out = append(out, s.Port)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// LocalPortsFile renders the nftables table that keeps sites and stacks off each other's ports.
func LocalPortsFile(p LocalPorts) (File, error) {
	for _, port := range slices.Concat(p.Ports, p.Loopback) {
		if s, ok := validate.ServicePortIn(port.Port, port.Port); ok {
			return File{}, fmt.Errorf("port %d belongs to %s", s.Port, s.Owner)
		}
		if slices.Contains(p.SSH, port.Port) {
			return File{}, fmt.Errorf("port %d belongs to the SSH server", port.Port)
		}
		if port.Port == p.VPN {
			return File{}, fmt.Errorf("port %d belongs to %s", port.Port, vpn.Owner)
		}
		if port.UID <= 0 || port.Protocol != "tcp" && port.Protocol != "udp" || port.Port < 1 || port.Port > 65535 {
			return File{}, fmt.Errorf("not a port of a site or stack: %+v", port)
		}
	}
	for _, r := range slices.Concat(p.Sites, p.Stacks, p.Builds) {
		if r.First <= 0 || r.Last < r.First || r.Last > 1<<32-2 {
			return File{}, fmt.Errorf("not the user IDs of a site or stack: %+v", r)
		}
	}
	for _, uid := range p.Workspaces {
		if uid <= 0 || uid > 1<<31 {
			return File{}, fmt.Errorf("not the user ID of a workspace: %d", uid)
		}
	}
	if p.Reviewer < 0 {
		return File{}, fmt.Errorf("not a user: %d", p.Reviewer)
	}
	if p.VPN < 0 || p.VPN > 65535 {
		return File{}, fmt.Errorf("not a port: %d", p.VPN)
	}
	if p.StorageGID < 0 {
		return File{}, fmt.Errorf("not a group: %d", p.StorageGID)
	}
	p.Stacks = mergeRanges(p.Stacks)
	p.Builds = mergeRanges(p.Builds)
	p.Workspaces = slices.Compact(slices.Sorted(slices.Values(p.Workspaces)))
	p.Ports, p.Loopback = sortPorts(p.Ports), sortPorts(p.Loopback)
	content, err := execute("local-ports.tmpl", p)
	return File{Path: LocalPortsPath, Content: content, Mode: 0o600}, err
}

func sortPorts(in []OwnedPort) []OwnedPort {
	in = slices.Clone(in)
	slices.SortFunc(in, func(a, b OwnedPort) int {
		return cmp.Or(a.Port-b.Port, cmp.Compare(a.Protocol, b.Protocol), a.UID-b.UID)
	})
	return slices.Compact(in)
}

// mergeRanges joins what touches, because nft refuses a set with overlapping ranges.
func mergeRanges(in []UIDRange) []UIDRange {
	in = slices.Clone(in)
	slices.SortFunc(in, func(a, b UIDRange) int { return a.First - b.First })
	var out []UIDRange
	for _, r := range in {
		if last := len(out) - 1; last >= 0 && r.First <= out[last].Last+1 {
			out[last].Last = max(out[last].Last, r.Last)
			continue
		}
		out = append(out, r)
	}
	return out
}
