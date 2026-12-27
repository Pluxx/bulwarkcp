package redact

import (
	"strings"

	"bulwarkcp/internal/lazyre"
)

// The regular expressions are slow, and most lines have nothing they could find. So each runs only on lines that hold
// one of the words it needs.

type line struct{ from, to int } // without the line break

func linesWith(s string, words ...string) []line {
	out := []line{}
	for from := 0; from <= len(s); {
		to := len(s)
		if i := strings.IndexByte(s[from:], '\n'); i >= 0 {
			to = from + i
		}
		if containsAny(strings.ToLower(s[from:to]), words) {
			out = append(out, line{from, to})
		}
		from = to + 1
	}
	return out
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// only keeps the lines for which ok says so.
func only(s string, lines []line, ok func(string) bool) []line {
	out := []line{}
	for _, l := range lines {
		if ok(s[l.from:l.to]) {
			out = append(out, l)
		}
	}
	return out
}

func endsWith(signs string) func(string) bool {
	return func(l string) bool {
		l = strings.TrimRight(l, " \t\r")
		return l != "" && strings.IndexByte(signs, l[len(l)-1]) >= 0
	}
}

// couldAssign reports whether a name that may be secret stands before a sign such as "=" or ":". It saves the pattern
// for lines that only mention a key or a password.
func couldAssign(l string) bool {
	for i := 0; i < len(l); i++ {
		c := l[i]
		if c != ':' && c != '=' && !strings.HasPrefix(l[i:], "%3") && !strings.HasPrefix(l[i:], "：") && !strings.HasPrefix(l[i:], "＝") {
			continue
		}
		end := i
		for end > 0 {
			if strings.IndexByte(" \t\\\"'])", l[end-1]) >= 0 {
				end--
			} else if end >= 3 && (l[end-3:end] == "%5D" || l[end-3:end] == "%22") {
				end -= 3
			} else {
				break
			}
		}
		from := end
		for from > 0 && (alnum(l[from-1]) || l[from-1] == '_' || l[from-1] == '.' || l[from-1] == '-' || l[from-1] >= 0x80) {
			from--
		}
		if from < end && containsAny(strings.ToLower(l[from:end]), nameWords) {
			return true
		}
	}
	return false
}

// matches returns the matches that start on one of the lines. A match may reach into the next lines.
func matches(find *lazyre.Regexp, s string, lines []line, ahead int) [][]int {
	out := [][]int{}
	for _, l := range lines {
		end := l.to
		for range ahead {
			if end >= len(s) {
				break
			}
			if i := strings.IndexByte(s[end+1:], '\n'); i >= 0 {
				end += i + 1
			} else {
				end = len(s)
			}
		}
		end = min(end+1, len(s)) // with the line break, which some patterns ask for
		for _, m := range find.FindAllStringSubmatchIndex(s[l.from:end], -1) {
			if m[0] > l.to-l.from {
				break
			}
			for i := range m {
				if m[i] >= 0 {
					m[i] += l.from
				}
			}
			out = append(out, m)
		}
	}
	return out
}

// onLines changes the lines that hold one of the words. The words are in lower case.
func onLines(s string, change func(string) string, words ...string) string {
	var out strings.Builder
	last := 0
	for _, l := range linesWith(s, words...) {
		old := s[l.from:l.to]
		if next := change(old); next != old {
			out.WriteString(s[last:l.from])
			out.WriteString(next)
			last = l.to
		}
	}
	if last == 0 {
		return s
	}
	out.WriteString(s[last:])
	return out.String()
}

// replaceRuns changes the runs of at least n bytes of a class. It does what a pattern such as [a-z]{32,} would, faster.
func replaceRuns(s string, in func(byte) bool, n int, change func(from, to int) (string, bool)) string {
	var out strings.Builder
	last := 0
	for from := 0; from < len(s); from++ {
		if !in(s[from]) {
			continue
		}
		to := from + 1
		for to < len(s) && in(s[to]) {
			to++
		}
		if to-from >= n {
			if next, ok := change(from, to); ok {
				out.WriteString(s[last:from])
				out.WriteString(next)
				last = to
			}
		}
		from = to
	}
	if last == 0 {
		return s
	}
	out.WriteString(s[last:])
	return out.String()
}

func alnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
