package render

import (
	"net/url"
	"regexp"
	"strings"

	"bulwarkcp/internal/pagecache"
)

// PageCacheParent belongs to root. nginx creates the folder of a site in it when it loads the site's config.
const PageCacheParent = "/var/cache"

func PageCacheFolder(site string) string { return "bulwarkcp-page-" + site }
func PageCacheDir(site string) string    { return PageCacheParent + "/" + PageCacheFolder(site) }

// The site asks for a clean page cache by connecting to a socket. systemd listens, so nothing runs until then.
func PageCacheUnit(site string) string       { return "bulwarkcp-site-" + site + "-pagecache.service" }
func PageCacheSocketUnit(site string) string { return "bulwarkcp-site-" + site + "-pagecache.socket" }

func (s SiteInput) PageCache() bool         { return pagecache.Active(s.Site) }
func (s SiteInput) PageCacheDir() string    { return PageCacheDir(s.Name) }
func (s SiteInput) PageCacheSocket() string { return s.Run() + "/page-cache.sock" }

// PageCacheZone also starts the names of the variables, because the configs of all sites share them.
func (s SiteInput) PageCacheZone() string { return "bcpc_" + s.Name }

// PageCacheInactive: nginx drops a page that nobody asked for in this many seconds.
func (s SiteInput) PageCacheInactive() int { return max(60, s.PageCacheSeconds) }

// PageCacheModule is the prefix of the directives.
func (s SiteInput) PageCacheModule() string {
	if s.Kind == "php" && !s.FrankenPHP() {
		return "fastcgi"
	}
	return "proxy"
}

// addressHeader carries the visitor's address from a proxy in front.
type addressHeader struct{ Name, Header string }

func (h addressHeader) Variable() string {
	return strings.ToLower(strings.ReplaceAll(h.Header, "-", "_"))
}
func (h addressHeader) Param() string { return "HTTP_" + strings.ToUpper(h.Variable()) }

// PageCacheAddresses are the headers that the site gets only for pages that nobody else will see. An app gets the others from the vhost.
func (s SiteInput) PageCacheAddresses() []addressHeader {
	out := []addressHeader{{"cfip", "CF-Connecting-IP"}, {"client", "True-Client-IP"}}
	if s.Kind == "php" {
		out = append(out, addressHeader{"xfor", "X-Forwarded-For"}, addressHeader{"xreal", "X-Real-IP"})
	}
	return out
}

// neverCached are the places where common applications sign people in or keep something for one visitor.
var neverCached = []string{
	"/account", "/admin", "/administrator", "/api", "/cart", "/checkout", "/cron.php", "/login", "/logout", "/my-account", "/typo3", "/user",
	"/wp-admin", "/wp-cron.php", "/wp-json", "/wp-login.php",
}

// PageCacheExcluded returns one pattern for each path, as nginx sees the path: decoded.
func (s SiteInput) PageCacheExcluded() ([]string, error) {
	var out []string
	for _, p := range append(append([]string{}, neverCached...), s.PageCacheExclude...) {
		decoded, err := url.PathUnescape(p)
		if err != nil {
			return nil, err
		}
		pattern := "~*^(?:/index\\.php)?" + regexp.QuoteMeta(strings.TrimRight(decoded, "/")) + "(?:/|$)"
		if strings.Trim(decoded, "/") == "" { // only the start page: a prefix would take the whole site
			pattern = "~*^(?:/index\\.php)?/?$"
		}
		out = append(out, pattern)
	}
	return out, nil
}
