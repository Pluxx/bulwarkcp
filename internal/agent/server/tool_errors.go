package server

import (
	"errors"
	"path"
	"regexp"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/render"
)

// The messages of nginx, sshd and the database clients quote what they stumbled over: a line of another site's config, a customer's
// row or a password. Errors reach the API and the audit log, so only the line that says what is wrong stays, without quotes.

const (
	hiddenQuote   = `"…"`
	maxToolErrors = 3
	maxToolLine   = 500
)

var (
	// Files that nginx can't open are reported in the format of its log.
	nginxProblem = regexp.MustCompile(`^(?:nginx:|\d{4}/\S+ \S+) \[(?:emerg|alert|crit|error)\] (?:\d+#\d+: )?(.+?)(?: in (/\S+):(\d+))?$`)
	quotedPart   = regexp.MustCompile(`".*"|".*`)
	quotedPath   = regexp.MustCompile(`"/[\w./-]*"`)
	sshdProblem  = regexp.MustCompile(`^/\S+?:? line \d+: [A-Za-z ]+`)
)

// nginxError explains why nginx refuses the config. own is the vhost of the site that somebody changes, or empty: only its content
// may be shown.
func nginxError(output, own string) string {
	for line := range strings.Lines(output) {
		m := nginxProblem.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		message, file, line := m[1], m[2], m[3]
		hidden := quotedPart.ReplaceAllString(message, hiddenQuote)
		site := strings.TrimSuffix(path.Base(own), ".conf")
		switch {
		case file == "" && (own == "" || strings.Contains(message, render.SitesDir+site+"/")) && !strings.Contains(quotedPath.ReplaceAllString(message, ""), `"`): // names files, not their content
			return cutLine(message)
		case file == "":
			return cutLine(hidden)
		case file == own:
			return cutLine(message + " in line " + line + " of this site's config")
		case own != "" && path.Dir(file) == path.Dir(own): // unnamed: a developer may not know the other site
			return cutLine(hidden + " in the config of another site")
		}
		return cutLine(hidden + " in " + file + ":" + line)
	}
	return `run "nginx -t" on the server to see why`
}

func sshdError(err error) error {
	return shortened(err, func(output string) string {
		return keepLines(output, func(line string) string { return sshdProblem.FindString(line) })
	})
}

var (
	databaseProblem = regexp.MustCompile(`^(?:ERROR\b|FATAL:|psql:.*(?:ERROR|FATAL|error):|pg_dump: error:|mariadb(?:-dump)?:|mysqldump:)`)
	dumpQuery       = regexp.MustCompile(`execute '.*?': `)
	// What follows can be a part of the statement.
	statementPart = regexp.MustCompile(`(?i)\b(?:near|query was|LINE \d+:|invalid command)\b.*`)
	// The word before the name of something that may be shown.
	namedThing = regexp.MustCompile(`(?i)\b(?:tables?|database|column|user|relation|role|schema|extension|type|function|collation:?|character set:?|engine|key|constraint|index|view|sequence|language|parameter) $`)
	plainName  = regexp.MustCompile(`^[\w.$-]{1,128}$`)
)

// databaseError is for the clients of MariaDB and PostgreSQL.
func databaseError(err error) error {
	return shortened(err, func(output string) string {
		return keepLines(output, func(line string) string {
			if !databaseProblem.MatchString(line) {
				return ""
			}
			line = dumpQuery.ReplaceAllString(line, "execute a query: ")
			return hideValues(statementPart.ReplaceAllString(line, "…"))
		})
	})
}

// hideValues cuts a line at the first quote that isn't a name. A value can contain quotes itself, so nobody knows where it ends.
func hideValues(line string) string {
	for at := 0; at < len(line); {
		i := strings.IndexAny(line[at:], "\"'`")
		if i < 0 {
			break
		}
		start := at + i
		if start > 0 && line[start] == '\'' && isLetter(line[start-1]) { // doesn't
			at = start + 1
			continue
		}
		length := strings.IndexByte(line[start+1:], line[start])
		if length < 0 || !namedThing.MatchString(line[:start]) || !plainName.MatchString(line[start+1:start+1+length]) {
			return line[:start] + hiddenQuote
		}
		at = start + length + 2
	}
	return line
}

func isLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }

// shortened leaves errors alone that don't come from a program.
func shortened(err error, describe func(output string) string) error {
	var failed *exec.Error
	if !errors.As(err, &failed) {
		return err
	}
	text := describe(failed.Output)
	if text == "" {
		text = "it gave no reason that can be shown here"
	}
	return &exec.Error{Name: failed.Name, Code: failed.Code, Output: text}
}

func keepLines(output string, keep func(string) string) string {
	var out []string
	for line := range strings.Lines(output) {
		if text := keep(strings.TrimSpace(line)); text != "" && len(out) < maxToolErrors {
			out = append(out, cutLine(text))
		}
	}
	return strings.Join(out, "\n")
}

func cutLine(s string) string {
	if len(s) > maxToolLine {
		s = s[:maxToolLine] + "…"
	}
	return strings.ToValidUTF8(s, "?")
}
