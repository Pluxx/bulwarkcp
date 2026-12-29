package acme

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
)

type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Checker compares the addresses of a name with those of this server.
type Checker struct {
	Resolver Resolver
	Local    func() ([]netip.Addr, error)
	// Configured replaces the public addresses found on this server, which knows none of them behind a router.
	Configured []netip.Addr
	// LookedUp is the address that a service outside saw, or invalid. It adds to those found on this server.
	LookedUp netip.Addr
}

func NewChecker() Checker { return Checker{Resolver: net.DefaultResolver, Local: localAddresses} }

type DNSStatus int

const (
	DNSHere      DNSStatus = iota
	DNSElsewhere           // may still work through a proxy or load balancer
	DNSUnknown             // can't be told from here
	DNSBroken              // no CA can reach this
)

type DNSResult struct {
	Status    DNSStatus
	Addresses []netip.Addr
	Message   string // says what to do
}

var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

// Public reports whether an address can be reached from the internet.
func Public(a netip.Addr) bool {
	return a.IsGlobalUnicast() && !a.IsPrivate() && !carrierNAT.Contains(a)
}

// Addresses are those a domain has to point to. None means unknown.
func (c Checker) Addresses() ([]netip.Addr, error) {
	if len(c.Configured) > 0 {
		return c.Configured, nil
	}
	local, err := c.Local()
	if err != nil {
		return nil, fmt.Errorf("read the addresses of this server: %w", err)
	}
	mine := slices.DeleteFunc(slices.Clone(local), func(a netip.Addr) bool { return !Public(a) })
	if c.LookedUp.IsValid() && !slices.Contains(mine, c.LookedUp) {
		mine = append(mine, c.LookedUp)
	}
	return mine, nil
}

func (c Checker) Check(ctx context.Context, domain string) DNSResult {
	found, err := c.Resolver.LookupNetIP(ctx, "ip", domain+".")
	for i := range found {
		found[i] = found[i].Unmap()
	}
	slices.SortFunc(found, netip.Addr.Compare)
	found = slices.Compact(found)
	local, _ := c.Local() // an error shows below as an unknown address
	mine, mineErr := c.Addresses()
	result := DNSResult{Status: DNSBroken, Addresses: found}

	var missing *net.DNSError
	switch {
	case err != nil && errors.As(err, &missing) && missing.IsNotFound, err == nil && len(found) == 0:
		result.Message = fmt.Sprintf("%s has no DNS record yet. Create %s at your DNS provider, then wait a few minutes.", domain, records(mine))
		return result
	case err != nil:
		result.Status = DNSUnknown
		result.Message = fmt.Sprintf("The DNS lookup of %s failed. Try again in a few minutes.", domain)
		return result
	case slices.ContainsFunc(found, netip.Addr.IsLoopback):
		// Many servers name themselves in /etc/hosts, which the resolver prefers.
		result.Status = DNSUnknown
		result.Message = fmt.Sprintf("This server's own hosts file answers for %s, so its DNS can't be checked from here. Make sure it has %s.", domain, records(mine))
		return result
	}
	for _, a := range found {
		if !Public(a) && !slices.Contains(local, a) {
			result.Message = fmt.Sprintf("%s points to %s, which can't be reached from the internet. Change it to %s.", domain, a, records(mine))
			return result
		}
	}
	if mineErr != nil || len(mine) == 0 {
		result.Status = DNSUnknown
		result.Message = fmt.Sprintf("%s points to %s. This server has no public address of its own (it is behind a router or a cloud network), so compare it with the public address of your network.", domain, list(found))
		return result
	}
	wrong := slices.DeleteFunc(slices.Clone(found), func(a netip.Addr) bool { return slices.Contains(mine, a) })
	switch {
	case len(wrong) == 0:
		result.Status, result.Message = DNSHere, domain+" points to this server."
	case len(wrong) < len(found):
		result.Status = DNSElsewhere
		result.Message = fmt.Sprintf("%s points to this server, but also to %s. Remove that record, or visitors and the certificate check may end up there.", domain, list(wrong))
	default:
		result.Status = DNSElsewhere
		result.Message = fmt.Sprintf("%s points to %s, not to this server. Change it to %s. Behind a proxy such as Cloudflare, use the DNS check instead.", domain, list(wrong), records(mine))
	}
	return result
}

func list(addresses []netip.Addr) string {
	texts := make([]string, len(addresses))
	for i, a := range addresses {
		texts[i] = a.String()
	}
	return strings.Join(texts, ", ")
}

// records describes the DNS entries that lead here.
func records(mine []netip.Addr) string {
	var parts []string
	for _, a := range mine {
		kind := "an AAAA record"
		if a.Is4() {
			kind = "an A record"
		}
		parts = append(parts, kind+" with "+a.String())
	}
	if len(parts) == 0 {
		return "an A record with this server's public address"
	}
	return strings.Join(parts, " or ")
}

// localAddresses reads /proc, because the services may not open the netlink socket net.InterfaceAddrs needs.
func localAddresses() ([]netip.Addr, error) {
	var out []netip.Addr
	for path, parse := range map[string]func(io.Reader) []netip.Addr{"/proc/net/fib_trie": parseFibTrie, "/proc/net/if_inet6": parseInet6} {
		f, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) { // no IPv6
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, parse(f)...)
		f.Close()
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out), nil
}

// parseFibTrie finds the entries "|-- 203.0.113.5" followed by "/32 host LOCAL".
func parseFibTrie(r io.Reader) (out []netip.Addr) {
	var last string
	for lines := bufio.NewScanner(r); lines.Scan(); {
		line := strings.TrimSpace(lines.Text())
		if address, ok := strings.CutPrefix(line, "|-- "); ok {
			last = address
		} else if line == "/32 host LOCAL" {
			if a, err := netip.ParseAddr(last); err == nil {
				out = append(out, a)
			}
		}
	}
	return out
}

func parseInet6(r io.Reader) (out []netip.Addr) {
	for lines := bufio.NewScanner(r); lines.Scan(); {
		hex, _, _ := strings.Cut(lines.Text(), " ")
		if len(hex) != 32 {
			continue
		}
		var groups []string
		for i := 0; i < 32; i += 4 {
			groups = append(groups, hex[i:i+4])
		}
		if a, err := netip.ParseAddr(strings.Join(groups, ":")); err == nil {
			out = append(out, a)
		}
	}
	return out
}
