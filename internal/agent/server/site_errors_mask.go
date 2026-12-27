package server

import (
	"strings"

	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/render"
)

const (
	errorMessage = 500
	errorPlace   = 250
)

var (
	// Databases quote values that can hold quotes themselves, and Laravel adds the whole query.
	sqlValues = []struct {
		find *lazyre.Regexp
		with string
	}{
		{lazyre.New(`\((?:Connection: [^,()]*, .*?)?SQL: .*$`), "(SQL)"},
		{lazyre.New(`near '.*' at line`), "near '…' at line"},
		{lazyre.New(`Duplicate entry '.*' for key`), "Duplicate entry '…' for key"},
		{lazyre.New(`near ".*": syntax error`), `near "…": syntax error`},
		{lazyre.New(`\)=\(.*?\)`), ")=(…)"},
		{lazyre.New(` with params \[.*\]:`), " with params […]:"},
	}
	addressQuery = lazyre.New(`(\bhttps?://[^\s"'<>?#]{1,1000}|(?:^|[\s"'(])/[^\s"'<>?#]{0,1000})[?#][^\s"'<>]+`)
	addressLabel = lazyre.New(`\[(ip|email)-\w+\]`)
	sqlState     = lazyre.New(`SQLSTATE\[\w{5}\]`)
	// A name in the code instead of a value
	codeName  = lazyre.New(`^\\?[A-Za-z_][\w$]*(?:(?:\\|::)[\w$]+)+(?:\(\))?$`)
	codeWord  = lazyre.New(`^[A-Za-z_@][\w\\.:$/@-]{0,120}(?:\(\))?$`)
	namesCode = lazyre.New(`(?i)\b(?:class|interface|trait|enum|function|method|module|package|extension|table|relation|constraint|service|command) $`)
)

// maskMessage leaves what the code says and hides what may come from a person or differs each time.
func maskMessage(s, site string) string {
	s = strings.ReplaceAll(s, render.SitesDir+site+"/", "")
	for _, v := range sqlValues {
		s = v.find.ReplaceAllString(s, v.with)
	}
	s = addressQuery.ReplaceAllString(s, "$1?…")
	s = addressLabel.ReplaceAllString(redact.Text(s), "[$1]")
	s = maskQuotes(s)
	var out []byte
	last := 0
	for _, m := range sqlState.FindAllStringIndex(s, -1) {
		out = append(foldIDs(out, []byte(s[last:m[0]]), "N", "[id]"), s[m[0]:m[1]]...)
		last = m[1]
	}
	out = foldIDs(out, []byte(s[last:]), "N", "[id]")
	return cutText(strings.Join(strings.Fields(string(out)), " "), errorMessage)
}

// maskQuotes hides quoted values but keeps the names of classes and tables. A quote that doesn't end, because the message was cut, hides the rest.
func maskQuotes(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); {
		quote := s[i]
		if quote != '"' && quote != '\'' && quote != '`' || quote == '\'' && i > 0 && alnum(s[i-1]) { // doesn't
			out.WriteByte(quote)
			i++
			continue
		}
		end := closingQuote(s, i)
		value := s[i+1 : end]
		if !codeName.MatchString(value) && (!codeWord.MatchString(value) || !namesCode.MatchString(s[max(0, i-20):i])) {
			value = "…"
		}
		out.WriteByte(quote)
		out.WriteString(value)
		out.WriteByte(quote)
		i = end + 1
	}
	return out.String()
}

func closingQuote(s string, start int) int {
	for i := start + 1; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == s[start] {
			i++
			continue
		}
		if s[i] == s[start] && (i+1 == len(s) || !alnum(s[i+1])) {
			return i
		}
	}
	return len(s)
}

var releaseFolder = lazyre.New(`^app/(?:releases/\[id\]|current)/`)

// foldPlace makes the same line of code look the same in every release.
func foldPlace(file, line, site string) string {
	if file == "" {
		return ""
	}
	file = strings.TrimPrefix(redact.Clean(file), "file://")
	file = strings.TrimPrefix(file, render.SitesDir+site+"/")
	if strings.HasPrefix(file, "tmp/") || strings.HasPrefix(file, "/tmp/") {
		return "tmp/…:" + line
	}
	file = releaseFolder.ReplaceAllString(string(foldIDs(nil, []byte(file), "[id]", "[id]")), "app/")
	return cutText(file, errorPlace) + ":" + line
}
