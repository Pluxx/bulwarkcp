package redact

import (
	"regexp"
	"slices"
	"strings"
)

// Code and config often name a secret without holding it. These stay readable, and only the literals in them go.
var (
	reference = regexp.MustCompile(`^(?:\$(?:[a-z_][A-Za-z_]*|[A-Z_]+)(?:(?:->|::)\w+|\[[^\]\n]*\])*|(?:process\.env|import\.meta\.env)\.\w+|os\.environ\[[^\]\n]*\]|\$\{\w+(?::?\?[^}\n]*)?\})`)
	fallback  = regexp.MustCompile(`^\$\{\w+:?[-=+]([^}\n]*)\}`)
	call      = regexp.MustCompile(`^(?:new[ \t]+)?\$?[A-Za-z_\\][\w\\]*(?:(?:->|::|\.)\$?\w+)*\(`)
	otherwise = regexp.MustCompile(`^[ \t]*(?:\?\?|\?:|\|\||or )[ \t]*`)
	// rules of a form, not a password
	rules    = regexp.MustCompile(`^\[[ \t]*['"](?:required|nullable|sometimes|string|confirmed)\b`)
	envName  = regexp.MustCompile(`^[ \t]*(?:export[ \t]+|-[ \t]+)?(?:[A-Z][A-Z0-9_]*[ \t]*=[ \t]*|[\w.-]+:[ \t]+)$`)
	envWords = regexp.MustCompile(`^(?:[ \t]+[^\s=;|<>&/-][^\s=;|<>&/]*)+$`)
)

var (
	// functions whose first argument is a name, not a value
	lookups = []string{"env", "getenv", "config", "input", "get", "post", "old", "query", "cookie", "header"}
	makers  = []string{"md5", "sha1", "sha256", "hash", "password_hash", "bcrypt", "make", "password", "sprintf"}
)

const longestCall = 500

// span is a place where a value starts. end is set when the form says where it ends, name when a name stands before it. A block
// has indented lines of its own.
type span struct {
	at, next, end int
	name          string
	flag, block   bool
}

// hiding returns the parts of a value to hide, and up to where the value is dealt with.
func hiding(s string, v span, list bool) (parts [][2]int, done int) {
	if v.end > 0 {
		if plainWord.MatchString(s[v.next:v.end]) {
			return nil, v.end
		}
		return [][2]int{{v.next, v.end}}, v.end
	}
	next := comparison(s, v.next)
	found := startOfValue(s, next, 32) // reading all of it here would take long where many references follow each other
	switch bare := strings.Trim(found, `"'`); {
	case found == "" || strings.HasPrefix(found, "protected]") || strings.HasPrefix(found, "private]"):
		return nil, 0
	case isPath(v.name, bare), rules.MatchString(found):
		return nil, next + len(valueAt(s, next))
	}
	if quoted := found[0] == '"' || found[0] == '\''; quoted {
		found = valueAt(s, next)
		if end := closingQuote(s, next, found); end > 0 && !list {
			return [][2]int{{next, end}}, end
		}
	}
	if parts, done, ok := expression(s, next, found); ok {
		return parts, done
	}
	found = valueAt(s, next)
	if plainWord.MatchString(found) {
		return nil, 0
	}
	end := next + len(found)
	if more := restOfLine(s, v, next, end); more > end {
		end = more
	}
	return [][2]int{{next, end}}, end
}

// comparison skips the further signs of "==" and "===", where what follows is compared and not assigned.
func comparison(s string, from int) int {
	if from == 0 || from >= len(s) || s[from-1] != '=' && s[from-1] != ' ' || s[from] != '=' {
		return from
	}
	at := from
	for at < len(s) && s[at] == '=' {
		at++
	}
	if at >= len(s) || s[at] != ' ' {
		return from
	}
	for at < len(s) && s[at] == ' ' {
		at++
	}
	return at
}

func isPath(name, value string) bool {
	plain := plainName(name)
	return (strings.HasSuffix(plain, "_file") || strings.HasSuffix(plain, "_path")) && (strings.HasPrefix(value, "/") || strings.HasPrefix(value, "./"))
}

// restOfLine returns where a value with spaces ends: "DB_PASSWORD=three short words", or a command given to a flag.
func restOfLine(s string, v span, from, to int) int {
	eol := func() int {
		if i := strings.IndexByte(s[to:], '\n'); i >= 0 {
			return to + i
		}
		return len(s)
	}
	if v.flag {
		if strings.HasSuffix(plainName(v.name), "command") && strings.IndexByte(`"'\`, s[from]) < 0 {
			return from + len(strings.TrimRight(s[from:eol()], " \t\r"))
		}
		return to
	}
	if v.name == "" || v.name == "PWD" || v.name == "OLDPWD" || strings.IndexByte(`"'\[$`, s[from]) >= 0 {
		return to
	}
	before := s[max(0, from-120):from]
	if i := strings.LastIndexByte(before, '\n'); i >= 0 {
		before = before[i+1:]
	} else if from > 120 {
		return to
	}
	if !envName.MatchString(before) {
		return to
	}
	rest := s[to:eol()]
	if i := strings.Index(rest, " #"); i >= 0 {
		rest = rest[:i]
	}
	rest = strings.TrimRight(rest, " \t\r")
	if !envWords.MatchString(rest) {
		return to
	}
	return to + len(rest)
}

// expression deals with a value that is a variable, a lookup or a call. ok is false for a plain value.
func expression(s string, from int, found string) (parts [][2]int, done int, ok bool) {
	quoted := 0
	if found[0] == '"' || found[0] == '\'' {
		quoted = 1
	}
	if m := fallback.FindStringSubmatchIndex(s[from+quoted : min(len(s), from+longestCall)]); m != nil {
		at, to := from+quoted+m[2], from+quoted+m[3]
		if to > at && !plainWord.MatchString(s[at:to]) && !reference.MatchString(s[at:to]) {
			parts = append(parts, [2]int{at, to})
		}
		return parts, from + quoted + m[1], true
	}
	if quoted == 1 {
		bare := strings.Trim(found, `"'`)
		if strings.HasPrefix(bare, "${") && reference.FindString(bare) == bare {
			return nil, from + len(found), true
		}
		return nil, 0, false
	}
	window := s[from:min(len(s), from+longestCall)]
	if head := call.FindString(window); head != "" {
		name := strings.ToLower(head[:len(head)-1])
		last := name[strings.LastIndexAny(name, ">:.$ \\")+1:]
		lookup := slices.Contains(lookups, last)
		if lookup || slices.Contains(makers, last) || strings.Contains(name, "->") || strings.Contains(name, "::") {
			if literals, end := arguments(window, len(head)); end > 0 {
				if lookup && len(literals) > 0 {
					literals = literals[1:]
				}
				for _, l := range literals {
					parts = append(parts, [2]int{from + l[0], from + l[1]})
				}
				return orElse(s, from+end, parts)
			}
		}
	}
	if head := reference.FindString(window); head != "" {
		if to := from + len(head); to >= len(s) || strings.IndexByte("\"',;)]} \t\r\n|?", s[to]) >= 0 {
			return orElse(s, to, nil)
		}
	}
	return nil, 0, false
}

// orElse also hides the literal that applies when the variable is empty: env('X') ?: 'secret'.
func orElse(s string, from int, parts [][2]int) ([][2]int, int, bool) {
	m := otherwise.FindString(s[from:min(len(s), from+40)])
	if m == "" {
		return parts, from, true
	}
	at := from + len(m)
	if start := startOfValue(s, at, shortValue); reference.MatchString(start) || call.MatchString(start) {
		return parts, from, true
	}
	found := valueAt(s, at)
	if found == "" || plainWord.MatchString(found) {
		return parts, from, true
	}
	return append(parts, [2]int{at, at + len(found)}), at + len(found), true
}

// arguments returns the string literals of a call and where it ends, or 0 if it doesn't end on the line.
func arguments(s string, from int) (literals [][2]int, end int) {
	depth, start := 1, 0
	var quote byte
	for i := from; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\n':
			return nil, 0
		case quote != 0 && c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
				if i > start+1 && s[start+1:i] != hidden {
					literals = append(literals, [2]int{start, i + 1})
				}
			}
		case c == '\'' || c == '"':
			quote, start = c, i
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return literals, i + 1
			}
		}
	}
	return nil, 0
}
