package validate

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// nginx and the check must agree on where a word ends, or a directive hides inside one.
func TestSnippetHidesNoDirective(t *testing.T) {
	for _, s := range []string{
		`location /p${ { alias /srv/sites/other/app/; } set $a 1;`,
		`location /p\${ { alias /srv/sites/other/app/; } set $a "}";`,
		`location /p$\{ { alias /srv/; } set $a 1;`,
		`location /p$${ { alias /srv/; } set $a 1;`,
		"set $a ${;alias /srv/;set $b };",
		"set $a ${\n;alias /srv/;set $b };",
		`set $a b\ ;alias /srv/;`,
		`set $a "x";alias /srv/;`,
		`set $a 1; # }` + "\nalias /srv/;",
		"default_type a${{#; location /z { alias /etc/; } location /y {\n}",
		"set $a ${{{ ;alias /srv/; };",
		"set $a ${b{#; alias /srv/;\n",
		"if (-f \"/srv/sites/a/x\\n/../../b/secret\") { return 200; }",
		"if (-f \"$document_root/x\\n/y\") { return 200; }",
	} {
		if NginxSnippet(s) == nil {
			t.Errorf("accepted: %s", s)
		}
	}
	for _, s := range []string{
		`return 301 https://${host}$request_uri;`,
		`set $a "${host} { } ;";`,
		`location ~ "^/x{2}$" { return 404; }`,
		`location /a { add_header X-A b; }`,
		`set $a b\;c;`,
	} {
		if err := NginxSnippet(s); err != nil {
			t.Errorf("refused %s: %v", s, err)
		}
	}
}

// Whatever the check accepts has to be the same words for nginx.
func TestReadsLikeNginx(t *testing.T) {
	parts := []string{"$", "{", "}", ";", "\"", "'", "\\", "#", " ", "\n", "a", ")", "(", "\t", "\r", "${", "${a}"}
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // the same cases every time
	compared := 0
	for range 400_000 {
		var b strings.Builder
		for range 1 + r.IntN(12) {
			b.WriteString(parts[r.IntN(len(parts))])
		}
		tokens, err := nginxTokens(b.String())
		want, refused := ngxRead(b.String())
		if err != nil || refused != nil {
			continue
		}
		var got []string
		for _, token := range tokens {
			if token.symbol != 0 {
				got = append(got, "s:"+string(token.symbol))
			} else {
				got = append(got, "w:"+token.text)
			}
		}
		if !slices.Equal(want, got) {
			t.Fatalf("%q\nnginx: %q\nwe:    %q", b.String(), want, got)
		}
		compared++
	}
	if compared < 10_000 {
		t.Errorf("only %d cases were read by both", compared)
	}
}

// ngxRead is a port of ngx_conf_read_token (nginx 1.24): it returns the flat stream of words and symbols, or an error.
func ngxRead(s string) (out []string, err error) {
	pos := 0
	for {
		args := 0
		found, needSpace, lastSpace, sharp, variable, quoted, sq, dq := false, false, true, false, false, false, false, false
		start := 0
		done := false
		var rc byte
		for !done {
			if pos >= len(s) {
				if args > 0 || !lastSpace {
					return nil, fmt.Errorf("unexpected end of file")
				}
				return out, nil
			}
			ch := s[pos]
			pos++
			if ch == '\n' && sharp {
				sharp = false
			}
			if sharp {
				continue
			}
			if quoted {
				quoted = false
				continue
			}
			if needSpace {
				if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
					lastSpace, needSpace = true, false
					continue
				}
				if ch == ';' {
					rc, done = ';', true
					continue
				}
				if ch == '{' {
					rc, done = '{', true
					continue
				}
				if ch == ')' {
					lastSpace, needSpace = true, false
				} else {
					return nil, fmt.Errorf("unexpected %q", ch)
				}
			}
			if lastSpace {
				start = pos - 1
				if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
					continue
				}
				switch ch {
				case ';', '{':
					if args == 0 {
						return nil, fmt.Errorf("unexpected %q", ch)
					}
					rc, done = ch, true
					continue
				case '}':
					if args != 0 {
						return nil, fmt.Errorf("unexpected }")
					}
					rc, done = '}', true
					continue
				case '#':
					sharp = true
					continue
				case '\\':
					quoted, lastSpace = true, false
					continue
				case '"':
					start++
					dq, lastSpace = true, false
					continue
				case '\'':
					start++
					sq, lastSpace = true, false
					continue
				case '$':
					variable, lastSpace = true, false
					continue
				default:
					lastSpace = false
				}
			} else {
				if ch == '{' && variable {
					continue
				}
				variable = false
				if ch == '\\' {
					quoted = true
					continue
				}
				if ch == '$' {
					variable = true
					continue
				}
				if dq {
					if ch == '"' {
						dq, needSpace, found = false, true, true
					}
				} else if sq {
					if ch == '\'' {
						sq, needSpace, found = false, true, true
					}
				} else if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == ';' || ch == '{' {
					lastSpace, found = true, true
				}
				if found {
					out = append(out, "w:"+s[start:pos-1])
					args++
					if ch == ';' || ch == '{' {
						rc, done = ch, true
						continue
					}
					found = false
				}
			}
		}
		out = append(out, "s:"+string(rc))
	}
}
