package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/countries"
	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
)

const registryBody = "ripencc|DE|ipv4|5.0.0.0|256|19930901|allocated|x|e\nripencc|DE|ipv4|5.0.1.0|256|19930901|assigned|x|e\n" +
	"arin|US|ipv4|8.0.0.0|256|19930901|reserved|x|e\nripencc|NL|ipv6|2a00::|32|19930901|allocated|x|e\n"

func TestCountryList(t *testing.T) {
	data, networks, err := countryList(strings.NewReader(registryHead + registryBody))
	if err != nil || networks != 2 {
		t.Fatal(networks, err)
	}
	path := filepath.Join(t.TempDir(), "list")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	codes, err := findCountries(path, []string{"5.0.1.255", "8.0.0.1", "10.0.0.1", "2a00:0:1::1", "5.0.0.0"})
	if err != nil || !slices.Equal(codes, []string{"DE", "", "", "NL", "DE"}) {
		t.Error(codes, err)
	}
	if codes, err := findCountries(path+"x", []string{"5.0.1.255"}); err != nil || !slices.Equal(codes, []string{""}) {
		t.Error("without a list:", codes, err)
	}
	list, err := countries.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer list.Close()
	if home := homeCountry(list, []netip.Addr{netip.MustParseAddr("10.0.0.7"), netip.MustParseAddr("2a00::7")}); home != "NL" {
		t.Errorf("home is %q", home)
	}
	for name, text := range map[string]string{
		"cut off": registryHead + strings.SplitAfterN(registryBody, "\n", 3)[0], "an error page": "<html>", "empty": "",
		"no address": registryHead + strings.Replace(registryBody, "5.0.0.0", "../x", 1),
	} {
		if data, _, err := countryList(strings.NewReader(text)); err == nil || data != nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestAttackCounter(t *testing.T) {
	c := &attackCounter{country: func(a netip.Addr) (string, error) {
		return map[byte]string{5: "DE", 8: "US"}[a.AsSlice()[0]], nil
	}}
	add := func(kind, address string, times int) {
		for range times {
			c.add(kind, netip.MustParseAddr(address))
		}
	}
	add(attackSSH, "5.0.0.1", 3)
	add(attackSSH, "::ffff:5.0.0.1", 1)
	add(attackWeb, "5.0.0.1", 1)
	add(attackPanel, "8.0.0.1", 9)
	add(attackSSH, "2a00::1", 1)
	add(attackSSH, "2a00::2", 1) // the same /64
	c.add(attackSSH, netip.Addr{})
	out := c.result()
	if want := []ops.AttackCountry{{Code: "US", Panel: 9}, {Code: "DE", SSH: 4, Web: 1}, {SSH: 3}}; !slices.Equal(out.Countries, want) || out.Truncated {
		t.Errorf("%+v", out)
	}
	want := []ops.AttackSource{{Address: "8.0.0.1", Code: "US", Kind: attackPanel, Count: 9}, {Address: "5.0.0.1", Code: "DE", Kind: attackSSH, Count: 4},
		{Address: "2a00::1", Kind: attackSSH, Count: 2}, {Address: "5.0.0.1", Code: "DE", Kind: attackWeb, Count: 1}}
	if !slices.Equal(out.Sources, want) {
		t.Errorf("%+v", out.Sources)
	}
	// Somebody with many addresses: memory has a limit, the countries stay right.
	for i := range logcount.MaxKeys + 10 {
		c.add(attackSSH, netip.AddrFrom4([4]byte{5, byte(i >> 16), byte(i >> 8), byte(i)}))
	}
	if out := c.result(); !out.Truncated || len(c.sources) != logcount.MaxKeys || len(out.Sources) != maxBusiest || out.Countries[0].SSH != logcount.MaxKeys+14 {
		t.Errorf("%d kept, %+v", len(c.sources), out)
	}
}

func TestReadAttacks(t *testing.T) {
	answer := func(change func(*ops.LogsAttacksOut)) []byte {
		out := ops.LogsAttacksOut{Countries: []ops.AttackCountry{{Code: "DE", SSH: 1, Web: 1}, {Panel: 2}}, Sources: []ops.AttackSource{{Address: "5.0.0.1", Code: "DE", Kind: attackWeb, Count: 1}}}
		change(&out)
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	good := answer(func(*ops.LogsAttacksOut) {})
	if out, err := readAttacks(good, true); err != nil || len(out.Countries) != 2 {
		t.Fatal(out, err)
	}
	if out, err := readAttacks([]byte("{}"), true); err != nil || out.Countries == nil || out.Sources == nil {
		t.Error("a quiet server:", out, err)
	}
	if _, err := readAttacks(good, false); err == nil {
		t.Error("searches for holes although nginx reports none")
	}
	for name, change := range map[string]func(*ops.LogsAttacksOut){
		"code":            func(o *ops.LogsAttacksOut) { o.Countries[0].Code = "<b>" },
		"region":          func(o *ops.LogsAttacksOut) { o.Countries[0].Code = "EU" },
		"twice":           func(o *ops.LogsAttacksOut) { o.Countries[1].Code = "DE" },
		"negative":        func(o *ops.LogsAttacksOut) { o.Countries[0].SSH = -1 },
		"huge":            func(o *ops.LogsAttacksOut) { o.Countries[0].Panel = 1 << 62 },
		"kind":            func(o *ops.LogsAttacksOut) { o.Sources[0].Kind = "root" },
		"address":         func(o *ops.LogsAttacksOut) { o.Sources[0].Address = "example.com" },
		"zone":            func(o *ops.LogsAttacksOut) { o.Sources[0].Address = "fe80::1%<b>" },
		"code of address": func(o *ops.LogsAttacksOut) { o.Sources[0].Code = "de" },
		"count":           func(o *ops.LogsAttacksOut) { o.Sources[0].Count = -1 },
		"too many":        func(o *ops.LogsAttacksOut) { o.Sources = slices.Repeat(o.Sources, maxBusiest+1) },
	} {
		if _, err := readAttacks(answer(change), true); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, text := range []string{"", "[]", `{"log":"x"}`, string(good) + string(good)} {
		if _, err := readAttacks([]byte(text), true); err == nil {
			t.Errorf("%q was accepted", text)
		}
	}
}

// registryStream is as long as the real list of December 2026.
type registryStream struct {
	rest       string
	line, peak int
}

const realNetworks = 336_000 // that belong to a country; half of them IPv4

func (s *registryStream) Read(p []byte) (int, error) {
	for s.rest == "" {
		if s.line == 0 {
			s.rest = fmt.Sprintf("nro|*|ipv4|*|%d|summary\nnro|*|ipv6|*|%[1]d|summary\n", realNetworks/2)
		}
		if s.line == realNetworks {
			return 0, io.EOF
		}
		if i := s.line / 2; s.line%2 == 0 {
			s.rest += fmt.Sprintf("ripencc|%c%c|ipv4|%d.%d.%d.0|256|20100712|allocated|0123456789abcdef|e-stats\n", 'A'+i%26, 'A'+i/26%25, i>>16+1, i>>8&255, i&255)
		} else {
			s.rest += fmt.Sprintf("ripencc|%c%c|ipv6|2a%02x:%x::|32|20100712|allocated|0123456789abcdef|e-stats\n", 'A'+i%26, 'A'+i/26%25, i>>16, i&0xffff)
		}
		if s.line++; s.line%4096 == 0 {
			s.measure()
		}
	}
	n := copy(p, s.rest)
	s.rest = s.rest[n:]
	return n, nil
}

func (s *registryStream) measure() {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	s.peak = max(s.peak, int(m.HeapInuse))
}

// The agent has 512 MB for everything.
func TestCountryListIsSmall(t *testing.T) {
	runtime.GC()
	stream := &registryStream{}
	data, networks, err := countryList(stream)
	stream.measure()
	t.Logf("%d networks, file %d kB, heap at most %d MB", networks, len(data)>>10, stream.peak>>20)
	if err != nil || networks < realNetworks*9/10 || stream.peak > 100<<20 || len(data) > 8<<20 {
		t.Error(networks, len(data), stream.peak, err)
	}
}

func TestAttackSandboxSeesTheListOnly(t *testing.T) {
	more := attackSandbox[len(logSandbox):]
	if !slices.Equal(more, []string{"BindReadOnlyPaths=/var/lib/bulwarkcp-countries", "RuntimeMaxSec=110"}) || !slices.Equal(attackSandbox[:len(logSandbox)], logSandbox) {
		t.Error(more)
	}
}
