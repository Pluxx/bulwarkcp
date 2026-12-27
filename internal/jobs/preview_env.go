package jobs

import (
	"net/url"
	"path"
	"slices"
	"strings"

	"bulwarkcp/internal/lazyre"
)

const leftOut = "# left out of the preview: "

var (
	databaseName = lazyre.New(`(?i)sql|maria|mongo|postgres|cockroach|crdb|oracle|database|typeorm|knex|prisma|sequelize|turso|planetscale|supabase|firebird` +
		`|(?:^|_)(?:db|pg|oci|jdbc|odbc|tns|neon)\d*(?:_|$)|db\d*(?:pass|pw|user|host|name|port|url|uri|conn|server|schema|socket|dsn|secret|login)|^PG[A-Z]+$`)
	accessName = lazyre.New(`(?i)pass|pwd|(?:^|_|db)pw|secret|token|key|auth|cred`)
	// databaseURL finds addresses of databases, also those of PDO, ADO and JSON with a host and a password.
	databaseURL = lazyre.New(`(?i)\b(?:jdbc|odbc|oci8?|ibm|pdo[-_][a-z0-9]+)(?::|://)` +
		`|\b(?:mysql[a-z0-9]*|mariadb|postgres|postgresql|pgsql|psql|mongodb|sqlsrv|sqlserver|mssql|oracle|cockroachdb|cockroach|crdb|prisma|libsql|db2|firebird)(?:\+[a-z0-9_+]+)?:` +
		`(?://|[a-z_ ]+=)` +
		`|\b(?:host|server|data source|dbname|database|initial catalog|unix_socket)\s*=[^;]*;.*\b(?:password|pwd|user|uid|user id)\s*=` +
		`|\b(?:password|pwd|user|uid|user id)\s*=[^;]*;.*\b(?:host|server|data source|dbname|database|initial catalog|unix_socket)\s*=` +
		`|\bhost=\S+ .*\b(?:dbname|password)=|\b(?:dbname|password)=\S+ .*\bhost=` +
		`|"(?:host|server|database|connection)"\s*:.*"(?:password|pwd)"\s*:|"(?:password|pwd)"\s*:.*"(?:host|server|database|connection)"\s*:`)
	accessValue   = lazyre.New(`(?i)://|@|;|pass|pwd`)
	envAssignment = lazyre.New(`\A\s*(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*=(.*)`)

	// What holds a password, as the last group: an address, a quoted setting of PHP or JSON, and a plain one of a DSN or of nginx.
	urlPassword    = lazyre.New(`()://[^/\s@'"]*:([^@\s'"/]+)@`)
	quotedPassword = lazyre.New(`(?i)([a-z0-9_]*)(?:password|passwd|passwort|pass|pwd)[a-z0-9_]*["'\]\s]*(?:=>|[:=,])\s*(?:"([^"\n]+)"|'([^'\n]+)')`)
	plainPassword  = lazyre.New(`(?i)([a-z0-9_]*)(?:password|passwd|pass|pwd)=([^;'"\s&$()]+)(?:[;&'"\s]|$)`)
	otherService   = lazyre.New(`(?i)smtp|mail|imap|ftp|redis`)
)

// PreviewVariable decides what a preview gets in place of a variable of its original. A preview must never write to the live database, so
// ok is false for everything that may lead there. own: the preview has databases of its own, and swaps point at them.
func PreviewVariable(name, value string, swaps []DatabaseSwap, own bool) (next string, ok bool) {
	line := name + "=" + value
	changed := Repoint(line, swaps)
	next = strings.TrimPrefix(changed, name+"=")
	named := databaseName.MatchString(name)
	switch {
	case leadsBack(next, swaps):
		return "", false
	case value == "":
		return "", true
	case !own:
		return next, changed == line && !named && !databaseURL.MatchString(value)
	case databaseURL.MatchString(next), named && (accessName.MatchString(name) || accessValue.MatchString(next)):
		return next, leadsToCopy(next, swaps)
	}
	return next, true
}

// leadsBack finds a password of the original, also the way it stands in an address.
func leadsBack(text string, swaps []DatabaseSwap) bool {
	return slices.ContainsFunc(swaps, func(s DatabaseSwap) bool { return holdsPassword(text, s.From.Password) })
}

func holdsPassword(text, password string) bool {
	return password != "" && (strings.Contains(text, password) || strings.Contains(text, url.QueryEscape(password)) || strings.Contains(text, url.PathEscape(password)))
}

// leadsToCopy wants the password of a copied database and none besides: the same name of a database on another server proves nothing.
func leadsToCopy(text string, swaps []DatabaseSwap) bool {
	copied := slices.ContainsFunc(swaps, func(s DatabaseSwap) bool { return holdsPassword(text, s.To.Password) })
	return copied && !foreignPassword(text, swaps)
}

func foreignPassword(text string, swaps []DatabaseSwap) bool {
	for _, form := range []*lazyre.Regexp{urlPassword, quotedPassword, plainPassword} {
		for _, m := range form.FindAllStringSubmatch(text, -1) {
			found := strings.Join(m[2:], "")
			ours := slices.ContainsFunc(swaps, func(s DatabaseSwap) bool {
				return found == s.To.Password || found == url.QueryEscape(s.To.Password) || found == url.PathEscape(s.To.Password)
			})
			if !ours && !otherService.MatchString(m[1]) {
				return true
			}
		}
	}
	return false
}

// PreviewCommand points the arguments of a command at the copies. ok is false if one may lead to a live database.
func PreviewCommand(command []string, swaps []DatabaseSwap, own bool) (next []string, ok bool) {
	flag := ""
	for _, arg := range command {
		name, value, pair := strings.Cut(arg, "=")
		if !pair {
			name, value = flag, arg
		}
		changed, ok := PreviewVariable(strings.ReplaceAll(strings.TrimLeft(name, "-"), "-", "_"), value, swaps, own)
		if !ok {
			return nil, false
		}
		if flag = ""; strings.HasPrefix(arg, "-") && !pair {
			flag = arg
		}
		if pair {
			changed = name + "=" + changed
		}
		next = append(next, changed)
	}
	return next, true
}

var nginxParameter = lazyre.New(`(?:fastcgi_param|proxy_set_header|set)\s+\$?([A-Za-z0-9_-]+)\s+([^;"']+|"[^"]*"|'[^']*')`)

// PreviewSnippet does it for the nginx settings of a site. Without ok all of them have to stay behind.
func PreviewSnippet(text string, swaps []DatabaseSwap, own bool) (next string, ok bool) {
	next = Repoint(text, swaps)
	for line := range strings.Lines(next) {
		for _, m := range nginxParameter.FindAllStringSubmatch(line, -1) {
			if _, ok := PreviewVariable(m[1], m[2], swaps, own); !ok {
				return "", false
			}
		}
		if databaseURL.MatchString(line) && (!own || !leadsToCopy(line, swaps)) {
			return "", false
		}
	}
	return next, !leadsBack(next, swaps) && (own || next == text)
}

// previewConfig does the same for a config file. Files of variables lose single lines. Of others nobody can tell what is in them, so they
// only come along if they held the access to a known database and no other password of one.
func previewConfig(file, text string, swaps []DatabaseSwap, own bool) (next string, dropped []string, ok bool) {
	if !strings.HasPrefix(path.Base(file), ".env") {
		next = Repoint(text, swaps)
		return next, nil, next != text && !leadsBack(next, swaps) && !foreignPassword(next, swaps)
	}
	var out strings.Builder
	for line := range strings.Lines(text) {
		m := envAssignment.FindStringSubmatch(line)
		if m == nil { // a comment, or a further line of a value
			if line = Repoint(line, swaps); leadsBack(line, swaps) || databaseURL.MatchString(line) || foreignPassword(line, swaps) {
				line = leftOut + "a line\n"
			}
			out.WriteString(line)
			continue
		}
		value, keep := PreviewVariable(m[1], m[2], swaps, own)
		if !keep {
			dropped = append(dropped, m[1])
			out.WriteString(leftOut + m[1] + "\n")
			continue
		}
		out.WriteString(m[1] + "=" + value + "\n")
	}
	return out.String(), dropped, true
}
