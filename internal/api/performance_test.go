package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/siteconf"
)

func (a *testAPI) config(id int64) apigen.SiteConfig {
	a.t.Helper()
	site, err := a.Store.GetSite(a.t.Context(), id)
	if err != nil {
		a.t.Fatal(err)
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		a.t.Fatal(err)
	}
	return c
}

func TestPerformanceOptions(t *testing.T) {
	a, agent := newStackAPI(t)
	site, static := a.phpSite("shop", "8.3", ""), a.site("plain")
	p := a.as(auth.RoleDeveloper, site.ID, static.ID)
	path := fmt.Sprintf("/sites/%d", site.ID)
	put := func(status int, field string, change func(*apigen.SiteConfig)) {
		t.Helper()
		c := a.config(site.ID)
		change(&c)
		if out := p.want(status, "", "PUT", path, map[string]any{"config": c}); field != "" && !strings.Contains(fmt.Sprint(out), field) {
			t.Errorf("want an error for %s: %v", field, out)
		}
	}
	cache := func(seconds, mb int, exclude ...string) *apigen.PageCache {
		return &apigen.PageCache{Enabled: true, Seconds: seconds, DiskMb: mb, Exclude: append([]string{}, exclude...)}
	}
	p.want(http.StatusConflict, "conflict", "POST", path+"/page-cache/clear", nil)

	put(422, "page_cache.seconds", func(c *apigen.SiteConfig) { c.PageCache = cache(0, 100) })
	put(422, "page_cache.seconds", func(c *apigen.SiteConfig) { c.PageCache = cache(86401, 100) })
	put(422, "page_cache.disk_mb", func(c *apigen.SiteConfig) { c.PageCache = cache(60, 1) })
	put(422, "page_cache.exclude", func(c *apigen.SiteConfig) { c.PageCache = cache(60, 100, "/a\"; }") })
	put(422, "page_cache", func(c *apigen.SiteConfig) { c.Kind, c.PageCache = "static", cache(60, 100) })
	put(422, "performance", func(c *apigen.SiteConfig) { c.Kind, c.Performance = "static", new(apigen.Fast) })

	put(202, "", func(c *apigen.SiteConfig) {
		c.Performance, c.PageCache = new(apigen.Fast), cache(60, 100, "/shop")
	})
	if got := p.want(200, "", "GET", path, nil)["page_cache_state"]; got != "on" {
		t.Errorf("state %v", got)
	}
	p.want(204, "", "POST", path+"/page-cache/clear", nil)
	if got := agent.inputs("site.page_cache_clear"); len(got) != 1 || !strings.Contains(got[0], "shop") {
		t.Errorf("the agent was asked %v", got)
	}
	put(202, "", func(c *apigen.SiteConfig) { c.AllowIps = []string{"10.0.0.0/8"} })
	if got := p.want(200, "", "GET", path, nil)["page_cache_state"]; got != "ip_list" {
		t.Errorf("state %v", got)
	}

	a.as(auth.RoleViewer, site.ID).want(http.StatusForbidden, "forbidden", "POST", path+"/page-cache/clear", nil)
}

func TestPageCacheOfForeignSite(t *testing.T) {
	a, agent := newStackAPI(t)
	own, foreign := a.phpSite("own", "8.3", `,"page_cache":{"enabled":true,"seconds":60,"disk_mb":50,"exclude":[]}`), a.phpSite("foreign", "8.3", "")
	p := a.as(auth.RoleCustomer, own.ID)
	p.want(204, "", "POST", fmt.Sprintf("/sites/%d/page-cache/clear", own.ID), nil)
	p.want(404, "not_found", "POST", fmt.Sprintf("/sites/%d/page-cache/clear", foreign.ID), nil)
	if n := len(agent.inputs("site.page_cache_clear")); n != 1 {
		t.Errorf("%d calls", n)
	}

}

func TestPageCachesCountTowardsStorage(t *testing.T) {
	a, _ := newStackAPI(t)
	const cache = `,"page_cache":{"enabled":%t,"seconds":60,"disk_mb":%d,"exclude":[]}`
	first, second := a.phpSite("first", "8.3", fmt.Sprintf(cache, true, 30)), a.phpSite("second", "8.3", fmt.Sprintf(cache, false, 90))
	p := a.as(auth.RoleCustomer, first.ID, second.ID) // the account has 100 MB
	a.exec("UPDATE sites SET disk_bytes = ? WHERE id = ?", 20<<20, first.ID)
	set := func(status int, id int64, enabled bool, mb int) {
		t.Helper()
		c, code := a.config(id), ""
		c.PageCache.Enabled, c.PageCache.DiskMb = enabled, mb
		if status == 403 {
			code = "customer_limit"
		}
		p.want(status, code, "PUT", fmt.Sprintf("/sites/%d", id), map[string]any{"config": c})
	}
	set(403, first.ID, true, 81) // 20 MB of files
	set(403, second.ID, true, 51)
	set(202, second.ID, true, 50)
	set(403, first.ID, true, 31)
	set(202, first.ID, true, 29) // less always fits
	set(202, second.ID, false, 90)
	set(202, first.ID, true, 80)
}

func TestNewSiteWithPageCacheNeedsStorage(t *testing.T) {
	a, _ := newStackAPI(t)
	create := func(mb int) map[string]any {
		return customerSite("third", func(c *apigen.SiteConfig) {
			c.Kind, c.PhpVersion, c.PageCache = "php", "8.3", &apigen.PageCache{Enabled: true, Seconds: 60, DiskMb: mb, Exclude: []string{}}
		})
	}
	p := a.as(auth.RoleCustomer, a.site("own").ID)
	p.want(403, "customer_limit", "POST", "/sites", create(101))
	p.want(202, "", "POST", "/sites", create(100))
}

func TestDatabaseMemory(t *testing.T) {
	a, agent := newStackAPI(t)
	p := a.as(auth.RoleAdmin)
	small := map[string]string{"engine": "mariadb", "profile": "small"}
	p.want(403, "feature_off", "GET", "/database-memory", nil)
	if err := features.Set(t.Context(), a.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
	out := p.want(200, "", "GET", "/database-memory", nil)
	if servers := fmt.Sprint(out["servers"]); !strings.Contains(servers, "mariadb") || strings.Contains(servers, "postgresql") || !strings.Contains(servers, "profile:small") {
		t.Errorf("servers: %s", servers)
	}
	p.want(409, "conflict", "PUT", "/database-memory", map[string]string{"engine": "postgresql", "profile": "small"})
	p.want(422, "", "PUT", "/database-memory", map[string]string{"engine": "mariadb", "profile": "huge"})
	p.want(422, "", "PUT", "/database-memory", map[string]string{"engine": "mysql", "profile": "small"})
	p.want(202, "", "PUT", "/database-memory", small)
	a.work()
	if got := agent.inputs("db.memory"); len(got) != 1 {
		t.Errorf("the agent was asked %v", got)
	}
	if n := a.countRows("SELECT count(*) FROM settings WHERE key = 'db_memory_mariadb' AND value = 'small'"); n != 1 {
		t.Error("the profile was not stored")
	}
	a.as(auth.RoleDeveloper).want(403, "forbidden", "PUT", "/database-memory", small)
}

func TestSuggestedLimits(t *testing.T) {
	for _, c := range []struct{ mb, cores, memory, cpu, children int }{{900, 1, 256, 100, 4}, {16000, 8, 1984, 400, 31}, {256000, 64, 2048, 3200, 32}} {
		want := apigen.SuggestedLimits{MemoryMb: c.memory, CPUPercent: c.cpu, MaxChildren: c.children}
		if got := suggestedLimits(c.mb, c.cores); got != want {
			t.Errorf("%d MB, %d cores: %+v, want %+v", c.mb, c.cores, got, want)
		}
	}
}
