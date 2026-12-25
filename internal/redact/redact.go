// Package redact removes secrets and personal data from text before it reaches a model or an external agent.
package redact

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"iter"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const hidden = "[secret]"

var (
	email = regexp.MustCompile(`(?:"[^"\r\n]{1,64}"|[\p{L}\p{N}._%+-]+)(?:@|%40)(?:[\p{L}\p{N}-]+(?:\.[\p{L}\p{N}-]+)*\.\p{L}[\p{L}\p{N}-]*|localhost\b)`)
	unit  = regexp.MustCompile(`\.(?:service|timer|socket|slice|scope|mount)$`)
	quad  = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}`)
)

// Masker numbers what it hides, so equal addresses stay recognizable within one text.
type Masker struct {
	// Key makes labels that stay the same from one text to the next, instead of numbers.
	Key       []byte
	seen      map[string]string
	known     map[string]bool      // see Know
	replacers [2]*strings.Replacer // for text and for lists
}

func (m *Masker) label(kind, value string) string {
	if m.seen == nil {
		m.seen = map[string]string{}
	}
	if m.seen[value] == "" {
		m.seen[value] = fmt.Sprintf("[%s-%d]", kind, len(m.seen)+1)
		if len(m.Key) > 0 {
			sum := hmac.New(sha256.New, m.Key)
			_, _ = sum.Write([]byte(kind + "\x00" + value))
			m.seen[value] = fmt.Sprintf("[%s-%x]", kind, sum.Sum(nil)[:4])
		}
	}
	return m.seen[value]
}

// Text hides secrets, email and IP addresses. Known values go first: a rule that hides a part would leave the rest.
func (m *Masker) Text(s string) string { return m.text(s, false) }

// text doesn't change the number of lines of a list.
func (m *Masker) text(s string, list bool) string {
	s = m.hideRandom(hideSecrets(m.hideKnown(Clean(s), list), list))
	s = onLines(s, func(l string) string {
		return email.ReplaceAllStringFunc(l, func(v string) string {
			if unit.MatchString(v) { // getty@tty1.service
				return v
			}
			return m.label("email", v)
		})
	}, "@", "%40")
	return m.hideAddresses(s)
}

func addressByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' || c == ':' || c == '.'
}

func (m *Masker) hideAddresses(s string) string {
	return replaceRuns(s, addressByte, 2, func(start, end int) (string, bool) {
		if strings.Count(s[start:end], ":")+strings.Count(s[start:end], ".") < 2 {
			return "", false
		}
		var out strings.Builder
		last := start
		for a := range addresses(s, start, end) {
			out.WriteString(s[last:a.from])
			out.WriteString(m.label("ip", s[a.from:a.to]))
			last = a.to
		}
		out.WriteString(s[last:end])
		return out.String(), last > start
	})
}

const longestAddress = 45

type piece struct{ from, to int }

// addresses returns where addresses lie in a run of digits, colons and dots. A run can also hold the colon after
// a name ("client:2001:db8::1") and a port. Class names such as Cache::add must not count.
// It looks at each place once: a run can be a megabyte long, made to keep the server busy.
func addresses(s string, from, to int) iter.Seq[piece] {
	return func(yield func(piece) bool) {
		colons := strings.Count(s[from:to], ":")
		for from < to {
			next := piece{to, to}
			if at := quad.FindStringIndex(s[from:to]); at != nil {
				next = piece{from + at[0], from + at[1]}
			}
			// Those before the next IPv4 address. A long one without colons before it costs nothing here.
			for from < next.to {
				found := longAddress(s, from, next.from, to, colons)
				if found.from == found.to {
					found = next
					if a, b := hideable(s, next.from, next.to); a == b {
						colons -= strings.Count(s[from:next.to], ":")
						from = next.to
						break
					}
				}
				if found.to > next.from && found.to < next.to { // "1:2:3:4:5:6:7:1.2.3.4" is both and neither
					found.to = next.to
				}
				if !yield(found) {
					return
				}
				colons -= strings.Count(s[from:found.to], ":")
				from = found.to
			}
			if next.from == to {
				return
			}
		}
	}
}

// longAddress finds an IPv6 address that starts before limit. colons is their number from there to the end of the run.
func longAddress(s string, from, limit, to, colons int) piece {
	for start := from; start < limit && colons > 1; start++ {
		if start > from && s[start-1] != ':' { // only where a group starts
			continue
		}
		// Without "::" there are eight groups, perhaps with a name and a port. A fingerprint has more.
		if !strings.Contains(s[start:min(to, start+longestAddress)], "::") && (colons < 6 || colons > 9) {
			continue
		}
		for end := min(to, start+longestAddress); end > start+1; end-- {
			if end < to && s[end] != ':' && s[end] != '.' {
				continue
			}
			if a, b := hideable(s, start, end); a < b {
				return piece{a, b}
			}
		}
	}
	return piece{}
}

func hideable(s string, from, to int) (int, int) {
	ip, err := netip.ParseAddr(s[from:to])
	if err != nil || ip.IsLoopback() || ip.IsUnspecified() {
		return 0, 0
	}
	if ip.Is6() && (!strings.ContainsAny(s[from:to], "0123456789") || inWord(s, from-1) || inWord(s, to)) {
		return 0, 0
	}
	return from, to
}

func inWord(s string, i int) bool {
	return i >= 0 && i < len(s) && (s[i] == '_' || s[i] >= '0' && s[i] <= '9' || s[i] >= 'A' && s[i] <= 'Z' || s[i] >= 'a' && s[i] <= 'z')
}

// Addresses returns the email and IP addresses behind the labels. Other hidden values stay hidden.
func (m *Masker) Addresses() map[string]string {
	out := map[string]string{}
	for value, label := range m.seen {
		if strings.HasPrefix(label, "[ip-") || strings.HasPrefix(label, "[email-") {
			out[label] = value
		}
	}
	return out
}

// Restore puts addresses back into a text that was made from masked input. Secrets stay hidden.
func (m *Masker) Restore(s string) string {
	for value, label := range m.seen {
		s = strings.ReplaceAll(s, label, value)
	}
	return s
}

// Text hides secrets, email and IP addresses.
func Text(s string) string { return new(Masker).Text(s) }

// blanks look like nothing or like a space, but are letters.
const blanks = "\u115f\u1160\u2800\u3164\uffa0"

// Clean drops control characters and invisible marks that could hide text from a reader.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Variation_Selector) || strings.ContainsRune(blanks, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

// JSON redacts every string of a document, and whole values whose name says they are secret.
// The result has <, > and & escaped, so it cannot close a tag around it.
func JSON(raw []byte) ([]byte, error) { return new(Masker).JSON(raw) }

// JSON is like the function of that name, and hides the known values as well.
func (m *Masker) JSON(raw []byte) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(m.value(v))
}

func (m *Masker) value(v any) any {
	switch v := v.(type) {
	case string:
		return m.Text(v)
	case []any:
		return m.list(v)
	case map[string]any:
		out := make(map[string]any, len(v))
		named := namedValues(v)
		for key, item := range v {
			if slices.Contains(named, key) && !harmless(item) {
				item = hidden
			}
			if SecretKey(key) && !harmless(item) {
				item = hidden
			}
			out[m.Text(key)] = m.value(item)
		}
		return out
	}
	return v
}

// namedValues returns the fields that hold a secret by what another field says: {"name": "DB_PASSWORD", "value": …}.
func namedValues(v map[string]any) (fields []string) {
	for field, values := range pairFields {
		if name, _ := v[field].(string); SecretKey(name) {
			fields = append(fields, values...)
		}
	}
	return fields
}

// list redacts lines of text together, because a key in a log or a command spans several of them.
func (m *Masker) list(items []any) any {
	lines := make([]string, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			lines = nil
			break
		}
		lines[i] = s
	}
	if len(lines) == 0 {
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = m.value(item)
		}
		return out
	}
	return m.Lines(lines)
}

// Lines redacts a list and keeps its length: no text of it can make another one vanish.
func (m *Masker) Lines(lines []string) []string {
	masked := together(lines, func(s string) string { return hidePrivateKeys(m.hideKnown(Clean(s), true), true) })
	for i, line := range masked {
		if strings.Contains(line, "\n") { // what spans the lines of one text is its own
			masked[i] = m.Text(line)
		}
	}
	masked = together(masked, func(s string) string { return m.text(s, true) })
	if strings.Contains(lines[0], " ") {
		return masked
	}
	// It may be a command, whose secrets are easier to see on one line: htpasswd -b FILE USER PASSWORD.
	const inner = "\u00a0" // stands for a space within one argument
	words := strings.Split(strings.ReplaceAll(strings.Join(lines, "\n"), " ", inner), "\n")
	found := strings.Split(m.Text(strings.Join(words, " ")), " ")
	if len(words) != len(lines) || len(found) != len(words) {
		return masked
	}
	for i := range words {
		if found[i] != words[i] && masked[i] == Clean(lines[i]) {
			masked[i] = strings.ReplaceAll(found[i], inner, " ")
		}
	}
	return masked
}

// together changes the texts as one, in a way that keeps the number of lines.
func together(texts []string, change func(string) string) []string {
	lines := strings.Split(change(strings.Join(texts, "\n")), "\n")
	out := make([]string, len(texts))
	at := 0
	for i, text := range texts {
		next := at + strings.Count(text, "\n") + 1
		if next > len(lines) || i == len(texts)-1 && next != len(lines) { // never seen, but then nothing says which line is whose
			return slices.Repeat([]string{hidden}, len(texts))
		}
		out[i] = strings.Join(lines[at:next], "\n")
		at = next
	}
	return out
}

func harmless(v any) bool {
	switch v := v.(type) {
	case nil, bool, json.Number:
		return true
	case string:
		return v == ""
	}
	return false
}
