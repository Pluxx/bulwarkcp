package jobs

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	hiddenText   = "***"
	longSecret   = 8 // hidden wherever it stands
	shortestMask = 4 // hidden only as a word of its own
)

// appSecrets replaces secret values in text that comes from containers, Docker, a build or a registry.
type appSecrets struct {
	mu     sync.Mutex
	values []string
	mask   func(string) string
}

func (s *appSecrets) add(values ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values = append(s.values, values...)
	s.mask = maskValues(s.values, shortestMask)
}

func (s *appSecrets) hide(text string) string {
	s.mu.Lock()
	mask := s.mask
	s.mu.Unlock()
	if mask == nil {
		return text
	}
	return mask(text)
}

// maskValues hides values of at least this length, also the way that JSON, addresses and base64 write them.
func maskValues(values []string, least int) func(string) string {
	var long, short []string
	for _, value := range longestFirst(values) {
		if len(value) < least || isPlain(value) {
			continue
		}
		for _, form := range writtenForms(value) {
			if len(form) >= longSecret {
				long = append(long, form)
			} else {
				short = append(short, form)
			}
		}
	}
	var pairs []string
	for _, form := range longestFirst(long) {
		pairs = append(pairs, form, hiddenText)
	}
	short = longestFirst(short)
	replacer := strings.NewReplacer(pairs...)
	return func(text string) string {
		text = replacer.Replace(text)
		for _, form := range short {
			text = maskWord(text, form)
		}
		return text
	}
}

// longestFirst starts with the longest one, so that a secret inside another leaves no rest of it.
func longestFirst(values []string) []string {
	values = slices.Clone(values)
	slices.SortFunc(values, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return slices.Compact(values)
}

var plainWords = []string{
	"true", "false", "null", "none", "auto", "info", "warn", "warning", "error", "debug", "trace", "fatal", "prod", "test", "testing", "staging", "stage", "local", "live", "release",
	"json", "text", "http", "https", "utf8", "utf-8", "disable", "enable", "enabled", "require", "always", "never", "stdout", "stderr",
}

// isPlain: the log would lose ordinary words, years and ports.
func isPlain(value string) bool {
	if slices.Contains(plainWords, strings.ToLower(value)) {
		return true
	}
	return len(value) < 5 && strings.Trim(value, "0123456789") == ""
}

func writtenForms(value string) []string {
	raw, query := []byte(value), url.QueryEscape(value)
	return []string{
		value, inJSON(value, true), inJSON(value, false), query, strings.ReplaceAll(query, "+", "%20"), url.PathEscape(value),
		base64.StdEncoding.EncodeToString(raw), base64.RawStdEncoding.EncodeToString(raw), base64.URLEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw),
	}
}

func inJSON(value string, escapeHTML bool) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(escapeHTML)
	if encoder.Encode(value) != nil {
		return value
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(out.String()), `"`), `"`)
}

// maskWord leaves a value alone that is only a part of a longer word.
func maskWord(text, word string) string {
	var out strings.Builder
	done, from := 0, 0
	for {
		at := strings.Index(text[from:], word)
		if at < 0 {
			break
		}
		start, end := from+at, from+at+len(word)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if partOfWord(before) || partOfWord(after) {
			from = start + 1
			continue
		}
		out.WriteString(text[done:start] + hiddenText)
		done, from = end, end
	}
	return out.String() + text[done:]
}

func partOfWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
