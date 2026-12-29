// Package dnszone keeps address records at DNS providers. It creates missing ones and moves those that still hold an address the panel
// wrote; everything else at the provider stays as it is.
package dnszone

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// ErrRefused is the answer to a key without the needed right. Some keys are limited to a zone and get it for every other name.
var ErrRefused = errors.New("the DNS provider refuses the key of this account. It needs the right to read and change DNS records")

// Provider is one account. name is "@" for the domain of the zone itself, kind is A, AAAA or CNAME. Replace gets old as Values gave it.
type Provider interface {
	Has(ctx context.Context, zone string) (bool, error)
	Values(ctx context.Context, zone, name, kind string) ([]string, error)
	Create(ctx context.Context, zone, name, kind, value string) error
	Replace(ctx context.Context, zone, name, kind, old, value string) error
}

// Publisher is a provider that serves changes only once it is told to.
type Publisher interface {
	Publish(ctx context.Context, zone string) error
}

// Record is what the panel last wrote for a domain. An invalid address means none.
type Record struct {
	Domain     string
	IPv4, IPv6 netip.Addr
}

// Target are the addresses of this server.
type Target struct {
	Addresses []netip.Addr
	NoNewIPv6 bool // follow the AAAA records that are there, but create none
	Unsettled bool // the last attempt failed, so one of its changes may not be published
}

type change struct {
	kind   string
	old    string // as the provider writes it, empty for a new record
	target netip.Addr
}

// Sync makes a domain lead to one of these addresses of the server and returns what is there now, also after an error half way.
func Sync(ctx context.Context, p Provider, r Record, target Target) (Record, error) {
	mine := target.Addresses
	if len(mine) == 0 {
		return r, errors.New("this server has no known public address. Enter it in the settings")
	}
	zone, name, err := zoneOf(ctx, p, r.Domain)
	if err != nil {
		return r, err
	}
	if alias, err := p.Values(ctx, zone, name, "CNAME"); err != nil {
		return r, err
	} else if len(alias) > 0 {
		return r, fmt.Errorf("%s is an alias (CNAME) for %s. Delete that record at the provider first", r.Domain, strings.Join(alias, ", "))
	}
	var changes []change
	for _, kind := range []string{"A", "AAAA"} {
		written := r.written(kind)
		there, err := p.Values(ctx, zone, name, kind)
		if err != nil {
			return r, err
		}
		if len(there) == 0 && (!firstFor(kind, mine).IsValid() || kind == "AAAA" && target.NoNewIPv6) {
			*written = netip.Addr{} // or a deleted record would count as outdated for ever
			continue
		}
		next, err := decide(r.Domain, kind, there, *written, mine)
		if err != nil {
			return r, err
		}
		if next.target.IsValid() {
			changes = append(changes, next)
		} else if found := firstOf(there, mine); found.IsValid() {
			*written = found
		}
	}
	for _, c := range changes { // only after both were looked at
		if c.old != "" {
			err = p.Replace(ctx, zone, name, c.kind, c.old, c.target.String())
		} else {
			err = p.Create(ctx, zone, name, c.kind, c.target.String())
		}
		if err != nil {
			return r, err
		}
		*r.written(c.kind) = c.target
	}
	if publisher, ok := p.(Publisher); ok && (len(changes) > 0 || target.Unsettled) {
		if err := publisher.Publish(ctx, zone); err != nil {
			return r, err
		}
	}
	return r, nil
}

func (r *Record) written(kind string) *netip.Addr {
	if kind == "A" {
		return &r.IPv4
	}
	return &r.IPv6
}

// Current reports whether nothing has to be done as far as the panel knows, without asking the provider.
func (r Record) Current(target Target) bool {
	for _, kind := range []string{"A", "AAAA"} {
		written := *r.written(kind)
		if kind == "AAAA" && target.NoNewIPv6 && !written.IsValid() {
			continue
		}
		if (written.IsValid() || firstFor(kind, target.Addresses).IsValid()) && !slices.Contains(target.Addresses, written) {
			return false
		}
	}
	return true
}

// decide returns a change without a target if there is nothing to do.
func decide(domain, kind string, there []string, written netip.Addr, mine []netip.Addr) (change, error) {
	target := firstFor(kind, mine)
	own := slices.IndexFunc(there, func(v string) bool { return written.IsValid() && sameAddress(v, written) })
	switch {
	case !target.IsValid() && len(there) > 0:
		return change{}, fmt.Errorf("%s has an %s record with %s, but this server has no such address. Delete that record at the provider first", domain, kind, strings.Join(there, ", "))
	case !target.IsValid(), firstOf(there, mine).IsValid():
		return change{}, nil
	case len(there) == 0:
		return change{kind: kind, target: target}, nil
	case own >= 0:
		return change{kind: kind, old: there[own], target: target}, nil
	}
	return change{}, fmt.Errorf("%s already points to %s, and the panel didn't write that record. Change it at the provider, or delete it and try again", domain, strings.Join(there, ", "))
}

func sameAddress(text string, a netip.Addr) bool {
	b, err := netip.ParseAddr(text)
	return err == nil && b == a
}

func firstFor(kind string, mine []netip.Addr) netip.Addr {
	for _, a := range mine {
		if a.Is4() == (kind == "A") {
			return a
		}
	}
	return netip.Addr{}
}

func firstOf(there []string, mine []netip.Addr) netip.Addr {
	for _, text := range there {
		if a, err := netip.ParseAddr(text); err == nil && slices.Contains(mine, a) {
			return a
		}
	}
	return netip.Addr{}
}

// zoneOf finds the longest zone of the account that a domain lies in.
func zoneOf(ctx context.Context, p Provider, domain string) (zone, name string, err error) {
	labels := strings.Split(domain, ".")
	var refused error
	for i := 0; i+2 <= len(labels); i++ {
		zone := strings.Join(labels[i:], ".")
		has, err := p.Has(ctx, zone)
		if errors.Is(err, ErrRefused) {
			refused = err
			continue
		}
		if err != nil {
			return "", "", err
		}
		if has {
			if i == 0 {
				return zone, "@", nil
			}
			return zone, strings.Join(labels[:i], "."), nil
		}
	}
	if refused != nil {
		return "", "", refused
	}
	return "", "", fmt.Errorf("this DNS account has no zone for %s", domain)
}
