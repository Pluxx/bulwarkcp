package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// account is somebody who is root or can become it.
type account struct {
	name     string
	uid, gid int
	home     string
	groups   []string
	password bool // has one
	locked   bool // PAM lets such an account in with a key, sshd alone doesn't
	expired  bool
	shell    bool
	program  string // the shell itself
}

// maxAdmins bounds the work: sshd is asked once for each.
const maxAdmins = 50

// accountName keeps names out that would mean something in the arguments of sshd.
var accountName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*\$?$`)

func serverAdmins() ([]account, error) {
	texts := map[string]string{}
	for _, file := range []string{"passwd", "group", "shadow"} {
		text, err := os.ReadFile("/etc/" + file)
		if err != nil {
			return nil, err
		}
		texts[file] = string(text)
	}
	return adminsOf(parseAccounts(texts["passwd"], texts["group"], texts["shadow"], time.Now()), sudoRules(readSudoers())), nil
}

func parseAccounts(passwd, group, shadow string, now time.Time) []account {
	secrets, names, members := map[string][]string{}, map[int]string{}, map[string][]string{}
	for line := range strings.Lines(shadow) {
		if f := strings.Split(strings.TrimSpace(line), ":"); len(f) > 7 {
			secrets[f[0]] = f
		}
	}
	for line := range strings.Lines(group) {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) != 4 {
			continue
		}
		if gid, err := strconv.Atoi(f[2]); err == nil {
			names[gid] = f[0]
		}
		for member := range strings.SplitSeq(f[3], ",") {
			members[member] = append(members[member], f[0])
		}
	}
	var out []account
	for line := range strings.Lines(passwd) {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) != 7 || !accountName.MatchString(f[0]) {
			continue
		}
		uid, err1 := strconv.Atoi(f[2])
		gid, err2 := strconv.Atoi(f[3])
		if err1 != nil || err2 != nil {
			continue
		}
		a := account{name: f[0], uid: uid, gid: gid, home: f[5], groups: append(members[f[0]], names[gid]), shell: isShell(f[6]), program: f[6]}
		if s := secrets[a.name]; s != nil {
			a.locked = strings.HasPrefix(s[1], "!")
			a.password = len(s[1]) > 1 && !strings.ContainsAny(s[1][:1], "!*")
			a.expired = shadowExpired(s, now.Unix()/86400)
		}
		out = append(out, a)
	}
	return out
}

// shadowExpired is also true when the password has to be changed first: PAM asks for that before it opens a shell, after a key as well.
func shadowExpired(fields []string, today int64) bool {
	day := func(i int) (int64, bool) {
		n, err := strconv.ParseInt(fields[i], 10, 64)
		return n, err == nil && n >= 0
	}
	if end, ok := day(7); ok && today >= end {
		return true
	}
	changed, known := day(2)
	longest, limited := day(4)
	return known && (changed == 0 || limited && today > changed+longest)
}

// shellRuns follows sshd, which refuses an account without a program for its shell.
func shellRuns(program string) bool {
	if program == "" {
		program = "/bin/sh"
	}
	st, err := os.Stat(program)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
}

// nologin files keep everybody but root out.
func loginsClosed() bool { return exists("/etc/nologin") || exists("/run/nologin") }

func isShell(program string) bool {
	return !slices.Contains([]string{"nologin", "false", "sync", "halt", "shutdown"}, path.Base(program)) // without one it is /bin/sh
}

// adminsOf leaves out accounts that sudo would ask for a password they don't have.
func adminsOf(all []account, rules []sudoRule) []account {
	var out []account
	for _, a := range all {
		root := a.uid == 0 || a.shell && slices.ContainsFunc(rules, func(r sudoRule) bool { return r.covers(a) && (r.free || a.password) })
		if root && len(out) < maxAdmins {
			out = append(out, a)
		}
	}
	return out
}

// sudoRule lets somebody run everything as root.
type sudoRule struct {
	who  string // a user, a %group or ALL
	free bool   // sudo asks for no password
}

func (r sudoRule) covers(a account) bool {
	if group, ok := strings.CutPrefix(r.who, "%"); ok {
		return slices.Contains(a.groups, group)
	}
	return r.who == a.name || r.who == "ALL"
}

var (
	listComma = regexp.MustCompile(`\s*,\s*`)
	// Who and where, then as whom, tags and the command ALL.
	sudoLine = regexp.MustCompile(`^(\S+)\s+(\S+?)\s*=\s*(?:\(([^():]*)(?::[^()]*)?\)\s*)?((?:[A-Z_]+\s*:\s*)*)ALL(?:\s*,.*)?$`)
)

// sudoRules understands the plain rules that people and cloud images write. What it can't read, such as aliases, counts as no rule:
// then an account is missing here, and the panel is more careful than it has to be.
func sudoRules(text string) (rules []sudoRule) {
	for line := range strings.Lines(strings.ReplaceAll(text, "\\\n", " ")) {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(listComma.ReplaceAllString(line, ","))
		m := sudoLine.FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(line, "Defaults") || !slices.Contains(strings.Split(m[2], ","), "ALL") {
			continue
		}
		as := strings.Split(strings.TrimSpace(m[3]), ",")
		if strings.Contains(line, "(") && !slices.Contains(as, "ALL") && !slices.Contains(as, "root") {
			continue
		}
		for who := range strings.SplitSeq(m[1], ",") {
			if who == "ALL" || accountName.MatchString(strings.TrimPrefix(who, "%")) {
				rules = append(rules, sudoRule{who: who, free: strings.Contains(m[4], "NOPASSWD")})
			}
		}
	}
	return rules
}

const sudoersFolder = "/etc/sudoers.d"

// readSudoers returns nothing if sudo isn't there or wouldn't read its files either.
func readSudoers() string {
	if !exists("/usr/bin/sudo") {
		return ""
	}
	text, err := readTrusted("/etc/sudoers")
	if err != nil {
		return ""
	}
	if !strings.Contains(text, "includedir "+sudoersFolder) {
		return text
	}
	files, _ := filepath.Glob(sudoersFolder + "/*") // fails only on a bad pattern
	for _, file := range files {
		if name := path.Base(file); strings.Contains(name, ".") || strings.HasSuffix(name, "~") { // sudo skips them
			continue
		}
		if more, err := readTrusted(file); err == nil {
			text += "\n" + more
		}
	}
	return text
}

const maxSudoers = 1 << 20

var errUntrusted = errors.New("not a plain file that only root can change")

func readTrusted(file string) (string, error) {
	st, err := os.Lstat(file)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o022 != 0 || st.Size() > maxSudoers || ownerOf(st) != 0 {
		return "", errUntrusted
	}
	text, err := os.ReadFile(file)
	return string(text), err
}

// adminLogin is what sshd does with an account.
type adminLogin struct {
	account
	keys              int // that sshd accepts for it
	byKey, byPassword bool
}

func (l adminLogin) canSignIn() bool { return l.byKey || l.byPassword }

// adminLogins asks sshd about each account, and a process outside the sandbox for its keys: the agent can't see home folders.
func adminLogins(ctx context.Context, all []account) (out []adminLogin, password bool, root string, err error) {
	ask := keyQuestion{}
	closed := loginsClosed()
	for _, a := range all {
		v, err := sshdConfig(ctx, a.name)
		if err != nil {
			return nil, false, "", err
		}
		l := adminLogin{account: a}
		open := !a.expired && a.shell && shellRuns(a.program) && (a.uid == 0 || !closed) && v.admits(a.name, a.groups) && v.is("forcecommand", "none") && (!a.locked || v.is("usepam", "yes"))
		isRoot := a.uid == 0
		l.byKey = open && v.key() && (!isRoot || v.keysForRoot())
		l.byPassword = open && a.password && v.password() && (!isRoot || v.rootLogin() == "yes")
		password = password || v.password()
		if a.name == "root" {
			root = v.rootLogin()
		}
		if l.byKey {
			ask.Accounts = append(ask.Accounts, keysOf(a, v))
		}
		out = append(out, l)
	}
	counts, err := countKeys(ctx, ask)
	if err != nil {
		return nil, false, "", err
	}
	for i := range out {
		out[i].keys = counts[out[i].name]
		out[i].byKey = out[i].keys > 0
	}
	return out, password, root, nil
}

func ownerOf(st fs.FileInfo) int { return int(statOf(st).Uid) }
