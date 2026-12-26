package validate

import (
	"errors"
	"fmt"
	"regexp/syntax"
	"slices"
	"strings"
)

// A clean path has no part that is "." or "..". The path of a request is clean, and every path that a snippet makes of clean ones
// has to be clean, too. So it doesn't matter which location gets it: snippets have too many ways past a guard to list them all.
var errUnclean = errors.New(`the result could contain "..". Let a group begin right after a "/" and end before the next one, as in ^/old/(.*)$ /new/$1, or let it match no dots, as in ([^/.]+)`)

// pathCheck reads a path piece by piece and looks at the part between two slashes.
type pathCheck struct {
	safe bool // the part surely has a character other than a dot
	dots bool // the part may have dots
	bad  bool
}

func (p *pathCheck) endPart() {
	p.bad = p.bad || p.dots && !p.safe
	p.safe, p.dots = false, false
}

func (p *pathCheck) literal(s string) {
	for _, c := range []byte(s) {
		switch c {
		case '/':
			p.endPart()
		case '.':
			p.dots = true
		default:
			p.safe = true
		}
	}
}

// clean adds whole parts of a clean path. What comes before joins the first of them.
func (p *pathCheck) clean() { p.endPart() }

func (p *pathCheck) group(g group) {
	switch {
	case g.dotless && g.slash:
		p.endPart()
	case g.dotless: // it may also be empty
	case g.fromSlash:
		p.endPart()
		p.dots = !g.toSlash
	case g.slash:
		p.bad = p.bad || !p.safe // it may begin with the end of a part, such as the ".." of "x../"
		p.safe, p.dots = false, !g.toSlash
	default:
		p.dots = true
	}
	p.safe = p.safe || g.endsSafe
}

// checkPath accepts only $uri, which nginx has cleaned. Everything else, also a variable from "set", can hold dots.
func checkPath(path string) error { return checkTarget(path, nil) }

func checkTarget(path string, groups map[string]group) error {
	if strings.Contains(path, `\`) || hasControl(path) {
		return errDots
	}
	pieces, err := splitVariables(path)
	if err != nil {
		return err
	}
	var check pathCheck
	for _, piece := range pieces {
		switch {
		case !piece.variable:
			check.literal(piece.text)
		case piece.text == "uri":
			check.clean()
		case len(piece.text) == 1 && '0' < piece.text[0] && piece.text[0] <= '9' && groups != nil:
			g, known := groups[piece.text]
			if !known {
				return errUnclean
			}
			check.group(g)
		case groups != nil:
			return fmt.Errorf("$%s could lead to files outside the site; use $uri or a group of the pattern", piece.text)
		default:
			return fmt.Errorf("$%s could lead to files outside the site; only $uri is allowed in a path", piece.text)
		}
	}
	check.endPart()
	switch {
	case !check.bad:
		return nil
	case groups == nil || !slices.ContainsFunc(pieces, func(p pathPiece) bool { return p.variable }):
		return errDots
	}
	return errUnclean
}

// group says what a group of a pattern can bring into a path when the pattern matches a clean one.
type group struct {
	dotless bool
	slash   bool // may contain one
	// fromSlash and toSlash: it begins and ends where a part of the path does, so its first and last part are whole.
	fromSlash, toSlash bool
	endsSafe           bool // the last character is neither a dot nor a slash
}

// groupsOf leaves out the groups that it doesn't understand. Go refuses to read what only PCRE knows, such as (?|…), \K or \R.
// The vhost refuses paths with a line break before any pattern sees them, because "$" and "." also stop in front of one.
func groupsOf(pattern string) map[string]group {
	out := map[string]group{}
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil || backReference.MatchString(pattern) || hasBraces(re) {
		return out
	}
	var nested func(*syntax.Regexp)
	nested = func(re *syntax.Regexp) {
		if re.Op == syntax.OpCapture {
			out[fmt.Sprint(re.Cap)] = group{dotless: !matches(re, '.'), slash: matches(re, '/'), fromSlash: startsWithSlash(re)}
		}
		for _, sub := range re.Sub {
			nested(sub)
		}
	}
	nested(re)
	steps := []*syntax.Regexp{re}
	if re.Op == syntax.OpConcat {
		steps = re.Sub
	}
	for i, step := range steps {
		if step.Op != syntax.OpCapture {
			continue
		}
		g := out[fmt.Sprint(step.Cap)] // unlike the others it always takes part, between these neighbours
		g.fromSlash = g.fromSlash || afterSlash(steps[:i])
		g.toSlash = beforeSlash(steps[i+1:]) || i == len(steps)-1 && takesRest(step)
		g.endsSafe = endsSafe(step)
		out[fmt.Sprint(step.Cap)] = g
	}
	return out
}

// hasBraces finds a "{" that Go takes as text. Newer versions of PCRE read more of them as a number of repetitions.
func hasBraces(re *syntax.Regexp) bool {
	return re.Op == syntax.OpLiteral && strings.ContainsAny(string(re.Rune), "{}") || slices.ContainsFunc(re.Sub, hasBraces)
}

func startsWithSlash(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpLiteral:
		return re.Rune[0] == '/'
	case syntax.OpCapture, syntax.OpPlus, syntax.OpConcat:
		return startsWithSlash(re.Sub[0])
	case syntax.OpAlternate:
		return !slices.ContainsFunc(re.Sub, func(sub *syntax.Regexp) bool { return !startsWithSlash(sub) })
	}
	return false
}

// afterSlash looks at what comes before a group. The path itself begins with a slash, too.
func afterSlash(before []*syntax.Regexp) bool {
	if len(before) == 0 {
		return false
	}
	last := before[len(before)-1]
	return last.Op == syntax.OpBeginText || last.Op == syntax.OpLiteral && last.Rune[len(last.Rune)-1] == '/'
}

func beforeSlash(after []*syntax.Regexp) bool {
	if len(after) == 0 {
		return false
	}
	if next := after[0]; next.Op == syntax.OpQuest || next.Op == syntax.OpStar { // as in /?$
		return startsWithSlash(next.Sub[0]) && beforeSlash(after[1:])
	}
	return after[0].Op == syntax.OpEndText || startsWithSlash(after[0])
}

// takesRest recognizes a greedy .* or .+ at the end.
func takesRest(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpCapture:
		return takesRest(re.Sub[0])
	case syntax.OpConcat:
		return takesRest(re.Sub[len(re.Sub)-1])
	case syntax.OpStar, syntax.OpPlus:
		everything := re.Sub[0].Op == syntax.OpAnyChar || re.Sub[0].Op == syntax.OpAnyCharNotNL
		return everything && re.Flags&syntax.NonGreedy == 0
	}
	return false
}

func endsSafe(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpLiteral:
		last := re.Rune[len(re.Rune)-1]
		return last != '.' && last != '/'
	case syntax.OpCapture, syntax.OpPlus:
		return endsSafe(re.Sub[0])
	case syntax.OpConcat:
		return endsSafe(re.Sub[len(re.Sub)-1])
	case syntax.OpCharClass:
		return !matches(re, '.') && !matches(re, '/')
	case syntax.OpAlternate:
		return !slices.ContainsFunc(re.Sub, func(sub *syntax.Regexp) bool { return !endsSafe(sub) })
	}
	return false
}

// matches reports whether a character can be part of what the pattern matches.
func matches(re *syntax.Regexp, c rune) bool {
	switch re.Op {
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return true
	case syntax.OpLiteral:
		return slices.Contains(re.Rune, c)
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] <= c && c <= re.Rune[i+1] {
				return true
			}
		}
	}
	return slices.ContainsFunc(re.Sub, func(sub *syntax.Regexp) bool { return matches(sub, c) })
}
