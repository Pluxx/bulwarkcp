package validate

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"bulwarkcp/internal/lazyre"
)

// nginx appends paths from a snippet to the document root without cleaning them, and it can read the files of every site. So
// neither a visitor nor the author may bring in "..". The vhost has guards of its own; neither relies on the other.

var (
	errDots = errors.New("paths must not contain .. or a backslash")
	// PCRE's ways to name a group: (?<x>, (?P<x> and (?'x'. Not the lookbehinds (?<= and (?<!.
	namedGroup = lazyre.New(`\(\?(?:P<|'|<(?:[^=!]|$))`)
	// errNamedGroup: nginx makes a variable of the name, which then wins over its own, such as $http_authorization, in the configs of all sites.
	errNamedGroup = errors.New("groups must not have names, because these would replace variables of all sites: write (…) and use $1 to $9")
	// Go reads it as a character, nginx may read it as what another group has matched.
	backReference = lazyre.New(`\\[1-9]`)
	fileTest      = lazyre.New(`(?s)\A\(\s*!?-[fdex]\s+(.*?)\s*\)\z`)
	fileRoot      = lazyre.New(`\A\$(?:document_root|realpath_root|request_filename)\b`)
)

func checkSnippetPaths(directives []nginxDirective) error {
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
		case "rewrite":
			err = checkRewrite(d.args)
		case "set":
			err = checkSet(d.args[0])
		}
		if err != nil {
			return fmt.Errorf("%s: %w", d.name, err)
		}
	}
	return nil
}

// requestVariables are families that nginx fills by itself. Once a "set" names one of them, that one is empty for every other site, too.
var requestVariables = []string{"$http_", "$sent_http_", "$sent_trailer_", "$upstream_", "$arg_", "$cookie_"}

// checkSet protects the variables of the panel, such as the guard in front of each root, and those of other sites. nginx ignores the case of names.
func checkSet(variable string) error {
	variable = strings.ToLower(variable)
	if strings.HasPrefix(variable, "$bcp") {
		return errors.New("variables that begin with bcp belong to the panel")
	}
	for _, family := range requestVariables {
		if strings.HasPrefix(variable, family) {
			return fmt.Errorf("variables that begin with %s belong to nginx", family[1:])
		}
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

func checkLiteral(s string) error {
	if strings.Contains(s, "..") || strings.Contains(s, `\`) || hasControl(s) {
		return errDots
	}
	return nil
}

type pathPiece struct {
	text     string // or the name of the variable
	variable bool
}

func splitVariables(s string) (pieces []pathPiece, err error) {
	for {
		text, rest, found := strings.Cut(s, "$")
		if text != "" {
			pieces = append(pieces, pathPiece{text: text})
		}
		if !found {
			return pieces, nil
		}
		var name string
		if name, s = variableName(rest); name == "" {
			return nil, errors.New("a $ without the name of a variable")
		}
		pieces = append(pieces, pathPiece{name, true})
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

func checkRewrite(args []string) error {
	if len(args) < 2 {
		return nil // nginx refuses it
	}
	flag := ""
	if len(args) > 2 {
		flag = args[2]
	}
	if isExternal(args[1]) || flag == "redirect" || flag == "permanent" {
		return nil
	}
	path, _, _ := strings.Cut(args[1], "?")
	return checkTarget(path, groupsOf(args[0]))
}
