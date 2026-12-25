// Package redact removes secrets and personal data from text before it reaches a model or an external agent.
package redact

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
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
	Key      []byte
	seen     map[string]string
	known    map[string]bool // see Know
	replacer *strings.Replacer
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
func (m *Masker) Text(s string) string {
	s = m.hideRandom(hideSecrets(m.hideKnown(Clean(s))))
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
		for from, to := findAddress(s, start, end); from < to; from, to = findAddress(s, to, end) {
			out.WriteString(s[last:from])
			out.WriteString(m.label("ip", s[from:to]))
			last = to
		}
		out.WriteString(s[last:end])
		return out.String(), last > start
	})
}

const longestAddress = 45

// findAddress returns where an address lies in a run of digits, colons and dots. A run can also hold the colon after
// a name ("client:2001:db8::1") and a port. Class names such as Cache::add must not count.
func findAddress(s string, from, to int) (int, int) {
	colons := strings.Count(s[from:to], ":")
	for start := from; start < to && colons > 1; start++ {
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
				return a, b
			}
		}
	}
	if at := quad.FindStringIndex(s[from:to]); at != nil {
		return hideable(s, from+at[0], from+at[1])
	}
	return 0, 0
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
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || strings.ContainsRune(blanks, r) {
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
		name, _ := v["name"].(string)
		for key, item := range v {
			if key == "value" && SecretKey(name) && !harmless(item) { // {"name": "DB_PASSWORD", "value": …}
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

// list joins lines of text first, because a key in a log or a command spans several of them.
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
	masked := strings.Split(m.Text(strings.Join(lines, "\n")), "\n")
	if strings.Contains(lines[0], " ") || len(masked) != len(lines) {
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

func harmless(v any) bool {
	switch v := v.(type) {
	case nil, bool, json.Number:
		return true
	case string:
		return v == ""
	}
	return false
}
