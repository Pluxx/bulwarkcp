package validate

import (
	"math/rand/v2"
	"path"
	"regexp"
	"strings"
	"testing"
)

// Every rewrite that the check accepts keeps every clean path clean.
func TestRewritesStayClean(t *testing.T) {
	patterns := []string{
		"/", "a", `\.`, "(.*)", "(.+)", "(.*?)", "([^/]+)", "([^.]+)", `(\.+)`, "(/.*)", `(\d+)`, "(a|/)", "/?", "(/a)?", `(.*\.a)`, "(.)", "$",
	}
	targets := []string{"/", "a", ".", "$1", "$2", "$3", "$uri"}
	characters := []string{"/", "a", ".", "1", "/", "."}
	r := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // the same cases every time
	pick := func(from []string, most int) string {
		var b strings.Builder
		for range 1 + r.IntN(most) {
			b.WriteString(from[r.IntN(len(from))])
		}
		return b.String()
	}
	var paths []string
	for range 500 {
		paths = append(paths, path.Clean("/"+pick(characters, 9)))
	}
	dirty := regexp.MustCompile(`(?:^|/)\.\.?(?:/|$)`)
	number := regexp.MustCompile(`\$(\d)`)
	accepted, applied := 0, 0
	for range 20_000 {
		pattern, target := []string{"^", ""}[r.IntN(2)]+pick(patterns, 5), pick(targets, 5)
		re, err := regexp.Compile(pattern)
		if err != nil || checkRewrite([]string{pattern, target, "last"}) != nil {
			continue
		}
		accepted++
		for _, p := range paths[:50+r.IntN(450)] {
			match := re.FindStringSubmatchIndex(p)
			if match == nil {
				continue
			}
			applied++
			template := number.ReplaceAllString(strings.ReplaceAll(target, "$uri", p), "$${$1}")
			if got := string(re.ExpandString(nil, template, p, match)); dirty.MatchString(got) {
				t.Fatalf("rewrite %s %s makes %q of %q", pattern, target, got, p)
			}
		}
	}
	if accepted < 500 || applied < 10_000 {
		t.Errorf("only %d rewrites were accepted and %d applied", accepted, applied)
	}
}
