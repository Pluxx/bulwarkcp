package dnszone

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// zoneFile is a provider with the zone example.com; the keys are "name kind".
type zoneFile struct {
	values map[string][]string
	writes int
	broken string // kind that can't be written

	limited     bool // the key knows only its own zone
	published   int
	unpublished error
}

func (z *zoneFile) Has(_ context.Context, zone string) (bool, error) {
	if z.limited && zone != "example.com" {
		return false, ErrRefused
	}
	return zone == "example.com", nil
}
func (z *zoneFile) Values(_ context.Context, _, name, kind string) ([]string, error) {
	return z.values[name+" "+kind], nil
}
func (z *zoneFile) Create(_ context.Context, _, name, kind, value string) error {
	z.writes++
	if kind == z.broken {
		return errors.New("broken")
	}
	z.values[name+" "+kind] = append(z.values[name+" "+kind], value)
	return nil
}
func (z *zoneFile) Replace(_ context.Context, _, name, kind, old, value string) error {
	z.writes++
	list := z.values[name+" "+kind]
	list[slices.Index(list, old)] = value
	return nil
}

func (z *zoneFile) Publish(context.Context, string) error {
	z.published++
	return z.unpublished
}

func addr(s string) netip.Addr {
	if s == "" {
		return netip.Addr{}
	}
	return netip.MustParseAddr(s)
}

func TestSync(t *testing.T) {
	const v4, old4, other, v6, old6 = "203.0.113.5", "203.0.113.4", "198.51.100.1", "2001:db8::5", "2001:db8::4"
	both := Target{Addresses: []netip.Addr{addr(v4), addr(v6)}}
	home := Target{Addresses: both.Addresses, NoNewIPv6: true}
	for name, c := range map[string]struct {
		domain         string
		had4, had6     string // written by the panel before
		there4, there6 []string
		alias          string
		target         Target
		want4, want6   []string
		problem        string
	}{
		"creates both":                  {target: both, want4: []string{v4}, want6: []string{v6}},
		"the zone itself":               {domain: "example.com", target: both, want4: []string{v4}, want6: []string{v6}},
		"no zone":                       {domain: "www.example.org", target: both, problem: "no zone"},
		"leaves a foreign record":       {there4: []string{other}, target: both, want4: []string{other}, problem: "already points to"},
		"a foreign AAAA stops the A":    {there6: []string{old6}, target: both, want6: []string{old6}, problem: "already points to"},
		"adopts what is right":          {there4: []string{v4}, there6: []string{v6}, target: both, want4: []string{v4}, want6: []string{v6}},
		"moves only its own":            {had4: old4, had6: old6, there4: []string{other, old4}, there6: []string{old6}, target: both, want4: []string{other, v4}, want6: []string{v6}},
		"somebody changed it meanwhile": {had4: old4, had6: v6, there4: []string{other}, there6: []string{v6}, target: both, want4: []string{other}, want6: []string{v6}, problem: "already points to"},
		"an alias":                      {alias: "shop.example.net", target: both, problem: "CNAME"},
		"no new AAAA at home":           {target: home, want4: []string{v4}},
		"follows an AAAA at home":       {had4: v4, had6: old6, there4: []string{v4}, there6: []string{old6}, target: home, want4: []string{v4}, want6: []string{v6}},
		"foreign AAAA without IPv6":     {there6: []string{old6}, target: Target{Addresses: both.Addresses[:1]}, want6: []string{old6}, problem: "no such address"},
		"lost its IPv6":                 {had4: v4, had6: v6, there4: []string{v4}, there6: []string{v6}, target: Target{Addresses: both.Addresses[:1]}, want4: []string{v4}, want6: []string{v6}, problem: "no such address"},
		"AAAA deleted after that":       {had4: v4, had6: v6, there4: []string{v4}, target: Target{Addresses: both.Addresses[:1]}, want4: []string{v4}},
		"no address":                    {problem: "no known public address"},
	} {
		t.Run(name, func(t *testing.T) {
			domain, host := "a.b.example.com", "a.b"
			if c.domain != "" {
				domain, host = c.domain, "@"
			}
			z := &zoneFile{values: map[string][]string{host + " A": c.there4, host + " AAAA": c.there6}}
			if c.alias != "" {
				z.values[host+" CNAME"] = []string{c.alias}
			}
			got, err := Sync(t.Context(), z, Record{Domain: domain, IPv4: addr(c.had4), IPv6: addr(c.had6)}, c.target)
			if (err == nil) != (c.problem == "") || err != nil && !strings.Contains(err.Error(), c.problem) {
				t.Fatalf("error %v, want %q", err, c.problem)
			}
			if !slices.Equal(z.values[host+" A"], c.want4) || !slices.Equal(z.values[host+" AAAA"], c.want6) {
				t.Errorf("records %v", z.values)
			}
			if err == nil && !got.Current(c.target) {
				t.Errorf("%v would be looked at again", got)
			}
			if err != nil && z.writes > 0 {
				t.Error("wrote something in spite of the problem")
			}
		})
	}
}

func TestSyncRemembersHalf(t *testing.T) {
	z := &zoneFile{values: map[string][]string{}, broken: "AAAA"}
	target := Target{Addresses: []netip.Addr{addr("203.0.113.5"), addr("2001:db8::5")}}
	got, err := Sync(t.Context(), z, Record{Domain: "www.example.com"}, target)
	if err == nil || got.IPv4 != target.Addresses[0] || got.IPv6.IsValid() {
		t.Errorf("%v, %v", got, err)
	}
}

// Some providers keep an address the way somebody typed it.
func TestSyncWithOddSpelling(t *testing.T) {
	z := &zoneFile{limited: true, values: map[string][]string{"www AAAA": {"2001:0DB8:0:0:0:0:0:4"}}}
	r, err := Sync(t.Context(), z, Record{Domain: "www.example.com", IPv6: addr("2001:db8::4")}, Target{Addresses: []netip.Addr{addr("2001:db8::5")}})
	if err != nil || z.values["www AAAA"][0] != "2001:db8::5" || r.IPv6 != addr("2001:db8::5") {
		t.Errorf("%v, %v, %v", z.values, r, err)
	}
	if _, err := Sync(t.Context(), z, Record{Domain: "www.example.org"}, Target{Addresses: []netip.Addr{addr("2001:db8::5")}}); !errors.Is(err, ErrRefused) {
		t.Errorf("a key without any right: %v", err)
	}
}

func TestSyncPublishesAgain(t *testing.T) {
	z := &zoneFile{values: map[string][]string{}, unpublished: errors.New("timeout")}
	target := Target{Addresses: []netip.Addr{addr("203.0.113.5")}}
	r, err := Sync(t.Context(), z, Record{Domain: "www.example.com"}, target)
	if err == nil || !r.IPv4.IsValid() {
		t.Fatalf("%v, %v", r, err)
	}
	z.unpublished, target.Unsettled = nil, true
	if _, err := Sync(t.Context(), z, r, target); err != nil || z.published != 2 {
		t.Errorf("published %d times, %v", z.published, err)
	}
	target.Unsettled = false
	if _, err := Sync(t.Context(), z, r, target); err != nil || z.published != 2 {
		t.Errorf("published without need: %d, %v", z.published, err)
	}
}
