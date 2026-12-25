package redact

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/url"
	"slices"
	"strings"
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
		m.replacer = nil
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
	out := []string{v, url.QueryEscape(v), url.PathEscape(v), html.EscapeString(v)}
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

func (m *Masker) hideKnown(s string) string {
	if len(m.known) == 0 {
		return s
	}
	if m.replacer == nil {
		forms := make([]string, 0, len(m.known))
		for form := range m.known {
			forms = append(forms, form)
		}
		// The longest first, so that no part of a longer value stays behind.
		slices.SortFunc(forms, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
		pairs := make([]string, 0, 2*len(forms))
		for _, form := range forms {
			pairs = append(pairs, form, hidden)
		}
		m.replacer = strings.NewReplacer(pairs...)
	}
	return m.replacer.Replace(s)
}
