package server

import (
	"cmp"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/redact"
)

const (
	slowQueriesShown = 100
	slowQueriesKnown = 2000
	slowQueryRead    = 16 << 10
	slowQueryShown   = 2000
	slowReadTime     = 20 * time.Second
)

type slowKey struct{ database, query string }

// slowTable counts equal queries together, without their values.
type slowTable struct {
	entries map[slowKey]*ops.SlowQuery
	// the entry that is being read
	database, user string
	seconds        float64
	text           strings.Builder
	inQuery        bool
}

func (t *slowTable) readMariadb(r io.Reader) error {
	budget := &logcount.Budget{Bytes: 2 * slowBytes, Until: time.Now().Add(slowReadTime)}
	err := budget.Lines(r, func(line []byte) { t.mariadbLine(string(line[:min(len(line), slowQueryRead)])) })
	t.finish()
	return err
}

var (
	mariadbUser   = lazyre.New(`^# User@Host: (.*?)\[`)
	mariadbSchema = lazyre.New(`^# Thread_id: \d+  Schema: (\S*)`)
	mariadbTime   = lazyre.New(`^# Query_time: (\d+\.\d+)`)
	mariadbSetup  = lazyre.New(`^(?:use .*;|SET timestamp=\d+;)$`)
)

func (t *slowTable) mariadbLine(line string) {
	if strings.HasPrefix(line, "# Time: ") || strings.HasPrefix(line, "# User@Host: ") {
		t.finish()
	}
	if m := mariadbUser.FindStringSubmatch(line); m != nil {
		t.user, t.inQuery = strings.TrimSpace(m[1]), true
		return
	}
	if !t.inQuery {
		return
	}
	if t.text.Len() == 0 { // the lines before the query
		if m := mariadbSchema.FindStringSubmatch(line); m != nil && m[1] != "QC_hit:" {
			t.database = m[1]
		}
		if m := mariadbTime.FindStringSubmatch(line); m != nil {
			t.seconds, _ = strconv.ParseFloat(m[1], 64)
		}
		if strings.HasPrefix(line, "#") || mariadbSetup.MatchString(line) {
			return
		}
	}
	t.collect(line)
}

func (t *slowTable) collect(line string) {
	if room := slowQueryRead - t.text.Len(); room > 0 {
		t.text.WriteString(line[:min(len(line), room)])
		t.text.WriteByte('\n')
	}
}

func (t *slowTable) finish() {
	if t.inQuery && !t.otherTool() {
		ms := int64(t.seconds * 1000)
		t.add(slowKey{cutText(redact.Clean(t.database), 64), plainSQL(t.text.String(), false)}, 1, ms, ms)
	}
	t.database, t.user, t.seconds, t.inQuery = "", "", 0, false
	t.text.Reset()
}

// otherTool: the panel and its dumps work as root, and mariadb-dump marks what it reads.
func (t *slowTable) otherTool() bool {
	text := strings.TrimSpace(t.text.String())
	return text == "" || t.user == "root" || strings.HasPrefix(text, "# administrator command") || strings.Contains(text[:min(len(text), 100)], "SQL_NO_CACHE */")
}

func (t *slowTable) add(key slowKey, count, total, longest int64) {
	if key.query == "" {
		return
	}
	if t.entries == nil {
		t.entries = map[slowKey]*ops.SlowQuery{}
	}
	q := t.entries[key]
	if q == nil {
		if len(t.entries) >= slowQueriesKnown { // the half that took the least time goes
			for _, old := range t.byTime()[slowQueriesKnown/2:] {
				delete(t.entries, old)
			}
		}
		q = &ops.SlowQuery{Database: key.database, Query: key.query}
		t.entries[key] = q
	}
	q.Count += count
	q.TotalMs += total
	q.MaxMs = max(q.MaxMs, longest)
}

func (t *slowTable) byTime() []slowKey {
	return slices.SortedFunc(maps.Keys(t.entries), func(a, b slowKey) int {
		return cmp.Or(cmp.Compare(t.entries[b].TotalMs, t.entries[a].TotalMs), cmp.Compare(a.query, b.query), cmp.Compare(a.database, b.database))
	})
}

func (t *slowTable) slowest() []ops.SlowQuery {
	keys := t.byTime()
	out := []ops.SlowQuery{}
	for _, key := range keys[:min(len(keys), slowQueriesShown)] {
		out = append(out, *t.entries[key])
	}
	return out
}

var (
	valueList  = lazyre.New(`(?i)\(\s*(?:\?|NULL)(?:\s*,\s*(?:\?|NULL))+\s*\)`)
	valueLists = lazyre.New(`(\(\?(?:, …)?\))(?:\s*,\s*\(\?(?:, …)?\))+`)
)

// plainSQL replaces every value by ? and drops comments, which can hold anything. In MariaDB "…" is a value, in PostgreSQL a name.
func plainSQL(s string, postgres bool) string {
	s = strings.TrimSuffix(strings.TrimSpace(redact.Clean(s)), ";")
	var out strings.Builder
	for i := 0; i < len(s); {
		c, next := s[i], i+1
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			next = commentEnd(s, i, postgres)
			out.WriteByte(' ')
		case strings.HasPrefix(s[i:], "--") && (postgres || i+2 == len(s) || s[i+2] <= ' '), c == '#' && !postgres:
			next = after(s, i, "\n")
			out.WriteByte(' ')
		case c == '\'' || c == '"' && !postgres:
			escapes := !postgres || i > 0 && (s[i-1] == 'E' || s[i-1] == 'e') && (i == 1 || !wordByte(s[i-2])) // LIKE'…' is none
			next = quotedEnd(s, i, escapes)
			out.WriteByte('?')
		case c == '"' || c == '`':
			next = quotedEnd(s, i, false)
			out.WriteString(s[i:next])
		case c == '$' && postgres && dollarTag(s[i:]) != "":
			tag := dollarTag(s[i:])
			next = after(s, i+len(tag), tag)
			out.WriteByte('?')
		case c == '$' && postgres && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			next = numberEnd(s, i+1)
			out.WriteByte('?')
		case c >= '0' && c <= '9', c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			next = numberEnd(s, i)
			out.WriteByte('?')
		case wordByte(c):
			for next < len(s) && wordByte(s[next]) {
				next++
			}
			out.WriteString(s[i:next])
		default:
			out.WriteByte(c)
		}
		i = next
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	text = valueLists.ReplaceAllString(valueList.ReplaceAllString(text, "(?, …)"), "$1, …")
	return cutText(text, slowQueryShown)
}

func wordByte(c byte) bool { return alnum(c) || c == '_' || c == '$' || c >= 0x80 }

// after returns where the text goes on behind the end mark. Without one, nothing follows.
func after(s string, from int, end string) int {
	at := strings.Index(s[min(from, len(s)):], end)
	if at < 0 {
		return len(s)
	}
	return from + at + len(end)
}

// commentEnd: in PostgreSQL a comment can hold others.
func commentEnd(s string, start int, nested bool) int {
	depth := 1
	for i := start + 2; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "*/"):
			i += 2
			if depth--; depth == 0 {
				return i
			}
		case nested && strings.HasPrefix(s[i:], "/*"):
			i += 2
			depth++
		default:
			i++
		}
	}
	return len(s)
}

func quotedEnd(s string, start int, escapes bool) int {
	for i := start + 1; i < len(s); i++ {
		switch {
		case escapes && s[i] == '\\':
			i++
		case s[i] == s[start] && i+1 < len(s) && s[i+1] == s[start]:
			i++
		case s[i] == s[start]:
			return i + 1
		}
	}
	return len(s)
}

func numberEnd(s string, i int) int {
	for i < len(s) && (alnum(s[i]) || s[i] == '.' || s[i] == '_' || (s[i] == '+' || s[i] == '-') && (s[i-1] == 'e' || s[i-1] == 'E')) {
		i++
	}
	return i
}

// dollarTag returns $tag$ at the start of a text in dollar quotes.
func dollarTag(s string) string {
	for i := 1; i < len(s); i++ {
		if s[i] == '$' {
			return s[:i+1]
		}
		if !alnum(s[i]) && s[i] != '_' && s[i] < 0x80 || i == 1 && s[i] >= '0' && s[i] <= '9' { // $1 is a parameter
			return ""
		}
	}
	return ""
}
