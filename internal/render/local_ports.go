package render

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/validate"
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
	Ports  []OwnedPort
	// StorageGID is the group of root's processes that talk to backup storages; 0: there are none.
	StorageGID int
	// SSH has the ports of sshd, also those of a change that waits.
	SSH []int
}

func (p LocalPorts) Tenants() []UIDRange { return mergeRanges(slices.Concat(p.Sites, p.Stacks)) }

// ClosedToStorage4 and 6 are what validate keeps backups away from.
func (p LocalPorts) ClosedToStorage4() string { return ofFamily(validate.ClosedToStorage, true) }
func (p LocalPorts) ClosedToStorage6() string { return ofFamily(validate.ClosedToStorage, false) }

// ClosedToFetch4 and 6 are what no program with access to the internet alone may reach.
func (p LocalPorts) ClosedToFetch4() string { return ofFamily(validate.ClosedNetworks, true) }
func (p LocalPorts) ClosedToFetch6() string { return ofFamily(validate.ClosedNetworks, false) }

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
	ports := slices.Concat(servicePorts(false), p.SSH)
	slices.Sort(ports)
	return slices.Compact(ports)
}

// ClosedPorts can't even be reached by one. SSH is among them because bans leave out the server itself, so a site could guess
// passwords there without end.
func (p LocalPorts) ClosedPorts() []int {
	ports := slices.Concat(servicePorts(true), p.SSH)
	slices.Sort(ports)
	return slices.Compact(ports)
}

func servicePorts(closedOnly bool) []int {
	var out []int
	for _, s := range validate.ServicePorts {
		if s.Closed || !closedOnly {
			out = append(out, s.Port)
		}
	}
	return out
}

// LocalPortsFile renders the nftables table that keeps sites and stacks off each other's ports.
func LocalPortsFile(p LocalPorts) (File, error) {
	for _, port := range p.Ports {
		if s, ok := validate.ServicePortIn(port.Port, port.Port); ok {
			return File{}, fmt.Errorf("port %d belongs to %s", s.Port, s.Owner)
		}
		if slices.Contains(p.SSH, port.Port) {
			return File{}, fmt.Errorf("port %d belongs to the SSH server", port.Port)
		}
		if port.UID <= 0 || port.Protocol != "tcp" && port.Protocol != "udp" || port.Port < 1 || port.Port > 65535 {
			return File{}, fmt.Errorf("not a port of a site or stack: %+v", port)
		}
	}
	for _, r := range slices.Concat(p.Sites, p.Stacks) {
		if r.First <= 0 || r.Last < r.First || r.Last > 1<<32-2 {
			return File{}, fmt.Errorf("not the user IDs of a site or stack: %+v", r)
		}
	}
	if p.StorageGID < 0 {
		return File{}, fmt.Errorf("not a group: %d", p.StorageGID)
	}
	p.Stacks = mergeRanges(p.Stacks)
	p.Ports = slices.Clone(p.Ports)
	slices.SortFunc(p.Ports, func(a, b OwnedPort) int {
		return cmp.Or(a.Port-b.Port, cmp.Compare(a.Protocol, b.Protocol), a.UID-b.UID)
	})
	p.Ports = slices.Compact(p.Ports)
	content, err := execute("local-ports.tmpl", p)
	return File{Path: LocalPortsPath, Content: content, Mode: 0o600}, err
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
