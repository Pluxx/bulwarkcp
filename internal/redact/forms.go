package redact

import (
	"regexp"
	"strconv"
	"strings"
)

// Places where a value starts that no "name=value" gives away.
var (
	// print of var_dump: ["password"]=> string(8) "…"
	varDump = regexp.MustCompile(`\["?([\w.-]+)"?(?::[^\]\r\n]{0,80})?\]=>\s{0,40}(?:string\((\d{1,6})\)[ \t]*)?`)
	// redis.conf, and "CONFIG SET name value" as well as "wp config set NAME value"
	setting    = regexp.MustCompile(`(?m)^[ \t]*(?:requirepass|masterauth)[ \t]+`)
	configSet  = regexp.MustCompile(`(?i)\bconfig[ \t]+set[ \t]+["']?([\w-]+)["']?[ \t]+`)
	identified = regexp.MustCompile(`(?i)\bidentified\s{1,8}(?:(?:with|via)[ \t]+[\w'` + "`" + `]+[ \t]+)?(?:by|using|as)\s{1,8}(?:password[ \t]+)?`)
	sqlWord    = regexp.MustCompile(`(?i)password(?:[ \t]*\([ \t]*|[ \t]+)`)
	setSQL     = regexp.MustCompile(`(?i)\bset[ \t]+password\b[^=\n]{0,100}=[ \t]*`)
	element    = regexp.MustCompile(`<([\w:.-]+)(?:[ \t][^<>\n]{0,200})?>([^<>\n]+)</`)
	// a table or netrc with one value
	tabbed = regexp.MustCompile(`(?m)^[ \t]*([\w.-]+)\t[ \t]*([^\s]+)[ \t\r]*$`)
	// the value on the next line: "password: |", "password:", "'password' =>"
	nextLine = regexp.MustCompile(`(?m)^([ \t]*)(?:-[ \t]+)?["']?([\p{L}\p{N}_.-]+)["']?:[ \t]*([|>][-+0-9]*)?[ \t]*\r?\n`)
	arrow    = regexp.MustCompile(`([\p{L}\p{N}_.-]+)["'\]]*[ \t]*(?:=>|=)[ \t]*\r?\n\s{0,80}`)
	scalar   = regexp.MustCompile(`^(?:"(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|[^\s"'{\[$#][^\s:]*)[ \t]*,?[ \t\r]*$`)
	insert   = regexp.MustCompile(`(?i)\b(?:insert|replace)\b[^(;\n]{0,80}?\binto\s{1,8}[^\s(]{1,130}\s*\(([^()]{0,1000})\)\s*values?\s*`)
	htpasswd = regexp.MustCompile(`\bhtpasswd((?:[ \t]+-[A-Za-z]+(?:[ \t]+\d+)?)+)[ \t]+`)
	word     = regexp.MustCompile(`^\S+[ \t]+`)
)

// Words one of which a name that holds a secret, or a parameter with a one-time code, contains.
var nameWords = []string{
	"pass", "pw", "pswd", "seed", "secret", "token", "credential", "cookie", "auth", "csrf", "xsrf", "signature", "sess", "key", "salt", "sid",
	"otp", "pin", "dsn", "sig", "code", "hash", "ticket", "kennwort", "contrase", "senha", "wachtwoord",
}

const longestTuple = 4096

// formSpans finds the values of the forms above.
func formSpans(s string, hinted []line, list bool) []span {
	out := []span{}
	value := func(m []int) { out = append(out, span{at: m[0], next: m[1]}) }
	quoted := func(m []int) {
		if m[1] < len(s) && (s[m[1]] == '\'' || s[m[1]] == '"') {
			value(m)
		}
	}
	named := func(find *regexp.Regexp, lines []line, ahead int, use func([]int)) {
		for _, m := range matches(find, s, lines, ahead) {
			if SecretKey(s[m[2]:m[3]]) {
				use(m)
			}
		}
	}

	named(varDump, linesWith(s, "]=>"), 2, func(m []int) {
		at := span{at: m[0], next: m[1]}
		if m[4] >= 0 { // the length says where the string ends, whatever quotes it holds
			n, _ := strconv.Atoi(s[m[4]:m[5]])
			if end := m[1] + n + 2; end <= len(s) && s[m[1]] == '"' && s[end-1] == '"' {
				at.end = end
			}
		}
		out = append(out, at)
	})
	for _, m := range matches(setting, s, linesWith(s, "requirepass", "masterauth"), 0) {
		value(m)
	}
	named(configSet, linesWith(s, "config"), 0, value)
	for _, m := range matches(identified, s, linesWith(s, "identified"), 2) {
		quoted(m)
	}
	passwords := linesWith(s, "password")
	for _, m := range matches(sqlWord, s, passwords, 0) {
		if m[1] < len(s) && s[m[1]] == '\'' {
			value(m)
		}
	}
	for _, m := range matches(setSQL, s, passwords, 0) {
		quoted(m)
	}
	for _, m := range matches(element, s, linesWith(s, "</"), 0) {
		if SecretKey(s[m[2]:m[3]]) {
			out = append(out, span{at: m[0], next: m[4], end: m[5]})
		}
	}
	named(tabbed, linesWith(s, "\t"), 0, func(m []int) { out = append(out, span{at: m[0], next: m[4], end: m[5]}) })
	for _, m := range matches(nextLine, s, only(s, hinted, endsWith(":|>+-0123456789")), 1) {
		if SecretKey(s[m[4]:m[5]]) {
			if at, ok := below(s, m); ok {
				out = append(out, at)
			}
		}
	}
	named(arrow, only(s, hinted, endsWith("=>")), 3, quoted)
	out = append(out, insertSpans(s, list)...)
	out = append(out, credentialSpans(s, list)...)
	return append(out, htpasswdSpans(s)...)
}

// below returns the value under a "name:" line: a block of YAML, or a single scalar that is indented further.
func below(s string, m []int) (span, bool) {
	indent, from := m[3]-m[2], m[1]
	block := m[6] >= 0
	end := 0
	start := -1
	for at := from; at < len(s); {
		to := len(s)
		if i := strings.IndexByte(s[at:], '\n'); i >= 0 {
			to = at + i
		}
		text := strings.TrimLeft(s[at:to], " \t")
		depth := to - at - len(text)
		if strings.TrimSpace(text) != "" {
			if depth <= indent {
				break
			}
			if !block {
				if strings.HasPrefix(text, "- ") || !scalar.MatchString(text) {
					break
				}
				return span{at: m[0], next: at + depth, end: at + depth + len(strings.TrimRight(text, " \t\r,"))}, true
			}
			if start < 0 {
				start = at + depth
			}
			end = at + len(strings.TrimRight(s[at:to], " \t\r"))
		}
		at = to + 1
	}
	return span{at: m[0], next: start, end: end, block: true}, start >= 0
}

// insertSpans finds the values of secret columns in INSERT statements.
func insertSpans(s string, list bool) []span {
	out := []span{}
	scanned := 0
	for _, m := range matches(insert, s, linesWith(s, "insert", "replace"), 4) {
		if m[0] < scanned {
			continue
		}
		secret := map[int]bool{}
		for i, column := range strings.Split(s[m[2]:m[3]], ",") {
			if SecretKey(strings.Trim(column, " \t\r\n`\"[]")) {
				secret[i] = true
			}
		}
		if len(secret) == 0 {
			continue
		}
		for at := m[1]; at < len(s) && s[at] == '('; {
			limit := min(len(s), at+longestTuple)
			if list { // the next line may be somebody else's
				limit = min(limit, at+lineLength(s[at:]))
			}
			items, end := tuple(s[:limit], at+1)
			for i, item := range items {
				if secret[i] && item[1] > item[0] {
					out = append(out, span{at: m[0], next: item[0], end: item[1]})
				}
			}
			scanned = end
			for at = end; at < len(s) && strings.IndexByte(", \t\r\n", s[at]) >= 0; at++ {
			}
		}
	}
	return out
}

// tuple splits "a, 'b', f(c))" into the places of its items and returns where it ends. A cut tuple ends the text.
func tuple(s string, from int) (items [][2]int, end int) {
	depth, start := 0, from
	var quote byte
	add := func(to int) {
		for start < to && strings.IndexByte(" \t\r\n", s[start]) >= 0 {
			start++
		}
		items = append(items, [2]int{start, start + len(strings.TrimRight(s[start:to], " \t\r\n"))})
		start = to + 1
	}
	for i := from; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0 && c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')' && depth > 0:
			depth--
		case c == ')':
			add(i)
			return items, i + 1
		case c == ',' && depth == 0:
			add(i)
		}
	}
	add(len(s))
	return items, len(s)
}

// htpasswdSpans knows "htpasswd -b file user password" and "htpasswd -nb user password".
func htpasswdSpans(s string) []span {
	out := []span{}
	for _, m := range matches(htpasswd, s, linesWith(s, "htpasswd"), 0) {
		flags := s[m[2]:m[3]]
		if !strings.Contains(flags, "b") {
			continue
		}
		skip := 2
		if strings.Contains(flags, "n") {
			skip = 1
		}
		at := m[1]
		for range skip {
			at += len(word.FindString(s[at:min(len(s), at+1024)]))
		}
		out = append(out, span{at: m[0], next: at})
	}
	return out
}
