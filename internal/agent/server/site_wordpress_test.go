package server

import (
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestWordPressJob(t *testing.T) {
	good := func() ops.Site {
		return ops.Site{Name: "blog", Kind: "php", Domains: []string{"*.blog.test", "blog.test"}, Docroot: "public", Env: []ops.Env{{Name: "DB_NAME", Value: "blog"}, {Name: "PHP_INI_SCAN_DIR", Value: "/srv/sites/blog/app"}}}
	}
	job, err := wordPressJob(good(), ops.SiteWordpressIn{})
	if err != nil || job.URL != "http://blog.test" {
		t.Fatalf("%+v %v", job, err)
	}
	if len(job.Database) != 1 || job.Database["DB_NAME"] != "blog" {
		t.Errorf("the installer gets more than the database access: %v", job.Database)
	}
	secure := good()
	secure.Certificate = "blog"
	if job, _ := wordPressJob(secure, ops.SiteWordpressIn{}); job.URL != "https://blog.test" {
		t.Errorf("with a certificate: %s", job.URL)
	}
	for name, change := range map[string]func(*ops.Site){
		"static":      func(s *ops.Site) { s.Kind = "static" },
		"git":         func(s *ops.Site) { s.Docroot = "current/public" },
		"no database": func(s *ops.Site) { s.Env = nil },
		"worker": func(s *ops.Site) {
			s.PHP = ops.PHPSettings{Runtime: "frankenphp", WorkerScript: "index.php", Workers: 2}
		},
		"only wildcard": func(s *ops.Site) { s.Domains = s.Domains[:1] },
	} {
		site := good()
		change(&site)
		if _, err := wordPressJob(site, ops.SiteWordpressIn{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
