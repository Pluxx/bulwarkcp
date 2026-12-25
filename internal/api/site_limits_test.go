package api

import (
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

func TestOnlyAdminsChangeLimits(t *testing.T) {
	a := newTestAPI(t)
	c := siteConfigInput("shop.test")
	c["limits"], c["redis_mb"] = map[string]any{"memory_mb": 256, "cpu_percent": 50, "tasks": 64}, 32
	site, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "shop", Config: toJSON(c)})
	if err != nil {
		t.Fatal(err)
	}
	dev, admin := a.as(auth.RoleDeveloper, site.ID), a.as(auth.RoleAdmin)
	put := func(p *person, status int, code, field string, value any) {
		t.Helper()
		next := siteConfigInput("shop.test")
		next["limits"], next["redis_mb"], next[field] = c["limits"], c["redis_mb"], value
		p.want(status, code, "PUT", sitePathOf(site, ""), map[string]any{"config": next})
	}
	put(dev, 202, "", "maintenance", true)
	for field, value := range map[string]any{
		"limits": map[string]any{"memory_mb": 262144, "cpu_percent": 50, "tasks": 64}, "redis_mb": 16384, "memcached_mb": 1,
	} {
		put(dev, 403, "forbidden", field, value)
	}
	put(dev, 403, "forbidden", "limits", map[string]any{"memory_mb": 0, "cpu_percent": 0, "tasks": 0}) // would mean the defaults
	put(admin, 202, "", "limits", map[string]any{"memory_mb": 1024, "cpu_percent": 100, "tasks": 128})

	// An admin's agent, also one whose change was approved, doesn't count as the admin.
	agent := &auth.Principal{User: admin.user, Token: &db.ApiToken{AgentID: ptr(int64(1))}}
	ctx := toolCaller{who: agent, base: &request{}}.as(t.Context())
	next := siteconf.Default()
	next.RedisMb = 1
	if err := checkLimits(ctx, db.Site{Config: "{}"}, next); err == nil {
		t.Error("an agent raised a limit")
	}
	if err := checkLimits(ctx, db.Site{Config: "{}"}, apigen.SiteConfig{Limits: siteconf.Default().Limits}); err != nil {
		t.Error(err)
	}
}
