package siteconf

import (
	"slices"
	"strings"

	"bulwarkcp/internal/api/apigen"
)

// Plenty for somebody who has forgotten the password, and nothing for a program that guesses it. WordPress gets more, because its app and
// Jetpack do everything through xmlrpc.php.
const (
	loginsPerMinute          = 10
	wordPressLoginsPerMinute = 30
)

// noUploadedPHP was the rule of the versions before 0.1.3.
const noUploadedPHP = `# PHP never runs from the folder with uploads.
location ~* "^/wp-content/uploads/.*\.php(?:/|$)" {
    return 404;
}
`

// wordPressRule: a plugin that lets a PHP file through must not become a way to run it. WordPress itself includes the files in these
// folders, but nobody has to open them by their address. Plugins and themes stay, because some have files that browsers ask for.
const wordPressRule = `# PHP runs only from WordPress itself, its plugins and themes, never from uploads, caches or files that somebody put next to them.
location ~* "/wp-content/(?:(?!(?:mu-)?plugins/|themes/)[^/]+/.*|[^/]+)\.php(?:/|$)" {
    return 404;
}
`

var wordPressLogins = []string{"/wp-login.php", "/xmlrpc.php"}

// ProtectWordPress adds what a WordPress site should have, and tells whether something was missing. A limit that somebody has chosen
// stays, also 0.
func ProtectWordPress(c *apigen.SiteConfig) (changed bool) {
	if !strings.Contains(c.Snippet, wordPressRule) {
		c.Snippet = wordPressRule + strings.Replace(c.Snippet, noUploadedPHP, "", 1)
		changed = true
	}
	return limitLogins(c, wordPressLoginsPerMinute, wordPressLogins) || changed
}

// LimitLogins sets the usual limit unless there was a decision about it already.
func LimitLogins(c *apigen.SiteConfig, paths []string) bool {
	return limitLogins(c, loginsPerMinute, paths)
}

func limitLogins(c *apigen.SiteConfig, limit int, paths []string) bool {
	if c.LoginLimit != nil || len(paths) == 0 {
		return false
	}
	list := slices.Clone(paths)
	c.LoginLimit, c.LoginPaths = &limit, &list
	return true
}
