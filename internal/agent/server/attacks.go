package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"time"

	"bulwarkcp/internal/agent/countries"
	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

// The numbers of the attack map, see ADR 051. As for the log check, a process without rights reads what attackers write.

const (
	attacksTime = 30 * time.Second // of each of the three questions to the journal
	attackSSH   = "ssh"
	attackPanel = "panel"
	attackWeb   = "web"
	maxBusiest  = 10
	maxAttacks  = 1 << 40 // more entries than any journal has
)

var attackSandbox = slices.Concat(logSandbox, []string{"BindReadOnlyPaths=" + countries.Path, "RuntimeMaxSec=110"})

type attacksQuestion struct {
	Hours int  `json:"hours"`
	Web   bool `json:"web"`
}

func init() { Helpers["logs-attacks"] = attacksHelper }

func (a *Agent) LogsAttacks(ctx context.Context, in ops.LogsAttacksIn) (out ops.LogsAttacksOut, err error) {
	list, err := countries.Open(countries.Path)
	if errors.Is(err, countries.ErrNotLoaded) {
		return out, proto.Errorf("not_loaded", "%v", err)
	}
	if err != nil {
		return out, err
	}
	defer list.Close()
	unlock, err := a.locks.lock(ctx, "logs-attacks")
	if err != nil {
		return out, err
	}
	defer unlock()
	web := exists(render.ProbesPath)
	answer := &limitedBuffer{max: proto.MaxFrame}
	if err := runService(ctx, "logs-attacks", attacksQuestion{Hours: in.Hours, Web: web}, answer, logLines(ctx), attackSandbox); err != nil {
		return out, fmt.Errorf("count the attacks: %w", err)
	}
	if out, err = readAttacks(answer.Bytes(), web); err != nil {
		return ops.LogsAttacksOut{}, fmt.Errorf("count the attacks: %w", err)
	}
	own, err := ownAddresses(ctx)
	if err != nil { // the map works without it
		fmt.Fprintf(os.Stderr, "the country of this server: %v\n", err)
	}
	out.Web, out.Home = web, homeCountry(list, own)
	return out, nil
}

// homeCountry prefers IPv4, which comes first in the list of addresses.
func homeCountry(list *countries.File, own []netip.Addr) string {
	for _, address := range own {
		if code, err := list.Find(address); err == nil && code != "" {
			return code
		}
	}
	return ""
}

// readAttacks trusts nothing: the process that answers has read what attackers write.
func readAttacks(answer []byte, web bool) (out ops.LogsAttacksOut, err error) {
	if err := proto.Decode(answer, &out); err != nil {
		return out, err
	}
	bad := errors.New("the answer has more than codes, numbers and addresses")
	code := func(c string) bool { return c == "" || countries.Known(c) }
	number := func(n int64) bool { return n >= 0 && n <= maxAttacks }
	seen := map[string]bool{}
	for _, c := range out.Countries {
		if seen[c.Code] || !code(c.Code) || !number(c.SSH) || !number(c.Panel) || !number(c.Web) || c.Web > 0 && !web {
			return out, bad
		}
		seen[c.Code] = true
	}
	if len(out.Sources) > maxBusiest {
		return out, bad
	}
	for _, s := range out.Sources {
		address, err := netip.ParseAddr(s.Address)
		if err != nil || address.String() != s.Address || address.Zone() != "" || !code(s.Code) || !number(s.Count) {
			return out, bad
		}
		if s.Kind != attackSSH && s.Kind != attackPanel && (s.Kind != attackWeb || !web) {
			return out, bad
		}
	}
	// Written again, so that a list is never null.
	out.Countries, out.Sources = append([]ops.AttackCountry{}, out.Countries...), append([]ops.AttackSource{}, out.Sources...)
	return out, nil
}

func attacksHelper([]string) error {
	var ask attacksQuestion
	if err := json.NewDecoder(io.LimitReader(os.Stdin, proto.MaxFrame)).Decode(&ask); err != nil {
		return err
	}
	if err := (ops.LogsAttacksIn{Hours: ask.Hours}).Validate(); err != nil {
		return err
	}
	list, err := countries.Open(countries.Path)
	if err != nil {
		return err
	}
	defer list.Close()
	out, err := countAttacks(context.Background(), ask, list, time.Now())
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

// countAttacks fails as a whole, because a kind that is missing would look like peace.
func countAttacks(ctx context.Context, ask attacksQuestion, list *countries.File, now time.Time) (out ops.LogsAttacksOut, err error) {
	c := &attackCounter{country: list.Find}
	ssh := logcount.SSH{Each: func(a netip.Addr) { c.add(attackSSH, a) }}
	line := func(kind string, read func([]byte) (netip.Addr, bool)) func([]byte) {
		return func(entry []byte) {
			if a, ok := read(entry); ok {
				c.add(kind, a)
			}
		}
	}
	type question struct {
		what, fields string
		each         func([]byte)
		entries      []string
	}
	questions := []question{
		{"SSH", "MESSAGE,_PID", ssh.Line, logcount.SSHEntries},
		{"the panel", "MESSAGE", line(attackPanel, logcount.PanelFailure), logcount.PanelEntries},
	}
	if ask.Web {
		questions = append(questions, question{"websites", "MESSAGE", line(attackWeb, logcount.Probe), []string{"_SYSTEMD_UNIT=nginx.service", "SYSLOG_IDENTIFIER=" + render.ProbeTag}})
	}
	truncated := false
	for _, q := range questions {
		spent, err := countJournal(ctx, now.Add(-time.Duration(ask.Hours)*time.Hour), attacksTime, q.each, q.fields, q.entries...)
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil { // a slow disk: what was read until then counts
			spent, err = true, nil
		}
		if err != nil {
			return out, fmt.Errorf("read the journal about %s: %w", q.what, err)
		}
		truncated = truncated || spent
	}
	if c.failed != nil {
		return out, c.failed
	}
	out = c.result()
	out.Truncated = out.Truncated || truncated
	return out, nil
}

type attacker struct {
	kind    string
	network netip.Addr
}

type attackCounter struct {
	country   func(netip.Addr) (string, error)
	failed    error
	truncated bool // there were more addresses than are kept
	countries map[string]*ops.AttackCountry
	sources   map[attacker]*ops.AttackSource
}

// add counts an address of IPv6 with its /64 and shows the newest one of it. Countries stay exact when there are too many addresses.
func (c *attackCounter) add(kind string, a netip.Addr) {
	a = a.Unmap().WithZone("")
	if !a.IsValid() {
		c.count(kind, "")
		return
	}
	key := attacker{kind, logcount.Network(a)}
	if s := c.sources[key]; s != nil {
		s.Count++
		c.count(kind, s.Code)
		return
	}
	code, err := c.country(a)
	if err != nil {
		c.failed = err
		return
	}
	c.count(kind, code)
	if len(c.sources) >= logcount.MaxKeys {
		c.truncated = true
		return
	}
	if c.sources == nil {
		c.sources = map[attacker]*ops.AttackSource{}
	}
	c.sources[key] = &ops.AttackSource{Address: a.String(), Code: code, Kind: kind, Count: 1}
}

func (c *attackCounter) count(kind, code string) {
	if c.countries == nil {
		c.countries = map[string]*ops.AttackCountry{}
	}
	n := c.countries[code]
	if n == nil {
		n = &ops.AttackCountry{Code: code}
		c.countries[code] = n
	}
	switch kind {
	case attackSSH:
		n.SSH++
	case attackPanel:
		n.Panel++
	case attackWeb:
		n.Web++
	}
}

func (c *attackCounter) result() ops.LogsAttacksOut {
	out := ops.LogsAttacksOut{Countries: []ops.AttackCountry{}, Sources: []ops.AttackSource{}, Truncated: c.truncated}
	for _, n := range c.countries {
		out.Countries = append(out.Countries, *n)
	}
	total := func(n ops.AttackCountry) int64 { return n.SSH + n.Panel + n.Web }
	slices.SortFunc(out.Countries, func(a, b ops.AttackCountry) int {
		return cmp.Or(cmp.Compare(total(b), total(a)), cmp.Compare(a.Code, b.Code))
	})
	for _, s := range c.sources {
		out.Sources = append(out.Sources, *s)
	}
	slices.SortFunc(out.Sources, func(a, b ops.AttackSource) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Address, b.Address), cmp.Compare(a.Kind, b.Kind))
	})
	out.Sources = out.Sources[:min(len(out.Sources), maxBusiest)]
	return out
}
