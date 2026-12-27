package siterules

import (
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func php(change func(*ops.Site)) ops.Site {
	s := ops.Site{Kind: "php", BasicAuth: []ops.BasicAuth{{User: "me"}}, Limits: ops.Limits{MemoryMB: 512}}
	change(&s)
	return s
}

func TestCheck(t *testing.T) {
	folders := func(paths ...string) ops.Site { return php(func(s *ops.Site) { s.ProtectedPaths = paths }) }
	page := func(code int, path string) ops.Site {
		return php(func(s *ops.Site) { s.ErrorPages = []ops.ErrorPage{{Code: code, Path: path}} })
	}
	worker := func(name string, count, memory int) ops.Worker {
		return ops.Worker{Name: name, Command: []string{"php"}, Count: count, MemoryMB: memory}
	}
	workers := func(list ...ops.Worker) ops.Site { return php(func(s *ops.Site) { s.Workers = list }) }
	for name, c := range map[string]struct {
		site  ops.Site
		field string // of the error
	}{
		"folders":            {folders("/admin", "/admin/", "/a%20b/c", "/", "/index.php/admin"), ""},
		"folders, no login":  {php(func(s *ops.Site) { s.BasicAuth, s.ProtectedPaths = nil, []string{"/admin"} }), "protected_paths"},
		"double slash":       {folders("/shop//admin"), "protected_paths"},
		"hidden slash":       {folders("/shop/%2fadmin"), "protected_paths"},
		"two dots":           {folders("/x/../admin"), "protected_paths"},
		"hidden dots":        {folders("/x/%2e%2e/admin"), "protected_paths"},
		"broken code":        {folders("/a%zz"), "protected_paths"},
		"15 parts":           {folders(strings.Repeat("/a", 15)), ""},
		"21 parts":           {folders(strings.Repeat("/a", 21)), "protected_paths"},
		"hidden parts":       {folders("/a" + strings.Repeat("%2fa", 15)), "protected_paths"},
		"too long":           {folders("/" + strings.Repeat("a", 120)), "protected_paths"},
		"line break":         {folders("/a%0a"), "protected_paths"},
		"page":               {page(404, "/errors/404.html"), ""},
		"page runs PHP":      {page(404, "/404.php"), "error_pages.0.path"},
		"page shows secrets": {page(404, "/.env"), "error_pages.0.path"},
		"page in hidden":     {page(404, "/.git/x.html"), "error_pages.0.path"},
		"page outside":       {page(404, "/../x.html"), "error_pages.0.path"},
		"page with code":     {page(404, "/%2e%2e/x.html"), "error_pages.0.path"},
		"page of an app":     {ops.Site{Kind: "app", ErrorPages: []ops.ErrorPage{{Code: 404, Path: "/404.html"}}}, "error_pages"},
		"page twice": {php(func(s *ops.Site) {
			s.ErrorPages = []ops.ErrorPage{{Code: 404, Path: "/a.html"}, {Code: 404, Path: "/b.html"}}
		}), "error_pages.1.code"},
		"workers":           {workers(worker("a", 2, 128), worker("b", 1, 256)), ""},
		"too much memory":   {workers(worker("a", 2, 128), worker("b", 1, 257)), "workers"},
		"name twice":        {workers(worker("a", 1, 64), worker("a", 1, 64)), "workers.1.name"},
		"worker of a proxy": {ops.Site{Kind: "proxy", Limits: ops.Limits{MemoryMB: 512}, Workers: []ops.Worker{worker("a", 1, 64)}}, "workers"},
	} {
		field := ""
		if err := Check(c.site); err != nil {
			field, _, _ = strings.Cut(err.Error(), ": ")
		}
		if field != c.field {
			t.Errorf("%s: error at %q, want %q", name, field, c.field)
		}
	}
}

func TestFolders(t *testing.T) {
	for want, paths := range map[string][]string{
		"/admin /a b/c":         {"/admin/", "/a%20b/c"},
		"/admin /shop/x /a.php": {"/index.php/admin", "/shop/INDEX.php/x", "/a.php"},
		"":                      {"/admin", "/"}, // the whole site
	} {
		if got := strings.Join(Folders(php(func(s *ops.Site) { s.ProtectedPaths = paths })), " "); got != want {
			t.Errorf("%v: %q, want %q", paths, got, want)
		}
	}
	unreadable := php(func(s *ops.Site) { s.ProtectedPaths = []string{"/admin", "/%zz"} })
	if got := Folders(unreadable); !slices.Equal(got, nil) {
		t.Errorf("a path that can't be read leaves the rest open: %q", got)
	}
}
