package redact

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// Files and commands that hold a secret at a fixed place, and names that stand in a field of their own.
var (
	// .netrc. A host without a dot counts only where a file or a quoted text starts, else "this machine needs a login …" would match.
	netrc = regexp.MustCompile(`(?m)(?:(?:^[ \t]*|["'])(?:machine\s{1,40}\S{1,255}|default)|\bmachine\s{1,40}[^\s.\d]{0,64}[.\d]\S{0,255})(?:\s{1,40}(?:login|account)\s{1,40}\S{1,255}){1,2}\s{1,40}password\s{1,40}("[^"\n]*"|\S+)`)
	// .pgpass: host:port:database:user:password. Only ports of PostgreSQL, because "file:12:5:warning:text" looks the same.
	pgpass = regexp.MustCompile(`(?m)(?:^|[\s"'=])(?:[\w./*-]{1,255}|\[[\da-fA-F:.]{2,45}\]):(?:54\d\d|643\d|\*):(?:[^:\s\\]|\\.){1,255}:(?:[^:\s\\]|\\.){1,255}:(\S+)`)
	// "sendmail -ap password", "openssl enc -k password", also as a list of arguments
	mailFlag    = regexp.MustCompile(`(?i)\b(?:sendmail|ssmtp|msmtp|swaks)\b[^\n|;&]{0,500}?[\s"']-ap(?:["'][ \t]*,[ \t]*|[ \t]+|=)?`)
	opensslFlag = regexp.MustCompile(`\bopenssl\b[^\n|;&]{0,500}?[\s"']-[kK](?:["'][ \t]*,[ \t]*|[ \t]+)`)
	// "user:password@host", without the name of a protocol
	signInAt = regexp.MustCompile(`(?m)(?:^|[\s"'=(,]|//)([\w.-]{1,64}):([^\s"'<>\[][^\s"'<>]{1,255})`)
	hostAt   = regexp.MustCompile(`^@([\w-]{1,63}(?:\.[\w-]{1,63}){0,8})(:\d{1,5}\b|/\w)?`)
	inputTag = regexp.MustCompile(`(?i)<input\b(?:[^<>"']|"[^"]*"|'[^']*')*`)
	isInput  = regexp.MustCompile(`(?i)\btype\s*=\s*["']?password\b`)
	isButton = regexp.MustCompile(`(?i)\btype\s*=\s*["']?(?:submit|button|reset|image|checkbox|radio)\b`)
	inputID  = regexp.MustCompile(`(?i)\s(?:name|id)\s*=\s*["']?([\w.\[\]-]+)`)
	inputVal = regexp.MustCompile(`(?i)\svalue\s*=\s*`)
	// "name: DB_PASSWORD" and then "value: …", in JSON, YAML, PHP or the output of SQL
	namedPair = regexp.MustCompile(`\b(?:name|key|option_name|meta_key)[\\"']*[ \t]*(?:=>|[:=])[ \t]*[\\"']*([\w.-]+)[\\"']*[ \t]*,?\s{0,80}[\\"']*(?:value|val|option_value|meta_value)[\\"']*[ \t]*(?:=>|[:=])[ \t]*`)
	// what may stand before a value that goes on in the next lines. The name must start the line, so that no visitor can hide lines of a log.
	ownLine  = regexp.MustCompile(`^[ \t]*(?:(?:export|const|-)[ \t]+|define\([ \t]*)?[\w.\[\]$>"'-]*[ \t]*(?:=>|[:=,])[ \t]*$`)
	lineDone = regexp.MustCompile(`^[ \t]*[,;)\]}]*[ \t\r]*(?:\n|$)`)
	heredoc  = regexp.MustCompile(`(?m)^[ \t]*(?:(?:export|const|-)[ \t]+)?([\w.\[\]$>"'-]+)[ \t]*(?:=>|[:=])[ \t]*["']?(?:(?:\$\(|` + "`" + `)[ \t]*cat[ \t]+)?<<[<~-]?[ \t]*["']?(\w+)["']?[ \t\r]*\n`)
)

// Fields of an object that name a secret, with the fields that hold it.
var pairFields = map[string][]string{"name": {"value"}, "key": {"value", "val"}, "option_name": {"option_value"}, "meta_key": {"meta_value"}}

const (
	longestValue = 8 << 10 // of one that spans lines
	mostLines    = 60
)

func credentialSpans(s string, list bool) []span {
	out := []span{}
	add := func(at, next, end int) { out = append(out, span{at: at, next: next, end: end}) }
	for _, m := range matches(netrc, s, linesWith(s, "machine", "default"), 4) {
		add(m[0], m[2], m[3])
	}
	for _, m := range matches(pgpass, s, linesWith(s, ":54", ":643", ":*:"), 0) {
		end := m[3]
		if (m[0] == 0 || s[m[0]-1] == '\n') && strings.IndexByte(" \t\"'=", s[m[0]]) < 0 { // a line of the file, where the rest is the password
			end = lineEnd(s, end)
		}
		add(m[0], m[2], end)
	}
	for find, words := range map[*regexp.Regexp][]string{mailFlag: {"sendmail", "ssmtp", "msmtp", "swaks"}, opensslFlag: {"openssl"}} {
		for _, m := range matches(find, s, linesWith(s, words...), 0) {
			if m[1] < len(s) && s[m[1]] != '-' && s[m[1]] != '\n' {
				add(m[0], m[1], 0)
			}
		}
	}
	for _, m := range matches(signInAt, s, linesWith(s, "@"), 0) {
		if end := passwordEnd(s[m[2]:m[3]], s[m[4]:m[5]]); end > 0 {
			add(m[0], m[4], m[4]+end)
		}
	}
	for _, m := range matches(namedPair, s, linesWith(s, "name", "key"), 2) {
		if name := s[m[2]:m[3]]; SecretKey(name) && !inInput(s, m[0]) {
			out = append(out, span{at: m[0], next: m[1], name: name})
		}
	}
	out = append(out, inputSpans(s)...)
	if list { // the lines of a heredoc would be texts of their own
		return out
	}
	return append(out, heredocSpans(s)...)
}

func lineEnd(s string, from int) int {
	if i := strings.IndexByte(s[from:], '\n'); i >= 0 {
		return from + len(strings.TrimRight(s[from:from+i], " \t\r"))
	}
	return len(s)
}

var (
	// "from:bob@web" and "npm:react@next" are no sign-in
	notUser = []string{"from", "to", "cc", "bcc", "by", "for", "user", "mail", "email", "mailto", "login", "ssh", "sshd", "scp", "sftp", "rsync", "host", "http", "https", "npm", "workspace", "git", "pkg", "file", "link", "patch", "image"}
	// people who sign in to a database or a server, whatever their password looks like
	knownUser = []string{"root", "admin", "administrator", "postgres", "mysql", "mariadb", "redis", "mongo", "rabbitmq", "guest"}
	notHost   = regexp.MustCompile(`^(?:sha\d+|pts|v?\d[\w.-]*|latest|next)$`)
	emailPart = regexp.MustCompile(`^(?:[\p{L}\p{N}._%+-]+@[\w-]+(?:\.[\w-]+)+[,;])*[\p{L}\p{N}._%+-]+$`)
	// a port, a line of a file, the rest of a time, a path or another address
	notPassword = regexp.MustCompile(`^(?:\d{1,5}[:/]|/|[a-zA-Z][\w+.-]*://)`)
	lowerWord   = regexp.MustCompile(`^[a-z._:/@-]*$`)
)

// passwordEnd returns the length of the password in what follows "user:", which may hold an @ itself, or 0.
func passwordEnd(user, rest string) int {
	for at := strings.LastIndexByte(rest, '@'); at > 0; at = strings.LastIndexByte(rest[:at], '@') {
		if m := hostAt.FindStringSubmatch(rest[at:]); m != nil && holdsPassword(user, rest[:at], m[1], m[2] != "") {
			return at
		}
	}
	return 0
}

// holdsPassword tells "shop:Pa55word@db" from an address with a word before it. What it leaves out looks like ordinary text.
func holdsPassword(user, password, host string, goesOn bool) bool {
	user = strings.ToLower(user)
	_, err := netip.ParseAddr(host)
	switch {
	case strings.HasPrefix(password, "//"), slices.Contains(notUser, user), err != nil && notHost.MatchString(host), plainWord.MatchString(password):
		return false
	case err != nil && strings.Contains(host, ".") && emailPart.MatchString(password): // hidden as an address of a person
		return false
	case slices.Contains(knownUser, user):
		return true
	case notPassword.MatchString(password), strings.ContainsAny(password, ":/@") && lowerWord.MatchString(password):
		return false
	case goesOn:
		return true
	}
	return len(password) >= 6 && !lowerWord.MatchString(password)
}

// inInput leaves the fields of a form to inputSpans, which knows a button from a password.
func inInput(s string, at int) bool {
	before := s[max(0, at-500):at]
	i := strings.LastIndexByte(before, '<')
	return i >= 0 && strings.HasPrefix(strings.ToLower(before[i:]), "<input")
}

// inputSpans finds what a page has filled into the field of a password or token.
func inputSpans(s string) []span {
	out := []span{}
	for _, m := range matches(inputTag, s, linesWith(s, "<input"), 3) {
		tag := s[m[0]:m[1]]
		secret := isInput.MatchString(tag)
		for _, name := range inputID.FindAllStringSubmatch(tag, -1) {
			secret = secret || SecretKey(name[1]) && !isButton.MatchString(tag)
		}
		if at := inputVal.FindStringIndex(tag); secret && at != nil {
			out = append(out, span{at: m[0], next: m[0] + at[1]})
		}
	}
	return out
}

// heredocSpans finds the lines between "PASSWORD=$(cat <<END" or "$password = <<<END" and END.
func heredocSpans(s string) []span {
	out := []span{}
	for _, m := range matches(heredoc, s, only(s, linesWith(s, nameWords...), func(l string) bool { return strings.Contains(l, "<<") }), 0) {
		if !SecretKey(s[m[2]:m[3]]) {
			continue
		}
		word, from := s[m[4]:m[5]], m[1]
		for at, lines := from, 0; at < len(s) && lines < mostLines; lines++ {
			text := strings.TrimLeft(s[at:], " \t")
			if rest, ok := strings.CutPrefix(text, word); ok && !inWord(rest, 0) {
				if at > from {
					out = append(out, span{at: m[0], next: from, end: at - 1})
				}
				break
			}
			i := strings.IndexByte(s[at:], '\n')
			if i < 0 {
				break
			}
			at += i + 1
		}
	}
	return out
}

// closingQuote returns where a quoted value ends that goes on in the next lines, or 0.
func closingQuote(s string, from int, found string) int {
	if found == "" || found[0] != '"' && found[0] != '\'' {
		return 0
	}
	at := from + len(found)
	if at >= len(s) || s[at] != '\n' && s[at] != '\r' {
		return 0
	}
	before := s[max(0, from-200):from]
	if i := strings.LastIndexByte(before, '\n'); i >= 0 {
		before = before[i+1:]
	} else if from > 200 {
		return 0
	}
	if !ownLine.MatchString(before) || len(found) > 1 && found[len(found)-1] == found[0] {
		return 0
	}
	window := s[at:min(len(s), at+longestValue)]
	for i, lines := 0, 0; i < len(window) && lines <= mostLines; i++ {
		switch window[i] {
		case '\n':
			lines++
		case '\\':
			i++
		case found[0]:
			if !lineDone.MatchString(window[i+1:]) {
				return 0
			}
			return at + i + 1
		}
	}
	return 0
}
