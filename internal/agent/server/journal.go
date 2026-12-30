package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/render"
)

const (
	journalReadBytes = 128 << 20 // of what journalctl prints while it looks for a text
	journalReadTime  = 15 * time.Second
	journalAnswer    = 256 << 10 // JSON can need several bytes for one, and a message has a fixed maximum size
	journalLine      = 4 << 10
)

// journalUnits are the units of a source. A pattern also finds those that systemd doesn't know any more.
var journalUnits = map[string][]string{
	"panel": {
		sshRevertUnit + "*.service", revertUnit + "*.service",
		"bulwarkcp-agent.service", "bulwarkcp-api.service", "bulwarkcp-worker.service", "bulwarkcp-update.service",
		render.FirewallUnit, render.BlocksUnit, render.LocalPortsUnit, render.SSHRevertUnit,
	},
	"nginx": {"nginx.service"}, "mariadb": {"mariadb.service"}, "postgresql": {"postgresql.service", "postgresql@*.service"},
	"docker": {"docker.service", "containerd.service"}, "crowdsec": {"crowdsec.service", "crowdsec-firewall-bouncer.service"},
	"fail2ban": {"fail2ban.service"}, "ssh": {"ssh.service", "ssh.socket", "ssh@*.service"},
}

// signInEntries selects what sshd, sudo, su and login wrote themselves. Every user can log under their names, but journald records who it
// was. sudo writes as the user who called it, so there the program counts.
var signInEntries = slices.Concat(logcount.SSHEntries, []string{
	"+", "_EXE=/usr/bin/sudo", "+", "_UID=0", "SYSLOG_IDENTIFIER=sudo", "SYSLOG_IDENTIFIER=su", "SYSLOG_IDENTIFIER=login",
})

func journalArgs(in ops.JournalReadIn) []string {
	args := []string{"--no-pager", "--quiet", "--reverse", "--output=json", "--output-fields=MESSAGE,SYSLOG_IDENTIFIER,_COMM,_PID,_UID,_CAP_EFFECTIVE,_TRANSPORT"}
	if in.Search == "" && in.Source != "signin" { // journalctl could only look for a pattern, and would count lines of tenants that are left out later
		args = append(args, "--lines="+strconv.Itoa(in.Lines))
	}
	if in.Since > 0 {
		args = append(args, "--since=@"+strconv.FormatInt(in.Since, 10))
	}
	if in.Priority != "" {
		args = append(args, "--priority="+in.Priority)
	}
	switch in.Source {
	case "all":
		return args
	case "kernel":
		return append(args, "_TRANSPORT=kernel")
	case "signin":
		return append(args, signInEntries...)
	}
	units, ok := journalUnits[in.Source]
	if !ok { // php8.4-fpm, checked by its rule
		units = []string{in.Source + ".service"}
	}
	for _, unit := range units {
		args = append(args, "--unit="+unit)
	}
	return args
}

func (a *Agent) JournalRead(ctx context.Context, in ops.JournalReadIn) (out ops.JournalReadOut, err error) {
	users, err := readJournalUsers()
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, journalReadTime)
	defer cancel()
	budget := &logcount.Budget{Bytes: journalReadBytes, Until: time.Now().Add(journalReadTime - 3*time.Second)}
	page := &journalPage{search: strings.ToLower(in.Search), signIn: in.Source == "signin", users: users, left: journalAnswer, lines: in.Lines}
	err = pipe(func(w io.Writer) error {
		text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Journalctl, Args: journalArgs(in), Stdout: w, OKExit: map[int]bool{1: true}}) // 1: nothing found
		if err == nil && strings.TrimSpace(text) != "" && !strings.HasPrefix(text, "Failed to add filter for units:") {             // no unit of the pattern
			err = errors.New("journalctl reported a problem")
		}
		return err
	}, func(r io.Reader) error {
		err := budget.Lines(r, func(line []byte) {
			if page.add(line) {
				budget.Bytes = 0 // the page is full
			}
		})
		if budget.Spent {
			cancel()
		}
		return err
	})
	late := budget.Spent || errors.Is(ctx.Err(), context.DeadlineExceeded) // more than the time was enough for
	if err != nil && !late {
		return out, fmt.Errorf("read the system log: %w", err)
	}
	out.Lines = page.result()
	out.Truncated = page.cut || late && len(out.Lines) < in.Lines
	return out, nil
}

// Entries are hidden in portions. A key goes over several lines, so each portion also sees older ones, which come later.
const (
	journalPortion = 500
	journalOlder   = 200 // more than a key has lines
)

// journalPage collects the newest entries first. It searches and counts only what is left after the secrets are hidden: otherwise
// somebody could find a secret by asking for one letter after the other.
type journalPage struct {
	search string // in lower case
	signIn bool
	users  journalUsers
	lines  int
	left   int  // bytes
	cut    bool // the page was full before it had all the lines
	raw    []string
	found  []string
}

// add reports whether the page is full.
func (p *journalPage) add(line []byte) bool {
	if p.full() {
		return true
	}
	var e journalEntry
	if json.Unmarshal(line, &e) != nil || p.signIn && (!e.privileged() || p.users.tenant(e)) {
		return false
	}
	text, ok := e.text(p.users.name(e))
	if !ok {
		return false
	}
	p.raw = append(p.raw, text)
	if len(p.raw) >= journalPortion+journalOlder {
		p.take(journalPortion)
	}
	return p.full()
}

func (p *journalPage) full() bool { return p.cut || len(p.found) >= p.lines }

// take hides secrets in all that is waiting and keeps what matches among the newest n.
func (p *journalPage) take(n int) {
	texts := slices.Clone(p.raw)
	slices.Reverse(texts)
	texts = hideSecrets(texts)
	slices.Reverse(texts)
	for _, text := range texts[:n] {
		if p.full() {
			break
		}
		if !strings.Contains(strings.ToLower(text), p.search) {
			continue
		}
		text = cutText(text, journalLine)
		if p.left -= len(text); p.left < 0 {
			p.cut = true
			break
		}
		p.found = append(p.found, text)
	}
	p.raw = slices.Clone(p.raw[n:])
}

// result puts the oldest line first.
func (p *journalPage) result() []string {
	if len(p.raw) > 0 {
		p.take(len(p.raw))
	}
	out := append([]string{}, p.found...)
	slices.Reverse(out)
	return out
}

func hideSecrets(texts []string) []string {
	mask := new(redact.Masker)
	masked := mask.Lines(texts)
	addresses := []string{} // an admin needs them to see who it was
	for label, value := range mask.Addresses() {
		addresses = append(addresses, label, value)
	}
	restore := strings.NewReplacer(addresses...)
	for i, text := range masked {
		masked[i] = strings.ReplaceAll(restore.Replace(text), "\n", " ") // one entry stays one line, so nobody can invent another one
	}
	return masked
}

// journalUsers names who wrote an entry. Everybody can log under any program's name, but not under another user.
type journalUsers struct {
	names   map[string]string
	tenants []tenant
}

func readJournalUsers() (u journalUsers, err error) {
	if u.tenants, err = tenants(); err != nil {
		return u, fmt.Errorf("find the users of sites and stacks: %w", err)
	}
	passwd, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return u, err
	}
	u.names = map[string]string{}
	for line := range strings.Lines(string(passwd)) {
		if f := strings.Split(line, ":"); len(f) > 2 && u.names[f[2]] == "" {
			u.names[f[2]] = f[0]
		}
	}
	return u, nil
}

func (u journalUsers) find(e journalEntry) (t tenant, found bool) {
	uid, err := strconv.Atoi(journalField(e.UID))
	i := slices.IndexFunc(u.tenants, func(t tenant) bool { return t.has(uid) })
	if err != nil || i < 0 {
		return t, false
	}
	return u.tenants[i], true
}

func (u journalUsers) tenant(e journalEntry) bool { _, found := u.find(e); return found }

// name is empty for root and for the system itself.
func (u journalUsers) name(e journalEntry) string {
	uid, from := journalField(e.UID), journalField(e.Transport)
	if t, ok := u.find(e); ok {
		return t.name
	}
	switch {
	case uid == "0", uid == "" && slices.Contains([]string{"kernel", "driver", "audit"}, from):
		return ""
	case uid == "":
		return "?"
	case u.names[uid] != "":
		return u.names[uid]
	}
	return uid
}

func cutText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "") + "…"
}

type journalEntry struct {
	Time    string `json:"__REALTIME_TIMESTAMP"` // microseconds
	Message any    `json:"MESSAGE"`
	Name    any    `json:"SYSLOG_IDENTIFIER"`
	Command any    `json:"_COMM"`
	PID     any    `json:"_PID"`
	UID     any    `json:"_UID"`
	Caps    any    `json:"_CAP_EFFECTIVE"`
	// Transport is how it came: kernel, syslog, stdout, …
	Transport any `json:"_TRANSPORT"`
}

var colors = lazyre.New(`\x1b\[[0-9;?]*[A-Za-z]`)

// privileged tells sudo from a site that runs code of its own inside sudo's program, see logcount.
func (e journalEntry) privileged() bool {
	const setuid = 1 << 7
	have, err := strconv.ParseUint(journalField(e.Caps), 16, 64)
	return journalField(e.UID) == "0" || err == nil && have&setuid != 0
}

// text writes an entry like journalctl does: time, program, number and message. The user stands where no program can write.
func (e journalEntry) text(user string) (string, bool) {
	at, err := strconv.ParseInt(e.Time, 10, 64)
	if err != nil {
		return "", false
	}
	name := journalField(e.Name)
	if name == "" {
		name = journalField(e.Command)
	}
	if pid := journalField(e.PID); pid != "" {
		name += "[" + pid + "]"
	}
	message := journalField(e.Message)
	if e.Message == nil {
		message = "(this message is too long to show)"
	}
	name = strings.Join(strings.Fields(redact.Clean(name)), " ")
	message = strings.TrimSpace(redact.Clean(colors.ReplaceAllString(message, "")))
	if user != "" {
		user = "(" + user + ") "
	}
	return time.UnixMicro(at).Format(time.RFC3339) + " " + user + cutText(name, 100) + ": " + cutText(message, journalLine), true
}

// journalField reads a text, which comes as a list of bytes if it holds something that can't be printed. A field that is there several
// times is a list of texts; the first one counts.
func journalField(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []any:
		text := make([]byte, 0, len(v))
		for _, item := range v {
			switch item := item.(type) {
			case float64:
				text = append(text, byte(item))
			default:
				return journalField(item)
			}
		}
		return string(text)
	}
	return ""
}
