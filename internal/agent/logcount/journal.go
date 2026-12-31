package logcount

import (
	"encoding/json"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// The journal is asked for entries whose origin journald has recorded itself, see the callers. Their text can still be chosen by others:
// a client names any user it likes.

// entry is a line of "journalctl --output=json". Text that isn't UTF-8 comes as a list of numbers and long text as null: neither is
// something that the programs here write.
type entry struct {
	Message any `json:"MESSAGE"`
	Unit    any `json:"UNIT"`
	Origin  any `json:"_SYSTEMD_UNIT"`
	ID      any `json:"MESSAGE_ID"`
	PID     any `json:"_PID"`
	UID     any `json:"_UID"`
	Caps    any `json:"_CAP_EFFECTIVE"`
}

func parseEntry(line []byte) (e entry, ok bool) { return e, json.Unmarshal(line, &e) == nil }

func text(v any) string {
	s, _ := v.(string)
	return s
}

// maxKeys bounds lists whose keys others can multiply.
const maxKeys = 50_000

// SSH counts sign-ins. Entries may come in any order.
type SSH struct {
	Failed, Accepted, Root int64
	Spent                  bool // there were more sources than are counted
	// Each, if set, gets the source of every failure. It is the zero address when sshd names none.
	Each     func(netip.Addr)
	sources  sources
	distinct map[netip.Addr]bool
	// A connection that gave a wrong password also says that it was closed. It counts as often as it failed, but at least once.
	failed, closed map[string]bool
}

var (
	// The name of the user comes before the address and may hold anything, so only the end of the line counts.
	sshFailed   = regexp.MustCompile(`(?s)\AFailed \S+ for .* from (\S+) port [0-9]+ ssh2(?:: \S+ SHA256:\S+)?\z`)
	sshClosed   = regexp.MustCompile(`(?s)\A(?:Connection (?:closed|reset) by|Disconnected from) (?:authenticating|invalid) user .* (\S+) port [0-9]+ \[preauth\]\z`)
	sshAccepted = regexp.MustCompile(`\AAccepted \S+ for (\S+) from \S+ port [0-9]+ ssh2`)
)

func (s *SSH) Line(line []byte) {
	e, ok := parseEntry(line)
	if !ok {
		return
	}
	message, pid := text(e.Message), text(e.PID)
	if m := sshAccepted.FindStringSubmatch(message); m != nil {
		s.Accepted++
		if m[1] == "root" {
			s.Root++
		}
		return
	}
	if m := sshFailed.FindStringSubmatch(message); m != nil {
		s.failed = remember(s.failed, pid)
		if s.closed[pid] {
			delete(s.closed, pid)
			return
		}
		s.count(m[1])
		return
	}
	if m := sshClosed.FindStringSubmatch(message); m != nil && !s.failed[pid] {
		s.closed = remember(s.closed, pid)
		s.count(m[1])
	}
}

// remember forgets everything when there is too much of it, which makes some connections count twice.
func remember(set map[string]bool, key string) map[string]bool {
	if set == nil || len(set) >= maxKeys {
		set = map[string]bool{}
	}
	set[key] = true
	return set
}

func (s *SSH) count(source string) {
	s.Failed++
	a, err := netip.ParseAddr(source)
	if s.Each != nil {
		s.Each(a)
	}
	if err != nil {
		return
	}
	s.sources.add(a)
	if s.distinct == nil {
		s.distinct = map[netip.Addr]bool{}
	}
	if a = network(a); s.distinct[a] {
		return
	}
	if len(s.distinct) >= maxKeys {
		s.Spent = true
		return
	}
	s.distinct[a] = true
}

func (s *SSH) Sources() int64        { return int64(len(s.distinct)) }
func (s *SSH) BusiestPercent() int64 { return s.sources.busiestPercent() }

// Sudo counts what sudo itself has written.
type Sudo struct{ Uses, Refusals int64 }

// Line takes "tran : TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/bin/ls", and with a reason before TTY when sudo refused.
func (s *Sudo) Line(line []byte) {
	e, ok := parseEntry(line)
	if !ok || !e.privileged() {
		return
	}
	who, what, ok := strings.Cut(strings.TrimLeft(text(e.Message), " "), " : ")
	if !ok || strings.ContainsAny(who, " (") || strings.HasPrefix(what, "(command continued)") {
		return
	}
	switch at := sudoCall.FindStringIndex(what); {
	case at == nil: // only a remark, such as "unable to resolve host"
	case at[0] == 0:
		s.Uses++
	default:
		s.Refusals++
	}
}

// sudoCall is where the description of the call begins. Its end, the command, is missing when the rest is very long.
var sudoCall = regexp.MustCompile(`(?:^| ; )(?:TTY|PWD|HOST)=`)

// privileged tells sudo from a site that runs code of its own inside sudo's program: without the right to become root the loader takes
// LD_PRELOAD. A very short run leaves no capabilities behind, so there the user decides.
func (e entry) privileged() bool {
	const setuid = 1 << 7
	caps := text(e.Caps)
	if caps == "" {
		return text(e.UID) == "0"
	}
	have, err := strconv.ParseUint(caps, 16, 64)
	return err == nil && have&setuid != 0
}

// Messages of systemd, see systemd/sd-messages.h.
const (
	UnitFailed    = "d9b373ed55a64feb8242e02dbe79a49c"
	UnitRestarted = "5eb03494b6584870a536b337290809b3"
	// again is how often a unit fails or restarts until it counts as failing again and again.
	again = 3
)

// SSHEntries selects what sshd wrote, on every supported system. journald records user and transport itself, and only root can log as
// root, so no local user forges such an entry. The unit isn't asked for: journald often misses it for a connection that ends at once.
var SSHEntries = []string{"_UID=0", "_TRANSPORT=syslog", "SYSLOG_IDENTIFIER=sshd", "SYSLOG_IDENTIFIER=sshd-session"}

// ownCommands are the units in which the agent runs single commands, see exec.Host. That one of them fails is an answer, no fault.
const ownCommands = "bulwarkcp-job-"

// Units counts services that failed.
type Units struct {
	Failures int64
	Spent    bool
	units    map[string]*[2]int64
}

func (u *Units) Line(line []byte) {
	e, ok := parseEntry(line)
	if !ok || strings.HasPrefix(text(e.Unit), ownCommands) {
		return
	}
	kind := 0
	switch text(e.ID) {
	case UnitFailed:
		u.Failures++
	case UnitRestarted:
		kind = 1
	default:
		return
	}
	name := text(e.Unit)
	if template, _, ok := strings.Cut(name, "@"); ok { // each connection may have an instance of its own
		name = template
	}
	if u.units == nil {
		u.units = map[string]*[2]int64{}
	}
	if u.units[name] == nil {
		if len(u.units) >= maxKeys {
			u.Spent = true
			return
		}
		u.units[name] = new([2]int64)
	}
	u.units[name][kind]++
}

func (u *Units) FailingAgain() (n int64) {
	for _, counts := range u.units {
		if max(counts[0], counts[1]) >= again {
			n++
		}
	}
	return n
}

// Origins counts the entries of each unit that wrote them.
type Origins struct {
	Of map[string]int64 // only units that are in it already
}

func (o *Origins) Line(line []byte) {
	if e, ok := parseEntry(line); ok {
		if _, known := o.Of[text(e.Origin)]; known {
			o.Of[text(e.Origin)]++
		}
	}
}

// Entries counts all.
type Entries struct{ N int64 }

func (c *Entries) Line(line []byte) {
	if _, ok := parseEntry(line); ok {
		c.N++
	}
}
