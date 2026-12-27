package pagecache

import (
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestState(t *testing.T) {
	with := func(change func(*ops.Site)) ops.Site {
		s := ops.Site{Kind: "php", PageCacheSeconds: 60, PageCacheMB: 100}
		change(&s)
		return s
	}
	snippet := func(text string) ops.Site { return with(func(s *ops.Site) { s.Snippet = text }) }
	for _, c := range []struct {
		site ops.Site
		want string
	}{
		{with(func(*ops.Site) {}), On},
		{with(func(s *ops.Site) { s.PageCacheSeconds = 0 }), ""},
		{with(func(s *ops.Site) { s.Kind = "static" }), ""},
		{with(func(s *ops.Site) { s.Maintenance = true }), Offline},
		{with(func(s *ops.Site) { s.Suspended = true }), Offline},
		{with(func(s *ops.Site) { s.BasicAuth = []ops.BasicAuth{{User: "a"}} }), Password},
		{with(func(s *ops.Site) { s.BasicAuth, s.ProtectedPaths = []ops.BasicAuth{{User: "a"}}, []string{"/admin"} }), On},
		{with(func(s *ops.Site) {
			s.BasicAuth, s.ProtectedPaths = []ops.BasicAuth{{User: "a"}}, []string{"/admin", "/"}
		}), Password},
		{with(func(s *ops.Site) { s.AllowIPs = []string{"10.0.0.0/8"} }), IPList},
		{with(func(s *ops.Site) { s.DenyIPs = []string{"10.0.0.0/8"} }), IPList},
		{snippet("add_header X-Robots-Tag \"noindex\" always;\nrewrite ^/old/(.*)$ /new/$1a last;\nif ($arg_page = 2) { return 301 $scheme://$host$uri; }"), On},
		{snippet("# $http_cookie\nexpires 1h;"), On},
		{snippet("location /x { allow 10.0.0.0/8; deny all; }"), Snippet},
		{snippet("satisfy any;"), Snippet},
		{snippet("if ($http_user_agent ~ Mobile) { rewrite ^ /mobile.php last; }"), Snippet},
		{snippet("if ($cookie_lang = de) { rewrite ^ /de.php; }"), Snippet},
		{snippet(`rewrite ^ "/x.php?ip=${remote_addr}";`), Snippet},
		{snippet("set $bcp_page_cache bcpc_other;"), Snippet},
		{snippet("set $bcpc_demo_cookie '';"), Snippet},
		{snippet("location ~ ^/(?<who>.*)$ { try_files $who =404; }"), Snippet},
		{snippet("location ~ ^/a(?'http_authorization'q)?$ { return 204; }"), Snippet},
		{snippet("add_header \"unclosed"), Snippet},
	} {
		if got := State(c.site); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.site, got, c.want)
		}
	}
}

func TestCheck(t *testing.T) {
	for name, s := range map[string]ops.Site{
		"static":      {Kind: "static", PageCacheSeconds: 60, PageCacheMB: 100},
		"too small":   {Kind: "php", PageCacheSeconds: 60, PageCacheMB: 9},
		"half a code": {Kind: "php", PageCacheSeconds: 60, PageCacheMB: 100, PageCacheExclude: []string{"/100%"}},
		"control":     {Kind: "php", PageCacheSeconds: 60, PageCacheMB: 100, PageCacheExclude: []string{"/%00"}},
		"fast app":    {Kind: "app", Performance: "fast"},
	} {
		if Check(s) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := Check(ops.Site{Kind: "php", Performance: "fast", PageCacheSeconds: 1, PageCacheMB: 10, PageCacheExclude: []string{"/a%20b"}}); err != nil {
		t.Error(err)
	}
}
