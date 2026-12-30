package api

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func TestWildcardsBelongToOneSite(t *testing.T) {
	a := newTestAPI(t)
	ctx := t.Context()
	other := `{"kind":"static","domains":["vapp.test"],"redirect_domains":["*.old.test"]}`
	if _, err := a.Store.CreateSite(ctx, db.CreateSiteParams{Name: "secretname", Config: other}); err != nil {
		t.Fatal(err)
	}
	mine, err := a.Store.CreateSite(ctx, db.CreateSiteParams{Name: "mine", Config: `{"kind":"static","domains":["mine.test"]}`})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		domain, redirect string
		ok               bool
	}{
		{"*.vapp.test", "", false},
		{"mine.test", "*.vapp.test", false},
		{"shop.old.test", "", false},
		{"old.test", "", false},
		{"shop.vapp.test", "", true}, // no wildcard on either side
		{"*.mine.test", "mine.test", true},
	} {
		config := apigen.SiteConfig{Domains: []string{c.domain}}
		if c.redirect != "" {
			config.RedirectDomains = []string{c.redirect}
		}
		err := a.Store.Tx(ctx, func(q *db.Queries) error { return claimDomains(ctx, q, mine.ID, config) })
		if (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
		if err != nil && (!strings.Contains(err.Error(), "test overlaps") || strings.Contains(err.Error(), "secretname")) {
			t.Errorf("%+v: the message must name the domain and not the other site: %v", c, err)
		}
	}
}

func TestFormerNamesOfThePanel(t *testing.T) {
	a, _ := newSystemAPI(t)
	if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: "panel_former_names", Value: `["panel.test","cp.other.test"]`}); err != nil {
		t.Fatal(err)
	}
	site := func(name, domain string) map[string]any {
		return map[string]any{"name": name, "certificate": false, "config": map[string]any{"kind": "static", "domains": []string{domain}, "docroot": "public"}}
	}
	admin, owner := a.as(auth.RoleAdmin), a.as(auth.RoleOwner)
	for _, domain := range []string{"panel.test", "*.other.test"} {
		if got := admin.want(422, "invalid", "POST", "/sites", site("one", domain)); got["field"] != "domains" {
			t.Errorf("%s: %v", domain, got)
		}
	}
	owner.want(202, "", "POST", "/sites", site("one", "panel.test"))
	if left, _ := a.Store.Setting(t.Context(), "panel_former_names"); left != `["cp.other.test"]` {
		t.Errorf("an admin couldn't save this site any more: %s", left)
	}
}

func TestNamesBelowForeignDomains(t *testing.T) {
	a, _ := newSystemAPI(t)
	add := func(name, domain string) int64 {
		site, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: name, Config: `{"kind":"static","domains":["` + domain + `"],"docroot":"."}`})
		if err != nil {
			t.Fatal(err)
		}
		return site.ID
	}
	add("theirs", "www.vapp.test")
	add("api", "api.big.test")
	mine, old := add("mine", "mine.test"), add("old", "old.vapp.test")
	dev, admin := a.as(auth.RoleDeveloper, mine, old), a.as(auth.RoleAdmin)
	config := func(domain string) map[string]any {
		return map[string]any{"config": map[string]any{"kind": "static", "domains": []string{domain}, "docroot": "."}}
	}
	path := func(id int64) string { return fmt.Sprintf("/sites/%d", id) }
	dev.want(422, "invalid", "PUT", path(mine), config("login.vapp.test"))
	dev.want(422, "invalid", "PUT", path(mine), config("big.test")) // its cookies reach api.big.test
	dev.want(422, "invalid", "PUT", path(mine), config("co.uk"))
	dev.want(422, "invalid", "PUT", path(mine), config("*.co.uk"))
	dev.want(202, "", "PUT", path(mine), config("shop.mine.test"))
	dev.want(202, "", "PUT", path(old), config("old.vapp.test")) // was there before
	admin.want(202, "", "PUT", path(mine), config("login.vapp.test"))
}

func TestFrankenPHPSettings(t *testing.T) {
	a, agent := newSystemAPI(t)
	php, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "shop", Config: `{"kind":"php","domains":["shop.test"],"docroot":"public","php_version":"8.5"}`})
	if err != nil {
		t.Fatal(err)
	}
	hidden := a.site("hidden")
	path := fmt.Sprintf("/sites/%d", php.ID)
	body := func(settings map[string]any) map[string]any {
		all := map[string]any{"memory_mb": 256, "upload_mb": 64, "max_execution_s": 60, "max_children": 5, "display_errors": false}
		maps.Copy(all, settings)
		return map[string]any{"config": map[string]any{"kind": "php", "domains": []string{"shop.test"}, "docroot": "public", "php_version": "8.5", "php": all}}
	}
	dev := a.as(auth.RoleDeveloper, php.ID)
	for name, c := range map[string]struct {
		settings map[string]any
		field    string
	}{
		"unknown runtime":     {map[string]any{"runtime": "caddy"}, "php.runtime"},
		"worker with FPM":     {map[string]any{"worker_script": "index.php", "workers": 2}, "php.runtime"},
		"outside":             {map[string]any{"runtime": "frankenphp", "worker_script": "../secret.php", "workers": 2}, "php.worker_script"},
		"absolute":            {map[string]any{"runtime": "frankenphp", "worker_script": "/etc/x.php", "workers": 2}, "php.worker_script"},
		"placeholder":         {map[string]any{"runtime": "frankenphp", "worker_script": "{env.SECRET}.php", "workers": 2}, "php.worker_script"},
		"a second directive":  {map[string]any{"runtime": "frankenphp", "worker_script": "a.php\n}\nadmin on", "workers": 2}, "php.worker_script"},
		"no PHP file":         {map[string]any{"runtime": "frankenphp", "worker_script": ".env", "workers": 2}, "php.worker_script"},
		"no workers":          {map[string]any{"runtime": "frankenphp", "worker_script": "index.php"}, "php.workers"},
		"more than requests":  {map[string]any{"runtime": "frankenphp", "worker_script": "index.php", "workers": 6}, "php.workers"},
		"workers, but script": {map[string]any{"runtime": "frankenphp", "workers": 2}, "php.worker_script"},
	} {
		if got := dev.want(422, "invalid", "PUT", path, body(c.settings)); got["field"] != c.field {
			t.Errorf("%s: %v", name, got)
		}
	}
	dev.want(202, "", "PUT", path, body(map[string]any{"runtime": "frankenphp", "worker_script": "index.php", "workers": 2}))
	if err := features.Set(t.Context(), a.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
	setup := map[string]any{"title": "Blog", "admin_user": "dana", "admin_email": "dana@example.com", "admin_password": testPassword}
	dev.want(409, "conflict", "POST", path+"/wordpress", setup)
	dev.want(202, "", "PUT", path, body(nil))

	system := func(p *person) (any, any) {
		got := p.want(200, "", "GET", "/system", nil)
		return got["frankenphp"], got["sites_to_restart"]
	}
	if version, sites := system(dev); version != nil || len(sites.([]any)) != 0 {
		t.Errorf("without the component: %v %v", version, sites)
	}
	agent.set("system.info", map[string]any{"frankenphp": "8.5", "sites_to_restart": []string{php.Name, hidden.Name}})
	if version, sites := system(dev); version != "8.5" || !slices.Equal(sites.([]any), []any{"shop"}) {
		t.Errorf("the developer sees %v %v", version, sites)
	}
	if _, sites := system(a.as(auth.RoleAdmin)); len(sites.([]any)) != 2 {
		t.Errorf("the admin sees %v", sites)
	}
}
