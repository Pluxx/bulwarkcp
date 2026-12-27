// Package siterules checks what the settings of a site need from each other. The agent and the API share it.
package siterules

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
)

// Check returns errors that begin with the field, such as "workers.1.name: …".
func Check(s ops.Site) error {
	for _, check := range []func(ops.Site) error{checkFolders, checkErrorPages, checkWorkers} {
		if err := check(s); err != nil {
			return err
		}
	}
	return nil
}

// Folders are the decoded paths below which the site asks for the password. None means everywhere, also when a path can't be read.
// Frameworks take "/index.php/admin" for "/admin", so a script in front of another part is left out.
func Folders(s ops.Site) []string {
	if len(s.BasicAuth) == 0 {
		return nil
	}
	var out []string
	for _, p := range s.ProtectedPaths {
		decoded, err := url.PathUnescape(p)
		parts := strings.Split(strings.Trim(decoded, "/"), "/")
		last := len(parts) - 1
		if err != nil || parts[last] == "" {
			return nil
		}
		folders := slices.DeleteFunc(parts[:last:last], func(part string) bool { return strings.HasSuffix(strings.ToLower(part), ".php") })
		out = append(out, "/"+strings.Join(append(folders, parts[last]), "/"))
	}
	return out
}

// nginx reads at most 4096 characters at once, and a folder becomes a long pattern.
const maxFolderParts, maxFolderLength = 15, 120

func checkFolders(s ops.Site) error {
	if len(s.ProtectedPaths) == 0 {
		return nil
	}
	if len(s.BasicAuth) == 0 {
		return validate.Errorf("protected_paths", "these paths need a login. Add one first, or remove the paths together with the last login")
	}
	if err := validate.EscapedPaths(s.ProtectedPaths); err != nil {
		return validate.Wrap("protected_paths", err)
	}
	for _, p := range s.ProtectedPaths {
		decoded, _ := url.PathUnescape(p)
		if clean := strings.TrimSuffix(decoded, "/"); clean != "" && path.Clean(clean) != clean { // nginx cleans the address first, so it would protect nothing
			return validate.Errorf("protected_paths", "%s: write the path as the browser shows it, without //, /./ and /../", p)
		}
		if len(decoded) > maxFolderLength || strings.Count(decoded, "/") > maxFolderParts {
			return validate.Errorf("protected_paths", "use at most %d folders and %d characters for a path", maxFolderParts, maxFolderLength)
		}
	}
	return nil
}

// errorPage leaves out hidden files and everything that nginx would show instead of run: an error page is public.
var errorPage = lazyre.New(`\A(?:/[A-Za-z0-9_~+@-][A-Za-z0-9._~+@-]*)+\.html?\z`)

func checkErrorPages(s ops.Site) error {
	if len(s.ErrorPages) > 0 && s.Kind != "static" && s.Kind != "php" {
		return validate.Errorf("error_pages", "an app or proxy answers with pages of its own")
	}
	seen := map[int]bool{}
	for i, page := range s.ErrorPages {
		if seen[page.Code] {
			return validate.Errorf(fmt.Sprintf("error_pages.%d.code", i), "there are two pages for %d", page.Code)
		}
		seen[page.Code] = true
		if !errorPage.MatchString(page.Path) {
			return validate.Errorf(fmt.Sprintf("error_pages.%d.path", i), "use an HTML file below the public folder, such as /404.html, without spaces and hidden folders")
		}
	}
	return nil
}

func checkWorkers(s ops.Site) error {
	if len(s.Workers) > 0 && s.Kind == "proxy" {
		return validate.Errorf("workers", "a proxy has no code that a worker could run")
	}
	seen := map[string]bool{}
	memory := 0
	for i, w := range s.Workers {
		if seen[w.Name] {
			return validate.Errorf(fmt.Sprintf("workers.%d.name", i), "there are two workers with the name %s", w.Name)
		}
		seen[w.Name] = true
		memory += w.Count * w.MemoryMB
	}
	if memory > s.Limits.MemoryMB {
		return validate.Errorf("workers", "together they may use %d MB, but the whole site has only %d MB. Start fewer of them, or give them less memory", memory, s.Limits.MemoryMB)
	}
	return nil
}
