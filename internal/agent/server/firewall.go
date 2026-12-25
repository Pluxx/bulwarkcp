package server

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

func (a *Agent) FirewallApply(ctx context.Context, in ops.FirewallApplyIn) (out ops.FirewallApplyOut, err error) {
	ports, err := sshPorts(ctx)
	if err != nil {
		return out, err
	}
	rules, err := renderFirewall(in.Rules, ports, in.SSHSources)
	if err != nil {
		return out, err
	}
	if _, err := hostNft(ctx, rules, "--check", "-f", "-"); err != nil {
		return out, installed("nftables", err)
	}
	unlock, err := lockFirewall()
	if err != nil {
		return out, err
	}
	defer unlock()
	before, err := readPending()
	if err != nil {
		return out, err
	}
	pending, err := newPending(in.ConfirmToken, rules)
	if err != nil {
		return out, err
	}
	// The order makes every crash safe: first the timer, then what it reverts. An older timer stays in charge of
	// older pending rules until the file names the new ones.
	if err := scheduleRevert(ctx, pending.ID); err != nil {
		return out, fmt.Errorf("schedule the automatic revert: %w", err)
	}
	if err := writePending(pending); err != nil {
		cancelRevert(ctx, pending.ID)
		return out, err
	}
	if _, err := hostNft(ctx, rules, "-f", "-"); err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
		defer cancel()
		return out, errors.Join(err, restoreConfirmed(undo, hostNft))
	}
	if before != nil {
		cancelRevert(ctx, before.ID)
	}
	return out, nil
}

func (a *Agent) FirewallConfirm(ctx context.Context, in ops.FirewallConfirmIn) (out ops.FirewallConfirmOut, err error) {
	unlock, err := lockFirewall()
	if err != nil {
		return out, err
	}
	defer unlock()
	pending, err := readPending()
	if err != nil {
		return out, err
	}
	if pending == nil {
		return out, proto.Errorf("not_found", "no firewall rules wait for a confirmation; they revert after %.0f seconds", revertAfter.Seconds())
	}
	if !pending.accepts(in.ConfirmToken) {
		return out, proto.Errorf("denied", "this token does not belong to the firewall rules loaded last")
	}
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"enable", render.FirewallUnit}}); err != nil {
		return out, fmt.Errorf("load the firewall at boot: %w", err)
	}
	if err := fsx.WriteFile(firewallRules, []byte(pending.Rules), 0o600, 0); err != nil {
		return out, err
	}
	if err := os.Remove(firewallPending); err != nil {
		return out, err
	}
	cancelRevert(ctx, pending.ID)
	return out, nil
}

func (a *Agent) FirewallShow(ctx context.Context, in ops.FirewallShowIn) (out ops.FirewallShowOut, err error) {
	pending, err := readPending()
	if err != nil {
		return out, err
	}
	out.Pending = pending != nil
	// Without the contents of sets: those of rate limits can hold thousands of addresses. The SSH ports follow separately.
	rules, err := hostNft(ctx, "", "--stateless", "--terse", "list", "table", "inet", "bulwarkcp")
	var e *exec.Error
	if errors.As(err, &e) && strings.Contains(e.Output, "No such file or directory") {
		return out, nil // no table yet
	}
	if err != nil {
		return out, err
	}
	ports, err := hostNft(ctx, "", "--stateless", "list", "set", "inet", "bulwarkcp", "ssh_ports")
	if err != nil {
		return out, err
	}
	out.Ruleset = rules + ports
	return out, nil
}

// sshPorts asks sshd for its effective config. ssh.socket can listen elsewhere, so its ports count too.
func sshPorts(ctx context.Context) ([]uint16, error) {
	// sshd refuses to answer without this folder, which exists only once it has run: not yet at boot, or with ssh.socket.
	if err := ensureFolder("/run/sshd", 0o755, 0, 0); err != nil {
		return nil, err
	}
	config, err := exec.Run(ctx, exec.Cmd{Bin: exec.Sshd, Args: []string{"-T"}})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // no SSH server
	}
	if err != nil {
		return nil, fmt.Errorf("find the SSH port, so it stays open: %w", sshdError(err))
	}
	socket, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"show", "--property=Listen", "--value", "ssh.socket"}})
	if err != nil {
		return nil, err
	}
	ports := parseSSHPorts(config, socket)
	if len(ports) == 0 {
		return nil, errors.New("sshd names no port; the firewall stays unchanged, because it could lock you out")
	}
	return ports, nil
}

func parseSSHPorts(config, socket string) []uint16 {
	var ports []uint16
	add := func(text string) {
		if p, err := strconv.ParseUint(text[strings.LastIndexByte(text, ':')+1:], 10, 16); err == nil && p > 0 {
			ports = append(ports, uint16(p))
		}
	}
	for line := range strings.Lines(config) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		if key == "port" || key == "listenaddress" {
			address, _, _ := strings.Cut(value, " ") // "listenaddress [::]:22 rdomain x"
			add(address)
		}
	}
	for line := range strings.Lines(socket) {
		if address, ok := strings.CutSuffix(strings.TrimSpace(line), " (Stream)"); ok {
			add(address)
		}
	}
	slices.Sort(ports)
	return slices.Compact(ports)
}

func addSSHPorts(ctx context.Context, nft nftRunner) error {
	ports, err := sshPorts(ctx)
	if err != nil || len(ports) == 0 {
		return err
	}
	_, err = nft(ctx, "add element inet bulwarkcp ssh_ports { "+joinPorts(ports)+" }\n", "-f", "-")
	return err
}

func joinPorts(ports []uint16) string {
	texts := make([]string, len(ports))
	for i, p := range ports {
		texts[i] = strconv.Itoa(int(p))
	}
	return strings.Join(texts, ", ")
}

// removeTable works whether or not the table exists. In front of the new table it makes the change one transaction.
const removeTable = "add table inet bulwarkcp\ndelete table inet bulwarkcp\n"

// Only this table is touched; Docker's and others stay. IPv6 clients are counted per /64, which is what one of them gets.
// Rate limits count new connections, so they don't slow down a session.
var firewallTemplate = template.Must(template.New("firewall").Funcs(template.FuncMap{"ports": joinPorts}).Parse(removeTable + `table inet bulwarkcp {
{{- define "sets"}}
	set {{.Set}}_4 { type ipv4_addr; size 65535; flags dynamic, timeout; timeout 5m; }
	set {{.Set}}_6 { type ipv6_addr; size 65535; flags dynamic, timeout; timeout 5m; }
{{- end}}
	set ssh_ports { type inet_service;{{with .SSHPorts}} elements = { {{ports .}} }{{end}} }
{{- template "sets" .SSHLimit}}
{{- range .Rules}}{{if .Rate}}{{template "sets" .}}{{end}}{{end}}

	chain input {
		type filter hook input priority filter; policy drop;
		iifname "lo" accept
		ct state vmap { established : accept, related : accept, invalid : drop }
		icmp type { destination-unreachable, time-exceeded, parameter-problem } accept
		icmp type echo-request limit rate 50/second burst 100 packets accept
		icmpv6 type { destination-unreachable, packet-too-big, time-exceeded, parameter-problem } accept
		icmpv6 type echo-request limit rate 50/second burst 100 packets accept
		icmpv6 type { nd-router-advert, nd-neighbor-solicit, nd-neighbor-advert } ip6 hoplimit 255 accept
		icmpv6 type { mld-listener-query, mld-listener-report, mld-listener-done, mld2-listener-report } ip6 saddr fe80::/10 accept
		ip6 saddr fe80::/10 udp sport 547 udp dport 546 accept comment "DHCPv6"
{{- define "limit"}}
		{{.Match}} ct state new update @{{.Set}}_4 { ip saddr limit rate over {{.Rate}}/minute burst {{.Burst}} packets } drop
		{{.Match}} ct state new update @{{.Set}}_6 { ip6 saddr & ffff:ffff:ffff:ffff:: limit rate over {{.Rate}}/minute burst {{.Burst}} packets } drop
{{- end}}
{{- template "limit" .SSHLimit}}
{{- range .SSHSources}}
		{{.}} tcp dport @ssh_ports accept comment "SSH"
{{- end}}
{{- if .SSHLimited}}
		tcp dport @ssh_ports drop comment "SSH from elsewhere"
{{- end}}
		tcp dport { 80, 443 } accept comment "Web"
		udp dport 443 accept comment "HTTP/3"
		tcp dport 844 accept comment "LDB on the name of the panel; nginx checks who may open it"
{{- range $rule := .Rules}}
{{- if .Rate}}{{template "limit" .}}{{end}}
{{- range .Sources}}
		{{.}} {{$rule.Match}} accept{{with $rule.Comment}} comment "{{.}}"{{end}}
{{- end}}
{{- end}}
	}
}
`))

type firewallRule struct {
	Set     string // prefix of its rate limit sets
	Match   string
	Sources []string // conditions; the empty one matches every address
	Rate    int
	Burst   int
	Comment string
}

// renderFirewall gets validated input: comments have no quotes, addresses are parsed again here. With sshSources no other rule
// can open SSH, because the drop comes before them.
func renderFirewall(in []ops.FirewallRule, ssh []uint16, sshSources []string) (string, error) {
	sources, err := sourceConditions(sshSources)
	if err != nil {
		return "", proto.Errorf("invalid", "ssh_sources: %v", err)
	}
	data := struct {
		SSHPorts   []uint16
		SSHLimit   firewallRule
		SSHSources []string
		SSHLimited bool
		Rules      []firewallRule
	}{
		SSHPorts: ssh, SSHLimit: firewallRule{Set: "ssh", Match: "tcp dport @ssh_ports", Rate: 30, Burst: 10},
		SSHSources: sources, SSHLimited: len(sshSources) > 0,
	}
	for i, r := range in {
		ports := strconv.Itoa(r.Port)
		if r.PortEnd != 0 && r.PortEnd < r.Port {
			return "", proto.Errorf("invalid", "rules[%d]: port_end is lower than port", i)
		}
		if r.PortEnd > r.Port {
			ports += "-" + strconv.Itoa(r.PortEnd)
		}
		sources, err := sourceConditions(r.Sources)
		if err != nil {
			return "", proto.Errorf("invalid", "rules[%d]: %v", i, err)
		}
		data.Rules = append(data.Rules, firewallRule{
			Set: fmt.Sprintf("rule%d", i), Match: r.Protocol + " dport " + ports, Sources: sources,
			Rate: r.RatePerMinute, Burst: min(r.RatePerMinute, max(5, r.RatePerMinute/10)), Comment: r.Comment,
		})
	}
	var out bytes.Buffer
	err = firewallTemplate.Execute(&out, data)
	return out.String(), err
}

// sourceConditions merges the networks, because nft refuses sets with overlapping ranges.
func sourceConditions(sources []string) ([]string, error) {
	if len(sources) == 0 {
		return []string{""}, nil
	}
	var prefixes []netip.Prefix
	for _, s := range sources {
		p, err := parseSource(s)
		if err != nil {
			return nil, err
		}
		prefixes = append(prefixes, p)
	}
	slices.SortFunc(prefixes, func(a, b netip.Prefix) int { return cmp.Or(a.Bits()-b.Bits(), a.Addr().Compare(b.Addr())) })
	var v4, v6 []string
	var kept []netip.Prefix
	for _, p := range prefixes { // wider networks come first
		if slices.ContainsFunc(kept, func(k netip.Prefix) bool { return k.Overlaps(p) }) {
			continue
		}
		kept = append(kept, p)
		if p.Addr().Is4() {
			v4 = append(v4, p.String())
		} else {
			v6 = append(v6, p.String())
		}
	}
	return append(familyCondition("ipv4", "ip", v4), familyCondition("ipv6", "ip6", v6)...), nil
}

func familyCondition(family, protocol string, networks []string) []string {
	switch {
	case len(networks) == 0:
		return nil
	case strings.HasSuffix(networks[0], "/0"):
		return []string{"meta nfproto " + family}
	}
	return []string{protocol + " saddr { " + strings.Join(networks, ", ") + " }"}
}

func parseSource(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err == nil && p.Addr().Is4In6() {
		return p, fmt.Errorf("write %s as an IPv4 network", s)
	}
	return p, err
}
