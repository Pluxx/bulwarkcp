package render

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestProbes(t *testing.T) {
	files, err := SetupFiles(ubuntu)
	if err != nil {
		t.Fatal(err)
	}
	var patterns []*regexp.Regexp
	for _, f := range files {
		for line := range strings.Lines(f.Content) {
			if line = strings.TrimSpace(line); strings.HasSuffix(line, " $bcp_probe_client;") {
				patterns = append(patterns, regexp.MustCompile("(?i)"+strings.TrimSuffix(strings.TrimPrefix(line, `"~*`), `" $bcp_probe_client;`)))
			}
		}
	}
	if len(patterns) != 2 {
		t.Fatal(len(patterns))
	}
	for path, want := range map[string]bool{
		"404/.env": true, "403/shop/.env.production?x": true, "444/.git/config": true, "404/wp-config.php.bak": true, "404/wp-config.php~": true, "404/phpmyadmin/index.php": true, "400/cgi-bin/.%2e/bin/sh": true,
		"404/vendor/phpunit/src/eval-stdin.php": true, "404/actuator/env": true,
		"200/.env": false, "301/.env": false, "500/.env": false, "429/.env": false, "401/.env": false, "404/": false, "404/favicon.ico": false, "404/wp-login.php": false, "403/wp-config.php": false, "404/.well-known/security.txt": false,
		"404/typo3/index.php": false, "404/_profiler": false, "404/search?q=/.env": false, "404/environment": false, "404/apple-touch-icon.png": false, "404/xmlrpc.php": false,
	} {
		for method, counts := range map[string]bool{"GET": want, "HEAD": want, "POST": false} {
			if got := slices.ContainsFunc(patterns, func(p *regexp.Regexp) bool { return p.MatchString(method + path) }); got != counts {
				t.Errorf("%s %s: %v", method, path, got)
			}
		}
	}
}
