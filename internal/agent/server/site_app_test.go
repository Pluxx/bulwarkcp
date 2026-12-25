package server

import (
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestNewAppJob(t *testing.T) {
	site := func() ops.Site {
		return ops.Site{Name: "shop", Kind: "php", Domains: []string{"shop.test"}, Docroot: "public", PHPVersion: "8.4", Env: []ops.Env{
			{Name: "DB_NAME", Value: "shop"}, {Name: "COMPOSER_HOME", Value: "/srv/sites/shop/app"}, {Name: "NODE_OPTIONS", Value: "--require ./x.js"},
		}}
	}
	input := func() ops.SiteAppInstallIn {
		return ops.SiteAppInstallIn{Name: "shop", App: "typo3", Title: "Shop", AdminUser: "dana", AdminEmail: "dana@example.com", AdminPassword: "Correct-horse-1"}
	}
	job, err := newAppJob(site(), input())
	if err != nil || job.fetch.Constraint != "^14" || job.fetch.PHP != "8.4" || len(job.setup.Database) != 1 {
		t.Fatalf("%+v %v", job, err)
	}
	for name, change := range map[string]func(*ops.Site, *ops.SiteAppInstallIn){
		"unknown app":    func(_ *ops.Site, in *ops.SiteAppInstallIn) { in.App = "../x" },
		"static":         func(s *ops.Site, _ *ops.SiteAppInstallIn) { s.Kind = "static" },
		"public folder":  func(s *ops.Site, _ *ops.SiteAppInstallIn) { s.Docroot = "." },
		"old PHP":        func(s *ops.Site, _ *ops.SiteAppInstallIn) { s.PHPVersion = "8.1" },
		"no database":    func(s *ops.Site, _ *ops.SiteAppInstallIn) { s.Env = s.Env[1:] },
		"no password":    func(_ *ops.Site, in *ops.SiteAppInstallIn) { in.AdminPassword = "" },
		"weak password":  func(_ *ops.Site, in *ops.SiteAppInstallIn) { in.AdminPassword = "correct horse battery" },
		"php for static": func(_ *ops.Site, in *ops.SiteAppInstallIn) { in.App = "astro" },
		"worker": func(s *ops.Site, _ *ops.SiteAppInstallIn) {
			s.PHPVersion, s.PHP = "8.5", ops.PHPSettings{Runtime: "frankenphp", WorkerScript: "index.php", Workers: 2}
		},
	} {
		s, in := site(), input()
		change(&s, &in)
		if _, err := newAppJob(s, in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	plain := site()
	plain.Env = nil
	if _, err := newAppJob(plain, ops.SiteAppInstallIn{Name: "shop", App: "symfony"}); err != nil {
		t.Errorf("Symfony needs no database: %v", err)
	}
}
