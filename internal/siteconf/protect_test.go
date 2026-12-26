package siteconf

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestProtectWordPress(t *testing.T) {
	c := Default()
	c.Snippet = noUploadedPHP + "client_max_body_size 5m;\n"
	if !ProtectWordPress(&c) || c.Snippet != wordPressRule+"client_max_body_size 5m;\n" {
		t.Errorf("got %q", c.Snippet)
	}
	if *c.LoginLimit != wordPressLoginsPerMinute || !slices.Equal(*c.LoginPaths, wordPressLogins) {
		t.Errorf("%d %v", *c.LoginLimit, *c.LoginPaths)
	}
	if ProtectWordPress(&c) {
		t.Error("a second time changes nothing")
	}
	off := 0
	c.LoginLimit = &off
	if ProtectWordPress(&c) || *c.LoginLimit != 0 {
		t.Error("whoever switched the limit off keeps it so")
	}
}

func TestWordPressRule(t *testing.T) {
	_, rest, _ := strings.Cut(wordPressRule, `~* "`)
	text, _, _ := strings.Cut(rest, `" {`)
	// Go has no lookahead, so the two halves are tried one after the other.
	text = "(?i)" + strings.Replace(text, `(?!(?:mu-)?plugins/|themes/)`, "", 1)
	rule, allowed := regexp.MustCompile(text), regexp.MustCompile(`(?i)/wp-content/(?:(?:mu-)?plugins|themes)/`)
	for path, blocked := range map[string]bool{
		"/wp-content/x.php": true, "/wp-content/uploads/2026/a.php": true, "/wp-content/CACHE/a.PHP/b": true, "/blog/wp-content/languages/a.php": true,
		"/wp-content/plugins/a/b.php": false, "/wp-content/themes/a/b.php": false, "/wp-content/uploads/a.jpg": false, "/wp-login.php": false,
	} {
		if got := rule.MatchString(path) && !allowed.MatchString(path); got != blocked {
			t.Errorf("%s: %v", path, got)
		}
	}
}
