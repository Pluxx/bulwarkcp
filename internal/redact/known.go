package redact

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"slices"
	"strings"
	"unicode/utf16"
)

// Shorter values are left to the rules: they would blank out ordinary words.
const shortestKnown = 6

// Weak values that are also words of every log. Hiding them would tell nothing and cost the meaning.
var commonWords = []string{"secret", "password", "changeme", "example", "localhost", "default", "private", "public"}

// Know makes the Masker hide these values wherever they turn up, also in their usual encodings.
func (m *Masker) Know(values ...string) {
	for _, v := range values {
		v = Clean(v)
		if len(v) < shortestKnown || plainWord.MatchString(v) || slices.Contains(commonWords, strings.ToLower(v)) {
			continue
		}
		if m.known == nil {
			m.known = map[string]bool{}
		}
		for _, form := range encodings(v) {
			m.known[form] = true
		}
		m.replacers = [2]*strings.Replacer{}
	}
}

// KnowVariable remembers the value of a variable if its name says that it is secret, and the password of an address.
func (m *Masker) KnowVariable(name, value string) {
	// DB_PASSWORD_FILE names where the secret is.
	plain := plainName(name)
	isPath := (strings.HasSuffix(plain, "_file") || strings.HasSuffix(plain, "_path")) && strings.HasPrefix(value, "/")
	if SecretKey(name) && !isPath {
		m.Know(value)
	}
	if !strings.Contains(value, "://") {
		return
	}
	if u, err := url.Parse(value); err == nil && u.User != nil {
		if password, ok := u.User.Password(); ok {
			m.Know(password)
		}
	}
}

func encodings(v string) []string {
	raw := strings.ReplaceAll(url.QueryEscape(v), "+", "%20") // rawurlencode of PHP
	out := []string{v, raw, url.QueryEscape(v), url.PathEscape(v), html.EscapeString(v), asciiJSON(v)}
	for _, once := range out[1:4] {
		out = append(out, url.QueryEscape(once)) // an address within an address
	}
	if quoted, err := json.Marshal(v); err == nil {
		out = append(out, string(quoted[1:len(quoted)-1]))
	}
	var plain strings.Builder
	e := json.NewEncoder(&plain)
	e.SetEscapeHTML(false)
	if e.Encode(v) == nil {
		out = append(out, strings.TrimSuffix(plain.String()[1:], "\"\n"))
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		out = append(out, encoding.EncodeToString([]byte(v)))
	}
	return out
}

// asciiJSON is what json_encode of PHP writes: "\/" and no letters beyond ASCII.
func asciiJSON(v string) string {
	var out strings.Builder
	for _, unit := range utf16.Encode([]rune(v)) {
		switch {
		case unit == '"' || unit == '\\' || unit == '/':
			out.WriteByte('\\')
			out.WriteByte(byte(unit))
		case unit == '\t':
			out.WriteString(`\t`)
		case unit == '\n':
			out.WriteString(`\n`)
		case unit < ' ' || unit > '~':
			fmt.Fprintf(&out, `\u%04x`, unit)
		default:
			out.WriteByte(byte(unit))
		}
	}
	return out.String()
}

// hideKnown keeps the number of lines in a list.
func (m *Masker) hideKnown(s string, list bool) string {
	if len(m.known) == 0 {
		return s
	}
	if m.replacers[0] == nil {
		forms := make([]string, 0, len(m.known))
		for form := range m.known {
			forms = append(forms, form)
		}
		// The longest first, so that no part of a longer value stays behind.
		slices.SortFunc(forms, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
		for i := range m.replacers {
			pairs := make([]string, 0, 2*len(forms))
			for _, form := range forms {
				pairs = append(pairs, form, placeholder(form, i == 1))
			}
			m.replacers[i] = strings.NewReplacer(pairs...)
		}
	}
	if list {
		return m.replacers[1].Replace(s)
	}
	return m.replacers[0].Replace(s)
}
