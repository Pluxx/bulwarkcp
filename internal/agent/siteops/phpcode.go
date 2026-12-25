package siteops

import (
	"regexp"
	"slices"
	"strings"
)

var (
	heredocStart  = regexp.MustCompile(`\A<<<[ \t]*(["']?)([A-Za-z_]\w*)["']?\r?\n`)
	stringVars    = regexp.MustCompile(`\$\w+`)
	remoteStream  = regexp.MustCompile(`\A(?i:data:|php://input|expect://|https?://)`)
	riskyCallable = []string{"assert", "eval", "system", "passthru", "shell_exec", "exec", "popen", "proc_open", "create_function"}
)

// phpSource is PHP code reduced to what the scan rules look at.
type phpSource struct {
	// code has no comments and no text outside the PHP tags. Strings keep only the variables in them and a few
	// telling contents, so that texts and documentation about web shells match no rule.
	code    string
	shell   []string // contents of backtick commands
	longest int      // length of the longest string without spaces, as encoded payloads are
}

func reducePHP(src string) phpSource {
	var out phpSource
	var code strings.Builder
	for {
		i := strings.Index(src, "<?")
		if i < 0 {
			break
		}
		src = src[i+2:]
		if len(src) >= 3 && strings.EqualFold(src[:3], "xml") {
			continue
		}
		if len(src) >= 3 && strings.EqualFold(src[:3], "php") {
			src = src[3:]
		} else {
			src = strings.TrimPrefix(src, "=")
		}
		src = out.block(src, &code)
		code.WriteString(";\n")
	}
	out.code = code.String()
	return out
}

// block reduces one <?php … ?> part and returns what follows it.
func (p *phpSource) block(src string, code *strings.Builder) string {
	for i := 0; i < len(src); {
		rest := src[i:]
		switch c := src[i]; {
		case strings.HasPrefix(rest, "?>"):
			return rest[2:]
		case strings.HasPrefix(rest, "//"), c == '#' && !strings.HasPrefix(rest, "#["):
			end := strings.IndexAny(rest, "\r\n")
			if end < 0 {
				end = len(rest)
			}
			if tag := strings.Index(rest[:end], "?>"); tag >= 0 {
				end = tag
			}
			i += end
		case strings.HasPrefix(rest, "/*"):
			end := strings.Index(rest[2:], "*/")
			if end < 0 {
				return ""
			}
			i += end + 4
			code.WriteByte(' ')
		case c == '\'' || c == '"' || c == '`':
			text, size := quoted(rest)
			i += size
			if c == '`' {
				p.shell = append(p.shell, text)
				code.WriteString("``")
				continue
			}
			code.WriteString(p.literal(text, c))
		case c == '<' && heredocStart.MatchString(rest):
			m := heredocStart.FindStringSubmatch(rest)
			text, size := heredoc(rest[len(m[0]):], m[2])
			i += len(m[0]) + size
			quote := byte('"')
			if m[1] == "'" {
				quote = '\''
			}
			code.WriteString(p.literal(text, quote))
		default:
			code.WriteByte(c)
			i++
		}
	}
	return ""
}

// quoted returns the text of the string that s starts with, and its size with quotes.
func quoted(s string) (string, int) {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case s[0]:
			return s[1:i], i + 1
		}
	}
	return s[1:], len(s)
}

func heredoc(s, label string) (string, int) {
	for at := 0; at < len(s); {
		line, _, more := strings.Cut(s[at:], "\n")
		if rest, ok := strings.CutPrefix(strings.TrimLeft(line, " \t"), label); ok && (rest == "" || !isWord(rest[0])) {
			return s[:at], at + len(line) - len(rest)
		}
		if !more {
			break
		}
		at += len(line) + 1
	}
	return s, len(s)
}

func isWord(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

func (p *phpSource) literal(text string, quote byte) string {
	if len(text) > p.longest && !strings.ContainsAny(text, " \t<") {
		p.longest = len(text)
	}
	q := string(quote)
	switch {
	case slices.Contains(riskyCallable, strings.ToLower(text)):
		return q + strings.ToLower(text) + q
	case remoteStream.MatchString(text):
		return q + "remote:" + q
	case quote == '"' && strings.Count(text, `\x`) >= 3:
		return `"\x"`
	case quote == '"' && strings.Contains(text, "$"):
		return `"` + strings.Join(stringVars.FindAllString(text, 50), " ") + `"`
	}
	return q + q
}
