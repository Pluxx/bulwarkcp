package siteconf

import (
	"errors"
	"path/filepath"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

func TestFieldsOfLists(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	worker := apigen.Worker{Name: "queue", Command: []string{"php", "bin/console"}, Count: 1, MemoryMb: 128}
	for name, c := range map[string]struct {
		change func(*apigen.SiteConfig)
		field  string
	}{
		"good":             {func(c *apigen.SiteConfig) { c.Workers = &[]apigen.Worker{worker} }, ""},
		"name":             {func(c *apigen.SiteConfig) { bad := worker; bad.Name = "a@b"; c.Workers = &[]apigen.Worker{worker, bad} }, "workers.1.name"},
		"memory":           {func(c *apigen.SiteConfig) { bad := worker; bad.Count = 5; c.Workers = &[]apigen.Worker{bad} }, "workers"},
		"page":             {func(c *apigen.SiteConfig) { c.ErrorPages = &[]apigen.ErrorPage{{Code: 404, Path: "404.html"}} }, "error_pages.0.path"},
		"page with PHP":    {func(c *apigen.SiteConfig) { c.ErrorPages = &[]apigen.ErrorPage{{Code: 404, Path: "/404.php"}} }, "error_pages.0.path"},
		"folder, no login": {func(c *apigen.SiteConfig) { c.ProtectedPaths = &[]string{"/admin"} }, "protected_paths"},
	} {
		config := Default()
		config.PhpVersion, config.Domains = "8.4", []string{"shop.test"}
		c.change(&config)
		_, err := BuildWith(t.Context(), s.Queries, nil, db.Site{Name: "shop", State: "active"}, config)
		field := ""
		if wrong, ok := errors.AsType[*FieldError](err); ok {
			field = wrong.Field
		} else if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if field != c.field {
			t.Errorf("%s: %v at %q, want %q", name, err, field, c.field)
		}
	}
	// What a later version refuses must not keep a site from being suspended.
	old := db.Site{Name: "shop", State: "suspended", Config: `{"php_version":"8.4","domains":["shop.test"],"workers":[{"name":"a b"}],"protected_paths":["/admin"]}`}
	if got, err := Build(t.Context(), s.Queries, nil, old); err != nil || len(got.Workers)+len(got.ProtectedPaths) != 0 {
		t.Errorf("suspended: %+v %v", got.Workers, err)
	}
}
