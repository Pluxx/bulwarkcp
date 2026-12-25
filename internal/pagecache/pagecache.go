// Package pagecache decides when nginx may keep pages of a site. The agent and the API share it.
package pagecache

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
)

// MinMB is the smallest limit on disk.
const MinMB = 10

// Why a page cache that is switched on is not in use. On means that it is.
const (
	On       = "on"
	Offline  = "offline"
	Password = "password"
	IPList   = "ip_list"
	Snippet  = "snippet"
)

// snippetVariables are all part of the key of a page, or the same for every request of the site.
var snippetVariables = []string{
	"uri", "document_uri", "request_uri", "args", "is_args", "query_string", "scheme", "https", "host", "request_method",
	"document_root", "realpath_root", "request_filename", "server_name",
}

// State is empty for a site without a page cache.
func State(s ops.Site) string {
	switch {
	case s.PageCacheSeconds == 0 || s.Kind == "static":
		return ""
	case s.Suspended || s.Maintenance:
		return Offline
	case len(s.BasicAuth) > 0:
		return Password
	case len(s.AllowIPs)+len(s.DenyIPs) > 0:
		return IPList
	case !safeSnippet(s.Snippet):
		return Snippet
	}
	return On
}

// Active reports whether the site's config contains the cache.
func Active(s ops.Site) bool { return State(s) == On }

// safeSnippet refuses what chooses the answer by something that the key does not know, such as the browser or the address.
func safeSnippet(snippet string) bool {
	directives, variables, err := validate.SnippetWords(snippet)
	if err != nil {
		return false
	}
	for _, d := range []string{"allow", "deny", "satisfy"} {
		if directives[d] {
			return false
		}
	}
	return !slices.ContainsFunc(variables, func(name string) bool {
		isGroup := len(name) == 1 && name >= "0" && name <= "9"
		return !isGroup && !strings.HasPrefix(name, "arg_") && !slices.Contains(snippetVariables, name)
	})
}

// Check is for what the validators of single fields can't know. It covers the performance profile, too.
func Check(s ops.Site) error {
	switch {
	case s.Kind != "php" && s.Performance != "":
		return validate.Wrap("performance", errors.New("only a PHP site has this option"))
	case s.PageCacheSeconds == 0:
		return nil
	case s.Kind == "static":
		return validate.Wrap("page_cache", errors.New("a static site needs no page cache, because nginx sends its files already"))
	case s.PageCacheMB < MinMB:
		return validate.Wrap("page_cache_mb", fmt.Errorf("use at least %d MB", MinMB))
	}
	for _, path := range s.PageCacheExclude {
		if decoded, err := url.PathUnescape(path); err != nil || strings.ContainsFunc(decoded, unicode.IsControl) {
			return validate.Wrap("page_cache_exclude", fmt.Errorf("%s: a %% must start a code such as %%20", path))
		}
	}
	return nil
}
