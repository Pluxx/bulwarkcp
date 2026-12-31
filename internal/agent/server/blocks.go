package server

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

const (
	blocksFile  = firewallDir + "/blocks.nft"
	removeBlock = "add table inet bulwarkcp_blocks\ndelete table inet bulwarkcp_blocks\n"
	// The five registries publish it together: which country each network was given to. Nothing about a visitor leaves the server.
	registryURL   = "https://ftp.ripe.net/pub/stats/ripencc/nro-stats/latest/nro-delegated-stats"
	registryMaxMB = 256
)

// A table of its own: it is not part of the trial of the firewall rules, and works while the firewall is off. Only new TCP and UDP
// connections from outside are refused, so replies to the server's own requests always arrive.
var blocksTemplate = template.Must(template.New("blocks").Parse(removeBlock + `table inet bulwarkcp_blocks {
{{- range .Sets}}
	set {{.Name}} { type {{.Type}}; flags interval;{{if .Elements}} elements = { {{.Elements}} }{{end}} }
{{- end}}

	chain input {
		type filter hook input priority filter - 10; policy accept;
		iifname "lo" accept
		meta l4proto != { tcp, udp } accept
		ct state != new accept
		ip saddr @allowed_4 accept
		ip6 saddr @allowed_6 accept
		ip6 saddr fe80::/10 accept
{{- if not .Web}}
		tcp dport { 80, 443, 844 } accept
		udp dport 443 accept
{{- end}}
		ip saddr @blocked_4 counter drop
		ip6 saddr @blocked_6 counter drop
	}
}
`))

func (a *Agent) FirewallBlock(ctx context.Context, in ops.FirewallBlockIn) (out ops.FirewallBlockOut, err error) {
	if len(in.Countries)+len(in.Networks) == 0 {
		return out, removeBlocks(ctx)
	}
	blocked, err := rangesOf(in.Networks)
	if err != nil {
		return out, proto.Errorf("invalid", "networks: %v", err)
	}
	allowed, err := rangesOf(in.Allow)
	if err != nil {
		return out, proto.Errorf("invalid", "allow: %v", err)
	}
	if len(in.Countries) > 0 {
		found, err := countryRanges(ctx, in.Countries)
		if err != nil {
			return out, err
		}
		blocked = append(blocked, found...)
	}
	blocked, allowed = mergeRanges(blocked), mergeRanges(allowed)
	if in.Caller != "" {
		caller, err := netip.ParseAddr(in.Caller)
		if err != nil {
			return out, proto.Errorf("invalid", "caller: %v", err)
		}
		if caller = caller.Unmap(); inRanges(blocked, caller) && !inRanges(allowed, caller) {
			return out, proto.Errorf("locks_out", "this would block your own address %s; nothing was changed. Add it to the exceptions first", caller)
		}
	}
	rules, err := renderBlocks(blocked, allowed, in.Web)
	if err != nil {
		return out, err
	}
	unlock, err := lockFirewall()
	if err != nil {
		return out, err
	}
	defer unlock()
	vpnPort, err := vpnPort()
	if err != nil {
		return out, err
	}
	rules = withVPNPort(rules, vpnPort)
	ctx, done, err := toTheEnd(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"enable", render.BlocksUnit}}); err != nil {
		return out, fmt.Errorf("load the blocked networks at boot: %w", err)
	}
	var tx fsx.Txn // first the record: what is loaded must be there after a restart, too
	if _, err := tx.Write(blocksFile, []byte(rules), 0o600, 0); err != nil {
		return out, fmt.Errorf("save the blocked networks: %w", err)
	}
	// nftables loads all of it or nothing.
	if _, err := hostNft(ctx, rules, "-f", "-"); err != nil {
		return out, errors.Join(installed("nftables", err), tx.Rollback())
	}
	tx.Commit()
	out.Ranges = len(blocked)
	return out, nil
}

// toTheEnd is for the part where the record and the loaded rules must not differ: nftables may be done although its caller gave up.
func toTheEnd(ctx context.Context) (context.Context, context.CancelFunc, error) {
	if err := ctx.Err(); err != nil {
		return ctx, nil, err
	}
	ctx, done := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	return ctx, done, nil
}

func removeBlocks(ctx context.Context) error {
	unlock, err := lockFirewall()
	if err != nil {
		return err
	}
	defer unlock()
	ctx, done, err := toTheEnd(ctx)
	if err != nil {
		return err
	}
	defer done()
	// Without the file, too: this is the way back after a lock-out, so it must not trust any record.
	if _, err := hostNft(ctx, removeBlock, "-f", "-"); err != nil {
		return installed("nftables", err)
	}
	return ignoreMissing(os.Remove(blocksFile))
}

func renderBlocks(blocked, allowed []addressRange, web bool) (string, error) {
	type set struct{ Name, Type, Elements string }
	var sets []set
	for name, ranges := range map[string][]addressRange{"blocked": blocked, "allowed": allowed} {
		v4, v6 := splitFamilies(ranges)
		sets = append(sets, set{name + "_4", "ipv4_addr", v4}, set{name + "_6", "ipv6_addr", v6})
	}
	slices.SortFunc(sets, func(a, b set) int { return strings.Compare(a.Name, b.Name) })
	var out bytes.Buffer
	err := blocksTemplate.Execute(&out, struct {
		Sets []set
		Web  bool
	}{sets, web})
	return out.String(), err
}

// addressRange goes from the first to the last address of one family, both included.
type addressRange struct{ from, to netip.Addr }

func (r addressRange) String() string {
	if r.from == r.to {
		return r.from.String()
	}
	return r.from.String() + "-" + r.to.String()
}

func splitFamilies(ranges []addressRange) (v4, v6 string) {
	var four, six []string
	for _, r := range ranges {
		if r.from.Is4() {
			four = append(four, r.String())
		} else {
			six = append(six, r.String())
		}
	}
	return strings.Join(four, ", "), strings.Join(six, ", ")
}

func rangesOf(networks []string) ([]addressRange, error) {
	out := make([]addressRange, 0, len(networks))
	for _, n := range networks {
		p, err := parseSource(n)
		if err != nil {
			return nil, err
		}
		out = append(out, prefixRange(p))
	}
	return out, nil
}

func prefixRange(p netip.Prefix) addressRange {
	p = p.Masked()
	last := p.Addr().AsSlice()
	for bit := p.Bits(); bit < len(last)*8; bit++ {
		last[bit/8] |= 0x80 >> (bit % 8)
	}
	to, _ := netip.AddrFromSlice(last)
	return addressRange{p.Addr(), to}
}

// mergeRanges joins what overlaps or touches, because nft refuses overlaps. IPv4 sorts before IPv6.
func mergeRanges(ranges []addressRange) []addressRange {
	slices.SortFunc(ranges, func(a, b addressRange) int { return a.from.Compare(b.from) })
	out := ranges[:0]
	for _, r := range ranges {
		if n := len(out); n > 0 && out[n-1].from.BitLen() == r.from.BitLen() && (r.from.Compare(out[n-1].to) <= 0 || r.from == out[n-1].to.Next()) {
			if out[n-1].to.Less(r.to) {
				out[n-1].to = r.to
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

func inRanges(ranges []addressRange, a netip.Addr) bool {
	return slices.ContainsFunc(ranges, func(r addressRange) bool {
		return r.from.BitLen() == a.BitLen() && r.from.Compare(a) <= 0 && a.Compare(r.to) <= 0
	})
}

func countryRanges(ctx context.Context, countries []string) (ranges []addressRange, err error) {
	err = fetchRegistry(ctx, func(r io.Reader) (err error) {
		ranges, err = parseRegistry(r, countries)
		return err
	})
	return ranges, err
}

// fetchRegistry hands over the list while it arrives: it has almost 60 MB, of which little is needed.
func fetchRegistry(ctx context.Context, read func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	reader, writer := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := exec.Host(ctx, exec.Cmd{Bin: exec.Curl, Args: []string{
			"--fail", "--silent", "--show-error", "--proto", "=https", "--tlsv1.2", "--compressed", "--connect-timeout", "20",
			"--max-time", "600", "--max-filesize", strconv.Itoa(registryMaxMB << 20), "--", registryURL,
		}, Stdout: writer}, "DynamicUser=yes", "CapabilityBoundingSet=", "PrivateDevices=yes", "ProtectHome=yes", "MemoryMax=256M")
		writer.CloseWithError(err) // the reading side gets this error, or the regular end
	}()
	err := read(io.LimitReader(reader, registryMaxMB<<20))
	cancel()
	reader.Close() // ends a download that is still going on
	<-done
	if err != nil {
		return fmt.Errorf("the list of the address registries: %w", err)
	}
	return nil
}

// parseRegistry returns the networks of some countries.
func parseRegistry(r io.Reader, countries []string) ([]addressRange, error) {
	found := map[string]bool{}
	for _, c := range countries {
		found[c] = false
	}
	var out []addressRange
	err := readRegistry(r, func(country, family, start, size string) error {
		if _, wanted := found[country]; !wanted {
			return nil
		}
		entry, err := registryRange(family, start, size)
		if err != nil {
			return err
		}
		found[country] = true
		out = append(out, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, c := range countries {
		if !found[c] {
			return nil, proto.Errorf("invalid", "no networks are registered for the country %s", c)
		}
	}
	return out, nil
}

// readRegistry reads lines such as "ripencc|DE|ipv4|2.160.0.0|1048576|20100712|allocated|…" and hands out the networks that somebody has.
// The list says at its start how many entries follow, so a shortened one is noticed.
func readRegistry(r io.Reader, each func(country, family, start, size string) error) error {
	expected, seen := map[string]int{}, map[string]int{}
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		f := strings.Split(lines.Text(), "|")
		if len(f) < 6 || f[2] != "ipv4" && f[2] != "ipv6" {
			continue
		}
		if f[5] == "summary" {
			n, err := strconv.Atoi(f[4])
			if err != nil {
				return err
			}
			expected[f[2]] = n
			continue
		}
		seen[f[2]]++
		if len(f) < 7 || f[6] != "allocated" && f[6] != "assigned" {
			continue
		}
		if err := each(f[1], f[2], f[3], f[4]); err != nil {
			return err
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	for _, family := range []string{"ipv4", "ipv6"} {
		if expected[family] == 0 || seen[family] != expected[family] {
			return fmt.Errorf("it is not complete: %d of %d %s networks", seen[family], expected[family], family)
		}
	}
	return nil
}

// registryRange: IPv4 entries have a number of addresses, which need not be a power of two, IPv6 entries a prefix length.
func registryRange(family, start, size string) (r addressRange, err error) {
	from, err := netip.ParseAddr(start)
	if err != nil {
		return r, err
	}
	n, err := strconv.ParseUint(size, 10, 32)
	if err != nil {
		return r, err
	}
	if family == "ipv6" {
		p, err := from.Prefix(int(n)) //nolint:gosec // at most 32 bits
		if err != nil || !from.Is6() || n < 8 {
			return r, fmt.Errorf("not an IPv6 network: %s/%s", start, size)
		}
		return prefixRange(p), nil
	}
	last := new(big.Int).SetBytes(from.AsSlice())
	last.Add(last, new(big.Int).SetUint64(n)).Sub(last, big.NewInt(1))
	if !from.Is4() || n == 0 || n > 1<<24 || last.BitLen() > 32 {
		return r, fmt.Errorf("not an IPv4 network: %s, %s addresses", start, size)
	}
	to, _ := netip.AddrFromSlice(last.FillBytes(make([]byte, 4)))
	return addressRange{from, to}, nil
}
