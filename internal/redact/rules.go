package redact

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type rule struct {
	find  *regexp.Regexp
	put   string
	words []string // a line without any of them, in lower case, has nothing to find
}

// Whole values and the known shapes of tokens.
var secretRules = []rule{
	{regexp.MustCompile(`(?i)\b((?:proxy-)?authorization|(?:set-)?cookie|x-(?:api-key|csrf-token|auth-token))(["']?\s*[:=]\s*)[^\r\n]+`), "${1}${2}" + hidden, []string{"authorization", "cookie", "x-api-key", "x-csrf-token", "x-auth-token"}},
	{regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^\s/"'<>]+@`), "${1}" + hidden + "@", []string{"://"}},
	{regexp.MustCompile(`(?i)(hooks\.slack\.com/[a-z]+/|discord(?:app)?\.com/api/webhooks/|\.webhook\.office\.com/|api\.telegram\.org/bot)[^\s"'<>]+`), "${1}" + hidden, []string{"hooks.slack.com", "discord", ".webhook.office.com", "api.telegram.org"}},
	{regexp.MustCompile(`\beyJ[\w-]{5,}\.[\w-]{5,}(?:\.[\w-]*)?`), hidden, []string{"eyj"}},
	{regexp.MustCompile(`\b(?:sk-|[sr]k_(?:live|test)_|whsec_|gh[pousr]_|github_pat_|glpat-|glsa_|xox[a-z]-|xapp-|bcp_|dop_v1_|dckr_pat_|shpat_|pypi-|hf_|npm_)[\w-]{10,}`), hidden, []string{"sk-", "_live_", "_test_", "whsec_", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "glpat-", "glsa_", "xox", "xapp-", "bcp_", "dop_v1_", "dckr_pat_", "shpat_", "pypi-", "hf_", "npm_"}},
	{regexp.MustCompile(`\bSG\.[\w-]{10,}\.[\w-]{10,}|\bya29\.[\w-]{20,}`), hidden, []string{"sg.", "ya29."}},
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b|\bAIza[\w-]{30,}`), hidden, []string{"akia", "asia", "aiza"}},
	{regexp.MustCompile(`\$(?:apr1|1|2[abxy]|5|6|7|y|gy|argon2(?:id|i|d)?)\$[^\s"':]{20,}|\{S?SHA\d*\}[A-Za-z0-9+/=]{20,}`), hidden, []string{"$", "{ssha", "{sha"}},
}

var (
	bearer = regexp.MustCompile(`(?i)\b(bearer|basic)(\s+)([a-z0-9._~+/=-]{8,})`)
	// A password with a slash in it, as people paste them into addresses.
	slashed = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*)://([^\s/:@"'<>]*):([^\s"'<>]*)@`)
	port    = regexp.MustCompile(`^\d{1,5}(?:/|$)`)
	account = regexp.MustCompile(`(?i)^(?:postgres|pgsql|mysql|maria|mongo|redis|valkey|amqp|smtp|s?ftp|ldap)`)

	// "name=", "name: ", "name' => " and "[name] = ", also URL-encoded
	assignment = regexp.MustCompile(`([\p{L}\p{N}_.-]+)(?:%5D|%22|[\\"'\]])*[ \t]*(?:=>|[:=：＝]|%3D|%3A)[ \t]*`)
	// "define('NAME', ", "fastcgi_param NAME "
	directive = regexp.MustCompile(`(?i)(?:\bdefine\s*\(\s*["'](\w+)["']\s*,\s{0,80}|\b(?:(?:fastcgi|uwsgi|scgi)_param|proxy_set_header|setenv|requestheader\s+set)\s+["']?([\w-]+)["']?[ \t])[ \t]*`)
	// in a list of arguments the value is the next item or line
	longFlag  = regexp.MustCompile(`(-{1,2}[A-Za-z][\w-]*)(?:["'][ \t]*,\s{0,40}|["']?[ \t]*\r?\n[ \t]*-[ \t]+|["']?[ \t]+|\n)`)
	prompt    = regexp.MustCompile(`(?i)\b(?:password|passphrase|passcode|pin|token|secret)\s+(?:for|of)\s[^\r\n:=]{1,80}[:=][ \t]+`)
	value     = regexp.MustCompile(`^(?:\[[^\]\r\n]*\]?|\{[^}\r\n]*\}?|\\"(?:[^"\\\r\n]|\\\\+[^"\r\n])*(?:\\")?|"(?:[^"\\\r\n]|\\.)*"?|'(?:[^'\\\r\n]|\\.)*'?|[^\s"'&,;]+(?:[&,;][^\s"'&,;]+)*)`)
	parameter = regexp.MustCompile(`&[\w.%\[\]-]+=`)
	// answers that say whether there is a secret, not which
	plainWord = regexp.MustCompile(`(?i)^(?:[|>][-+0-9]*|\\?["']?(?:yes|no|true|false|on|off|null|nil|none|empty|\[secret\])?\\?["']?[).\]}]*)$`)
	fewDigits = regexp.MustCompile(`^\d{1,3}(?:[\s&,;)]|$)`)

	// Short flags mean different things to different programs, so they count only after one of these.
	program  = regexp.MustCompile(`(?i)\b(?:(mysql\w*|mariadb[\w-]*|mongo\w*|sshpass|7z[ar]?)|(redis-cli|valkey-cli)|(curl|wget|https?|ab|siege)|((?:docker|podman|oras|helm registry)[ \t"',]{1,4}login))["']?[\s,]`)
	flagP    = regexp.MustCompile(`((?:^|\s)-p)(?:'[^'\n]*'?|"[^"\n]*"?|[^\s"']+)`)
	flagPGap = regexp.MustCompile(`((?:^|\s)-p\s+)(?:'[^'\n]*'?|"[^"\n]*"?|[^\s"'-][^\s"']*)`)
	quotedP  = regexp.MustCompile(`(["']-p)[^\s"',\[\]][^\s"',\]]*`)
	// "-p", "value" in a list, also as lines of YAML
	listP = regexp.MustCompile(`((?:["']-p["'][ \t]*,\s{0,40}|\s-[ \t]+-p[ \t]*\r?\n[ \t]*-[ \t]+))("[^"\n]*"|'[^'\n]*'|[^\s"',\[\]-][^\s"',\]]*)`)
	listA = regexp.MustCompile(`((?:["']-a["'][ \t]*,\s{0,40}|\s-[ \t]+-a[ \t]*\r?\n[ \t]*-[ \t]+))("[^"\n]*"|'[^'\n]*'|[^\s"',\[\]-][^\s"',\]]*)`)
	flagA = regexp.MustCompile(`((?:^|\s)-a\s+)[^\s"']+`)
	flagU = regexp.MustCompile(`((?:^|\s)(?:-[uUaA]|--user|--proxy-user)[\s=]*["']?[^\s:"'=]+:)[^\s"']+`)

	// Frames of a stack trace show the arguments. The first one of a connection only says where to.
	connection = regexp.MustCompile(`(?i)(?:\bPDO(?:->|::)(?:__construct|connect)|\bnew\s+PDO|\bcreate(?:Pdo)?Connection|\bmysqli?(?:_real)?_p?connect|\bmysqli(?:->|::)(?:__construct|\w*connect|change_user)|\bpg_p?connect|\bldap_bind|\bftp_login)\(`)
	signIn     = regexp.MustCompile(`(?i)(?:\b(?:login|signin|authenticate|auth|attempt|crypt|hash_hmac|password_\w+|set\w*password|ssh2_auth_\w+)|->\w*password\w*)\(`)
)

func hideSecrets(s string, list bool) string {
	s = hidePrivateKeys(s, list)
	apply := func(r rule) {
		s = onLines(s, func(l string) string { return r.find.ReplaceAllString(l, r.put) }, r.words...)
	}
	apply(secretRules[0]) // whole lines first
	s = onLines(s, func(l string) string {
		return replaceGroups(slashed, l, func(g []string) string {
			if !strings.Contains(g[3], "/") || (port.MatchString(g[3]) && !account.MatchString(g[1])) {
				return g[0]
			}
			return g[1] + "://" + hidden + "@"
		})
	}, "://")
	for _, r := range secretRules[1:] {
		apply(r)
	}
	s = onLines(s, func(l string) string {
		return replaceGroups(bearer, l, func(g []string) string {
			if strings.HasPrefix(strings.ToLower(g[3]), "auth") { // "Basic authentication"
				return g[0]
			}
			return g[1] + g[2] + hidden
		})
	}, "bearer", "basic")
	s = hideArguments(s)
	s = hideShortFlags(s)
	return hideNamed(s, list)
}

func replaceGroups(find *regexp.Regexp, s string, put func(groups []string) string) string {
	return find.ReplaceAllStringFunc(s, func(match string) string { return put(find.FindStringSubmatch(match)) })
}

// hideNamed hides what follows a name that says it is secret.
func hideNamed(s string, list bool) string {
	var out strings.Builder
	last, done := 0, 0
	for _, v := range named(s, list) {
		if v.next < done {
			if v.end <= done {
				continue // inside a value that is dealt with
			}
			v.next = done // a form that reaches further: hide the rest of it too
		}
		parts, end := hiding(s, v, list)
		for _, p := range parts {
			if p[0] < last {
				continue
			}
			if list && !v.block { // whoever opens a quote in a log must not hide the lines of others
				p[1] = p[0] + lineLength(s[p[0]:p[1]])
				end = p[1]
			}
			out.WriteString(s[last:p[0]])
			out.WriteString(placeholder(s[p[0]:p[1]], list))
			last = p[1]
		}
		done = max(done, last, end)
	}
	out.WriteString(s[last:])
	return out.String()
}

// placeholder keeps the number of lines in a list.
func placeholder(found string, list bool) string {
	if !list {
		return hidden
	}
	return hidden + strings.Repeat("\n"+hidden, strings.Count(found, "\n"))
}

func lineLength(s string) int {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return i
	}
	return len(s)
}

const shortValue = 256

// valueAt returns the value that starts at a position. The piece it looks at grows with the value, else a long list of parameters
// would be read again for each of them.
func valueAt(s string, from int) string {
	for size := shortValue; ; size *= 4 {
		end := min(from+size, len(s))
		found := value.FindString(s[from:end])
		if cut := parameter.FindStringIndex(found); cut != nil && found[0] != '"' && found[0] != '\'' {
			return found[:cut[0]]
		}
		// The end of the piece can split an escaped quote, or a sign from what follows it.
		if end == len(s) || strings.Trim(s[from+len(found):end], `\&,;`) != "" {
			return found
		}
	}
}

// startOfValue is enough to tell what kind of value it is.
func startOfValue(s string, from, size int) string {
	return value.FindString(s[from:min(from+size, len(s))])
}

// named finds the places in order. Every pattern ends before the value, so one name can't swallow the next.
func named(s string, list bool) []span {
	hinted := linesWith(s, nameWords...)
	out := formSpans(s, hinted, list)
	for _, m := range matches(assignment, s, only(s, hinted, couldAssign), 0) {
		name := s[m[2]:m[3]]
		name = strings.TrimPrefix(name, "5B") // a[password] in an address
		inAddress := m[0] > 0 && (s[m[0]-1] == '?' || s[m[0]-1] == '&')
		if !SecretKey(name) && (!inAddress || !secretParameter(name)) {
			continue
		}
		if name == "htpasswd" && s[m[1]-2:m[1]] == ": " { // the program reports something
			continue
		}
		// "pass: 10" counts tests; a real secret has more than three digits.
		if secretParts.MatchString(plainName(name)) || !fewDigits.MatchString(s[m[1]:min(m[1]+4, len(s))]) {
			out = append(out, span{at: m[0], next: m[1], name: name})
		}
	}
	for _, m := range matches(directive, s, linesWith(s, "define", "_param", "proxy_set_header", "setenv", "requestheader"), 2) {
		group := 2
		if m[group] < 0 {
			group = 4
		}
		if SecretKey(s[m[group]:m[group+1]]) {
			out = append(out, span{at: m[0], next: m[1]})
		}
	}
	for _, m := range matches(longFlag, s, only(s, hinted, hasFlag), 1) {
		apart := m[0] == 0 || strings.IndexByte(" \t\n\"'", s[m[0]-1]) >= 0 // not "forgot-password page"
		if apart && SecretKey(s[m[2]:m[3]]) && m[1] < len(s) && s[m[1]] != '-' {
			out = append(out, span{at: m[0], next: m[1], name: s[m[2]:m[3]], flag: true})
		}
	}
	for _, m := range matches(prompt, s, only(s, hinted, hasPrompt), 0) {
		out = append(out, span{at: m[0], next: m[1]})
	}
	slices.SortStableFunc(out, func(a, b span) int { return a.next - b.next })
	return out
}

func hasFlag(l string) bool {
	return strings.HasPrefix(l, "-") || containsAny(l, []string{" -", "\t-", "\"-", "'-"})
}

func hasPrompt(l string) bool {
	return containsAny(strings.ToLower(l), []string{"for", "of"})
}

const commandLength = 1000

// hideShortFlags knows -p, -a and -u of the programs that take passwords there.
func hideShortFlags(s string) string {
	var out strings.Builder
	last := 0
	programs := linesWith(s, "mysql", "maria", "mongo", "sshpass", "7z", "redis-cli", "valkey-cli", "curl", "wget", "http ", "https ",
		"http\"", "https\"", "http'", "https'", "ab ", "ab\"", "siege", "login")
	for _, m := range matches(program, s, programs, 0) {
		if m[0] < last {
			continue
		}
		start := m[1] - 1
		end := min(start+commandLength, len(s))
		if i := strings.IndexAny(s[start:end], "|;"); i >= 0 {
			end = start + i
		}
		command := s[start:end]
		switch {
		case m[2] >= 0:
			command = listP.ReplaceAllString(command, "${1}"+hidden)
			command = quotedP.ReplaceAllString(flagP.ReplaceAllString(command, "${1}"+hidden), "${1}"+hidden)
			if name := strings.ToLower(s[m[2]:m[3]]); strings.HasPrefix(name, "sshpass") || strings.HasPrefix(name, "mongo") {
				command = flagPGap.ReplaceAllString(command, "${1}"+hidden)
			}
		case m[4] >= 0:
			command = flagA.ReplaceAllString(listA.ReplaceAllString(command, "${1}"+hidden), "${1}"+hidden)
		case m[8] >= 0:
			command = listP.ReplaceAllString(command, "${1}"+hidden)
			command = quotedP.ReplaceAllString(flagPGap.ReplaceAllString(flagP.ReplaceAllString(command, "${1}"+hidden), "${1}"+hidden), "${1}"+hidden)
		default:
			command = flagU.ReplaceAllString(command, "${1}"+hidden)
		}
		out.WriteString(s[last:start])
		out.WriteString(command)
		last = end
	}
	out.WriteString(s[last:])
	return out.String()
}

// hideArguments covers calls in stack traces up to the end of the line, because a password may contain any quote.
func hideArguments(s string) string {
	return onLines(s, func(line string) string {
		if !strings.Contains(line, "(") {
			return line
		}
		if m := connection.FindStringIndex(line); m != nil {
			if comma := strings.IndexByte(line[m[1]:], ','); comma >= 0 {
				return line[:m[1]+comma+1] + " " + hidden + closing(line)
			}
		} else if m := signIn.FindStringIndex(line); m != nil && strings.ContainsAny(line[m[1]:], `"'`) {
			return line[:m[1]] + hidden + closing(line)
		}
		return line
	}, "pdo", "connect", "mysqli", "ldap_bind", "ftp_login", "login", "signin", "auth", "attempt", "crypt", "hash_hmac", "password", "ssh2_auth")
}

func closing(line string) string {
	if i := strings.LastIndexByte(line, ')'); i >= 0 {
		return line[i:]
	}
	return ""
}

var (
	keyBegin = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]{0,40}PRIVATE KEY(?: BLOCK)?-----`)
	keyEnd   = regexp.MustCompile(`-----END [A-Z0-9 ]{0,40}PRIVATE KEY(?: BLOCK)?-----`)
	keyBody  = regexp.MustCompile(`^(?:[A-Za-z0-9+/=]*|(?:Proc-Type|DEK-Info|Version|Comment|Hash): .*)$`)
)

// hidePrivateKeys drops a key line by line. Only lines that can belong to a key go, with or without an END marker:
// otherwise a visitor could make the rest of a log vanish by sending a BEGIN marker. A list keeps its number of lines.
func hidePrivateKeys(s string, list bool) string {
	if !strings.Contains(s, "PRIVATE KEY") {
		return s
	}
	out := []string{}
	column := -1 // where the key starts in its lines; -1 outside of a key
	for line := range strings.SplitSeq(s, "\n") {
		if column >= 0 {
			end := keyEnd.FindStringIndex(line)
			if end == nil && partOfKey(line, column) {
				if list {
					out = append(out, hiddenLine(line))
				}
				continue
			}
			if end != nil && (partOfKey(line[:end[0]], column) || end[0] == column) {
				line = line[end[1]:]
				if strings.TrimSpace(line) == "" {
					column = -1
					if list {
						out = append(out, hidden)
					}
					continue
				}
			}
		}
		line, column = hideKeyStart(line)
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func hiddenLine(line string) string {
	if strings.TrimSpace(line) == "" {
		return line
	}
	return hidden
}

// partOfKey also knows lines with a prefix, such as a time. There the rest must be long, because any word would fit.
func partOfKey(line string, column int) bool {
	if keyBody.MatchString(strings.TrimSpace(line)) {
		return true
	}
	return column > 0 && len(line) >= column+16 && keyBody.MatchString(strings.TrimSpace(line[column:]))
}

// hideKeyStart returns the line without keys, and the column of a key that goes on in the next line.
func hideKeyStart(line string) (string, int) {
	begin := keyBegin.FindStringIndex(line)
	if begin == nil {
		return line, -1
	}
	if end := keyEnd.FindStringIndex(line[begin[1]:]); end != nil {
		rest, column := hideKeyStart(line[begin[1]+end[1]:])
		if column >= 0 {
			column += begin[0] + len(hidden)
		}
		return line[:begin[0]] + hidden + rest, column
	}
	return line[:begin[0]] + hidden, begin[0]
}

var (
	digits = regexp.MustCompile(`[a-z0-9]{32,}|[A-Z0-9]{32,}`)
	// words before a checksum or an ID that is no secret
	checksum = regexp.MustCompile(`(?i)(?:\b(?:commit|commit hash|revision|rev|tree|parent|object|head|head is now at|merge|if-none-match|index|blob|image|layer|container|digest|checksum|integrity|etag|fingerprint|sha-?(?:1|256|512)(?:sums?)?|md5(?:sums?)?)["']?(?:\s*[:=]\s*|\s+)|@sha256:)["']?(?:W/["'])?$`)
	// parts of an address that are followed by a one-time token
	tokenPath = regexp.MustCompile(`(?i)(?:reset|verif\w*|confirm\w*|token|activat\w*|invit\w*|sess\w*|unsubscribe|auth\w*|log-?in|password|magic\w*|key|secret|share\w*)/$`)
	extension = regexp.MustCompile(`^\.[A-Za-z][A-Za-z0-9]{0,5}\b`)
)

func base64Byte(c byte) bool {
	return alnum(c) || c == '+' || c == '/' || c == '=' || c == '_' || c == '-'
}

func opaqueByte(c byte) bool { return c != '/' && base64Byte(c) }

// hideRandom finds secrets that no name gives away.
func (m *Masker) hideRandom(s string) string {
	s = replaceRuns(s, base64Byte, 40, func(from, to int) (string, bool) {
		v := s[from:to]
		return hidden, strings.ContainsAny(v, "+/") && mixed(v) && jumbled(v)
	})
	s = replaceRuns(s, opaqueByte, 32, func(from, to int) (string, bool) { return hidden, mixed(s[from:to]) })
	return m.hideHex(s)
}

// hideHex replaces long runs of digits and letters of one case. Commits, checksums and file names stay readable.
// The rest gets a number, so that an ID can still be followed through a log.
func (m *Masker) hideHex(s string) string {
	return replaceRuns(s, alnum, 32, func(from, to int) (string, bool) {
		var out strings.Builder
		last := from
		for _, at := range digits.FindAllStringIndex(s[from:to], -1) {
			start, end := from+at[0], from+at[1]
			v, before := s[start:end], s[max(0, start-40):start]
			file := strings.HasSuffix(before, "/") && !tokenPath.MatchString(before)
			if !strings.ContainsAny(v, "0123456789") || !strings.ContainsFunc(v, unicode.IsLetter) || file || checksum.MatchString(before) || extension.MatchString(s[end:]) {
				continue
			}
			out.WriteString(s[last:start])
			out.WriteString(m.label("id", v))
			last = end
		}
		out.WriteString(s[last:to])
		return out.String(), last > from
	})
}

// mixed tells random text from hashes, names and paths.
func mixed(s string) bool {
	var upper, lower, digit bool
	for _, r := range s {
		upper = upper || unicode.IsUpper(r)
		lower = lower || unicode.IsLower(r)
		digit = digit || unicode.IsDigit(r)
	}
	return upper && lower && digit
}

// jumbled tells random text from paths such as App/Http/V2/ShopController: words change between small and capital
// letters only once or twice.
func jumbled(s string) bool {
	kind := func(c byte) int {
		switch {
		case c >= 'a' && c <= 'z':
			return 1
		case c >= 'A' && c <= 'Z':
			return 2
		case c >= '0' && c <= '9':
			return 3
		}
		return 0
	}
	letters, changes := 0, 0
	for i := range len(s) {
		if kind(s[i]) == 0 {
			continue
		}
		letters++
		if i > 0 && kind(s[i-1]) != 0 && kind(s[i-1]) != kind(s[i]) {
			changes++
		}
	}
	return changes*10 >= letters*3
}
