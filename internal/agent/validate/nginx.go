package validate

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// snippetDirectives may appear in a site's own nginx snippet. Everything that reads files, talks to other
// hosts, changes logging or loads code is missing on purpose.
var snippetDirectives = map[string]bool{
	"add_header": true, "expires": true, "return": true, "rewrite": true, "set": true, "if": true, "location": true,
	"error_page": true, "client_max_body_size": true, "client_body_timeout": true, "gzip": true, "gzip_types": true,
	"gzip_min_length": true, "charset": true, "default_type": true, "deny": true, "allow": true, "limit_rate": true,
	"limit_rate_after": true, "etag": true, "if_modified_since": true, "index": true, "try_files": true, "break": true,
	"satisfy": true, "autoindex": true, "sub_filter": true, "sub_filter_once": true, "sub_filter_types": true,
}

const maxSnippet = 32 << 10

// NginxSnippet allows a fixed set of directives with balanced braces.
func NginxSnippet(s string) error {
	if len(s) > maxSnippet || strings.ContainsRune(s, 0) {
		return errors.New("larger than 32 KB or not text")
	}
	tokens, err := nginxTokens(s)
	if err != nil {
		return err
	}
	directives, err := nginxDirectives(tokens)
	if err != nil {
		return err
	}
	return checkSnippetPaths(directives)
}

type nginxDirective struct {
	name   string
	args   []string
	nested bool // inside a location
}

func nginxDirectives(tokens []nginxToken) ([]nginxDirective, error) {
	var out []nginxDirective
	var blocks []string // names of the open ones
	start := true
	for _, t := range tokens {
		switch {
		case t.symbol == '}':
			if !start || len(blocks) == 0 {
				return nil, errors.New("unbalanced braces, or a missing semicolon")
			}
			blocks = blocks[:len(blocks)-1]
		case t.symbol != 0:
			if start {
				return nil, fmt.Errorf("unexpected %q", t.symbol)
			}
			if t.symbol == '{' {
				blocks = append(blocks, out[len(out)-1].name)
			}
			start = true
		case start:
			if !snippetDirectives[t.text] {
				return nil, fmt.Errorf("directive %q is not allowed", t.text)
			}
			start = false
			out = append(out, nginxDirective{name: t.text, nested: slices.Contains(blocks, "location")})
		default:
			last := &out[len(out)-1]
			last.args = append(last.args, nginxUnescape(t.text))
		}
	}
	if len(blocks) != 0 || !start {
		return nil, errors.New("unbalanced braces, or a missing semicolon")
	}
	return out, nil
}

// nginxUnescape does what nginx does to a word of its config; other backslashes stay.
func nginxUnescape(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\'`, `'`, `\t`, "\t", `\r`, "\r", `\n`, "\n").Replace(s)
}

type nginxToken struct {
	text   string
	symbol byte // one of ; { } or 0 for a word
}

func nginxTokens(s string) ([]nginxToken, error) {
	var out []nginxToken
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '#':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == ';' || c == '{' || c == '}':
			out = append(out, nginxToken{symbol: c})
			i++
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) {
				return nil, errors.New("unclosed quote")
			}
			if j+1 < len(s) && !strings.ContainsRune(" \t\r\n;{)", rune(s[j+1])) {
				return nil, errors.New("missing space after a quoted value")
			}
			out = append(out, nginxToken{text: s[i+1 : j]})
			i = j + 1
		case c < ' ' || c == 0x7f:
			return nil, errors.New("contains control characters")
		default:
			j, err := nginxWordEnd(s, i)
			if err != nil {
				return nil, err
			}
			if j > len(s) {
				return nil, errors.New("ends with a backslash")
			}
			out = append(out, nginxToken{text: s[i:j]})
			i = j
		}
	}
	return out, nil
}

var bracedVariable = regexp.MustCompile(`\A\$\{[A-Za-z0-9_]+\}`)

// nginxWordEnd finds the end of an unquoted word where ngx_conf_read_token finds it: whatever is read differently hides a
// directive from the check. nginx keeps every "{" that follows "$" or "${", so only a complete ${name} may bring one in.
// More than len(s) means that the text ends with a backslash.
func nginxWordEnd(s string, i int) (int, error) {
	for i < len(s) {
		switch c := s[i]; {
		case c == '\\':
			i += 2
		case strings.HasPrefix(s[i:], "${"):
			name := bracedVariable.FindString(s[i:])
			if name == "" {
				return 0, errors.New("write a variable as ${name}, and put anything else with ${ in quotes")
			}
			i += len(name)
		case strings.IndexByte(" \t\r\n;{", c) >= 0:
			return i, nil
		default:
			i++
		}
	}
	return i, nil
}

// TopLevelDirectives names the directives of a valid snippet outside any block.
func TopLevelDirectives(snippet string) map[string]bool {
	found := map[string]bool{}
	tokens, err := nginxTokens(snippet)
	if err != nil {
		return found
	}
	depth, start := 0, true
	for _, t := range tokens {
		switch t.symbol {
		case 0:
			if start && depth == 0 {
				found[t.text] = true
			}
			start = false
			continue
		case '{':
			depth++
		case '}':
			depth--
		}
		start = true
	}
	return found
}

var anyVariable = regexp.MustCompile(`\$\{?([0-9]|[A-Za-z_][A-Za-z0-9_]*)`)

// SnippetWords returns the directives of a snippet at any depth, and the variables that it reads or sets.
func SnippetWords(snippet string) (directives map[string]bool, variables []string, err error) {
	tokens, err := nginxTokens(snippet)
	if err != nil {
		return nil, nil, err
	}
	found, err := nginxDirectives(tokens)
	if err != nil {
		return nil, nil, err
	}
	directives = map[string]bool{}
	for _, d := range found {
		directives[d.name] = true
		if namedGroup.MatchString(strings.Join(d.args, " ")) {
			return nil, nil, errNamedGroup
		}
		for _, arg := range d.args {
			for _, match := range anyVariable.FindAllStringSubmatch(arg, -1) {
				variables = append(variables, match[1])
			}
		}
	}
	return directives, variables, nil
}
