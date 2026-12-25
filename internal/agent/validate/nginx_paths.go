package validate

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode"
)

// nginx appends paths from a snippet to the document root without cleaning them, and it can read the files of every site. So
// neither a visitor nor the author may bring in "..". Only $uri is safe: nginx has removed the dots from it. Everything else,
// also a variable from "set", can hold them.

var (
	errDots = errors.New("paths must not contain .. or a backslash")
	// PCRE's ways to name a group: (?<x>, (?P<x> and (?'x'. Not the lookbehinds (?<= and (?<!.
	namedGroup = regexp.MustCompile(`\(\?(?:P<|'|<(?:[^=!]|$))`)
	// errNamedGroup: nginx makes a variable of the name, which then wins over its own, such as $http_authorization, in the configs of all sites.
	errNamedGroup = errors.New("groups must not have names, because these would replace variables of all sites: write (…) and use $1 to $9")
	// Go reads it as a character, nginx may read it as what another group has matched.
	backReference = regexp.MustCompile(`\\[1-9]`)
	fileTest      = regexp.MustCompile(`(?s)\A\(\s*!?-[fdex]\s+(.*?)\s*\)\z`)
	fileRoot      = regexp.MustCompile(`\A\$(?:document_root|realpath_root|request_filename)\b`)
)

func checkSnippetPaths(directives []nginxDirective) error {
	loose, bypass := false, false
	for _, d := range directives {
		if len(d.args) == 0 {
			continue // nginx refuses it, or it has no path
		}
		if namedGroup.MatchString(strings.Join(d.args, " ")) {
			return fmt.Errorf("%s: %w", d.name, errNamedGroup)
		}
		var err error
		switch d.name {
		case "try_files":
			err = checkTryFiles(d.args)
		case "index":
			err = checkIndex(d.args)
		case "error_page":
			err = checkErrorPage(d.args[len(d.args)-1])
		case "if":
			err = checkFileTest(strings.Join(d.args, " "))
		case "location":
			err = checkLocation(d.args)
			bypass = bypass || d.nested || strings.HasPrefix(d.args[0], "^~")
		case "rewrite":
			var l bool
			l, err = checkRewrite(d.args)
			loose = loose || l
		}
		if err != nil {
			return fmt.Errorf("%s: %w", d.name, err)
		}
	}
	if loose && bypass {
		return errors.New("rewrite: with ^~ or nested locations, only groups without dots can be used, such as ([^/.]+)")
	}
	return nil
}

func checkTryFiles(args []string) error {
	last := len(args) - 1
	for _, file := range args[:last] {
		if err := checkPath(file); err != nil {
			return err
		}
	}
	return checkInternalURI(args[last])
}

func checkIndex(args []string) error {
	for _, file := range args {
		if strings.Contains(file, "$") {
			return errors.New("variables are not allowed")
		}
		if err := checkPath(file); err != nil {
			return err
		}
	}
	return nil
}

func checkErrorPage(uri string) error {
	if isExternal(uri) {
		return nil
	}
	return checkInternalURI(uri)
}

// isExternal recognizes redirects, which reach the visitor and no file.
func isExternal(uri string) bool {
	return strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") || strings.HasPrefix(uri, "$scheme://")
}

// checkInternalURI accepts a named location, a status such as =404, or a path with any query.
func checkInternalURI(uri string) error {
	uri, _, _ = strings.Cut(uri, "?")
	for _, query := range []string{"$is_args$args", "$is_args$query_string"} { // both are empty when there is no query
		uri = strings.TrimSuffix(uri, query)
	}
	return checkPath(uri)
}

func checkPath(path string) error {
	literal, names, err := splitVariables(path)
	if err != nil {
		return err
	}
	for _, n := range names {
		if n != "uri" {
			return fmt.Errorf("$%s could lead to files outside the site; only $uri is allowed in a path", n)
		}
	}
	return checkLiteral(literal)
}

func checkLiteral(s string) error {
	if strings.Contains(s, "..") || strings.Contains(s, `\`) || hasControl(s) {
		return errDots
	}
	return nil
}

// splitVariables returns the text without its variables, so that dots around an empty one count as neighbours.
func splitVariables(s string) (literal string, names []string, err error) {
	var b strings.Builder
	for {
		text, rest, found := strings.Cut(s, "$")
		b.WriteString(text)
		if !found {
			return b.String(), names, nil
		}
		var name string
		if name, s = variableName(rest); name == "" {
			return "", nil, errors.New("a $ without the name of a variable")
		}
		names = append(names, name)
	}
}

func variableName(s string) (name, rest string) {
	if braced, ok := strings.CutPrefix(s, "{"); ok {
		name, rest, _ = strings.Cut(braced, "}")
		return name, rest
	}
	if s != "" && s[0] >= '0' && s[0] <= '9' {
		return s[:1], s[1:]
	}
	end := strings.IndexFunc(s, func(r rune) bool {
		return r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	})
	if end < 0 {
		return s, ""
	}
	return s[:end], s[end:]
}

func checkFileTest(condition string) error {
	if strings.ContainsFunc(condition, unicode.IsControl) {
		return errors.New("control characters are not allowed")
	}
	m := fileTest.FindStringSubmatch(condition)
	if m == nil {
		return nil // compares variables
	}
	root := fileRoot.FindString(m[1])
	if root == "" {
		return errors.New("test $request_filename or a path that starts with $document_root")
	}
	return checkPath(m[1][len(root):])
}

func checkLocation(args []string) error {
	if strings.HasPrefix(args[0], "~") {
		return nil // a pattern
	}
	return checkLiteral(strings.Join(args, " "))
}

// checkRewrite reports a loose rewrite: "^/x(.*)$ /$1" makes "/../y" out of "/x../y". With "last" nginx looks for the location
// again, and the vhost answers such a path with 404 before any location of the snippet, unless one of those goes first.
func checkRewrite(args []string) (loose bool, err error) {
	if len(args) < 2 {
		return false, nil // nginx refuses it
	}
	flag := ""
	if len(args) > 2 {
		flag = args[2]
	}
	if isExternal(args[1]) || flag == "redirect" || flag == "permanent" {
		return false, nil
	}
	path, _, _ := strings.Cut(args[1], "?")
	literal, names, err := splitVariables(path)
	if err != nil {
		return false, err
	}
	dotless := dotlessGroups(args[0])
	for _, n := range names {
		switch {
		case n == "uri" || dotless[n]:
		case len(n) == 1 && n[0] >= '1' && n[0] <= '9':
			loose = true
		default:
			return false, fmt.Errorf("$%s could lead to files outside the site; use $uri or a group of the pattern", n)
		}
	}
	if loose && flag != "last" {
		return false, errors.New("add the flag last, or use a group without dots, such as ([^/.]+)")
	}
	return loose, checkLiteral(literal)
}

// dotlessGroups names the groups that can't match a dot. A group it doesn't understand is not among them.
func dotlessGroups(pattern string) map[string]bool {
	out := map[string]bool{}
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil || backReference.MatchString(pattern) {
		return out
	}
	var walk func(*syntax.Regexp)
	walk = func(re *syntax.Regexp) {
		if re.Op == syntax.OpCapture {
			out[fmt.Sprint(re.Cap)] = !matchesDot(re)
		}
		for _, sub := range re.Sub {
			walk(sub)
		}
	}
	walk(re)
	return out
}

func matchesDot(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return true
	case syntax.OpLiteral:
		return strings.ContainsRune(string(re.Rune), '.')
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] <= '.' && '.' <= re.Rune[i+1] {
				return true
			}
		}
	}
	for _, sub := range re.Sub {
		if matchesDot(sub) {
			return true
		}
	}
	return false
}
