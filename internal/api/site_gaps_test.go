package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func TestRefusedConfigNamesItsField(t *testing.T) {
	a := newTestAPI(t)
	p := a.as(auth.RoleAdmin)
	for field, change := range map[string]func(map[string]any){
		"snippet":          func(c map[string]any) { c["snippet"] = "proxy_pass http://127.0.0.1;" },
		"docroot":          func(c map[string]any) { c["docroot"] = "../x" },
		"php_version":      func(c map[string]any) { c["kind"] = "php" },
		"command":          func(c map[string]any) { c["kind"] = "app" },
		"port":             func(c map[string]any) { c["kind"] = "proxy" },
		"deny_ips":         func(c map[string]any) { c["deny_ips"] = []string{"nowhere"} },
		"limits.memory_mb": func(c map[string]any) { c["limits"].(map[string]any)["memory_mb"] = 1 },
		"redirects.1.to": func(c map[string]any) {
			c["redirects"] = []map[string]any{{"from": "/a", "to": "/b", "code": 301}, {"from": "/c", "to": "nowhere", "code": 301}}
		},
	} {
		c := siteConfig()
		change(c)
		got := p.want(422, "invalid", "POST", "/sites", map[string]any{"name": "s", "config": c, "certificate": false})
		if got["field"] != field {
			t.Errorf("%s: got field %v (%v)", field, got["field"], got["message"])
		}
	}
}

func TestUploadKeepsExistingFiles(t *testing.T) {
	a := newTestAPI(t)
	agent := withAgent(t, a)
	site := a.site("shop")
	p := a.as(auth.RoleDeveloper, site.ID)
	put := func(query, body string) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodPut, "http://localhost/api"+sitePathOf(site, "/files/raw?path=a.txt&"+query), bytes.NewReader([]byte(body)))
		r.AddCookie(p.cookie)
		r.Header.Set("X-CSRF-Token", p.csrf)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w.Code
	}
	for _, c := range []struct {
		query, body string
		status      int
		file        string
	}{
		{"offset=0&final=false", "old", 204, "old"},
		{"offset=3&final=true", "er", 204, "older"}, // resuming needs no flag
		{"offset=0&final=true", "new", 409, "older"},
		{"offset=0&final=true&overwrite=false", "new", 409, "older"},
		{"offset=0&final=true&overwrite=true", "new", 204, "new"},
	} {
		if got := put(c.query, c.body); got != c.status || string(agent.file) != c.file {
			t.Errorf("%s: %d %q, want %d %q", c.query, got, agent.file, c.status, c.file)
		}
	}
}

func TestRemoveGitDeploy(t *testing.T) {
	a := newTestAPI(t)
	agent := withAgent(t, a)
	site, other := a.site("shop"), a.site("other")
	p := a.as(auth.RoleDeveloper, site.ID)
	p.want(404, "not_found", "DELETE", sitePathOf(site, "/git"), nil)
	input := map[string]any{"repository": "https://github.com/a/b", "ref": "main", "build": []string{}, "shared": []string{}, "keep": 3}
	got := p.want(200, "", "PUT", sitePathOf(site, "/git"), input)
	steps := got["available_steps"].([]any)
	if len(steps) != len(validate.BuildSteps) || !slices.Contains(steps, any("composer-install")) {
		t.Fatalf("steps: %v", steps)
	}
	a.as(auth.RoleViewer, site.ID).want(403, "forbidden", "DELETE", sitePathOf(site, "/git"), nil)
	p.want(404, "not_found", "DELETE", sitePathOf(other, "/git"), nil)
	agent.ops = nil
	p.want(204, "", "DELETE", sitePathOf(site, "/git"), nil)
	if !slices.Equal(agent.ops, []string{"site.deploy_key_delete"}) {
		t.Fatalf("only the key may go: %v", agent.ops)
	}
	p.want(409, "conflict", "POST", sitePathOf(site, "/git/deploy"), nil)
	p.want(409, "conflict", "POST", sitePathOf(site, "/git/secret"), nil)
}

func TestEnvBatch(t *testing.T) {
	a := newTestAPI(t)
	site, other := a.site("shop"), a.site("other")
	p := a.as(auth.RoleDeveloper, site.ID)
	batch := func(pairs ...string) map[string]any {
		vars := []map[string]string{}
		for i := 0; i+1 < len(pairs); i += 2 {
			vars = append(vars, map[string]string{"name": pairs[i], "value": pairs[i+1]})
		}
		return map[string]any{"variables": vars}
	}
	path := sitePathOf(site, "/env/batch")
	p.want(404, "not_found", "PUT", sitePathOf(other, "/env/batch"), batch("A", "1"))
	a.as(auth.RoleViewer, site.ID).want(403, "forbidden", "PUT", path, batch("A", "1"))
	for _, bad := range []map[string]any{batch(), batch("A", "1", "1B", "2"), batch("A", "1", "B", "x\ny"), batch("A", "1", "A", "2")} {
		p.want(422, "invalid", "PUT", path, bad)
	}
	if rows, err := a.Store.ListEnv(t.Context(), site.ID); err != nil || len(rows) != 0 {
		t.Fatalf("stored despite errors: %v %v", rows, err)
	}
	p.want(202, "", "PUT", path, batch("A", "s3cret", "B", "s3cret"))
	rows, err := a.Store.ListEnv(t.Context(), site.ID)
	if err != nil || len(rows) != 2 || queued(t, a, "site.apply") != 1 {
		t.Fatalf("%d variables, %d jobs, %v", len(rows), queued(t, a, "site.apply"), err)
	}
	var plain int
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM audit WHERE detail LIKE '%s3cret%'").Scan(&plain); err != nil || plain != 0 {
		t.Fatalf("secret in the audit log: %d %v", plain, err)
	}
}

func TestViewerSeesBackupStateOnly(t *testing.T) {
	a := newTestAPI(t)
	site, other := a.site("shop"), a.site("other")
	p := a.as(auth.RoleViewer, site.ID)
	state := func(want string, at float64) {
		t.Helper()
		got := p.want(200, "", "GET", sitePathOf(site, "/backup-status"), nil)
		if got["state"] != want || got["last_ok_at"] != at || len(got) != 2 {
			t.Fatalf("got %v, want %s %v", got, want, at)
		}
	}
	p.want(404, "not_found", "GET", sitePathOf(other, "/backup-status"), nil)
	state("none", 0)
	target, err := a.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{Name: "box", Repository: "s3:https://s3.test/b", PasswordEnc: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	plan := func(enabled int64) {
		t.Helper()
		if err := a.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: site.ID, TargetID: target, Format: "snapshots", Enabled: enabled}); err != nil {
			t.Fatal(err)
		}
	}
	plan(0)
	state("off", 0)
	plan(1)
	state("never", 0)
	if err := a.Store.SetBackupOk(t.Context(), db.SetBackupOkParams{LastOkAt: 100, SiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	state("ok", 100)
	if err := a.Store.SetBackupStarted(t.Context(), db.SetBackupStartedParams{LastRunAt: 200, SiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	state("failed", 100)
	if _, err := a.Store.DB.ExecContext(t.Context(), "INSERT INTO jobs (kind, title, args_enc, state, actor, site_id, created_at) VALUES ('backup.run', 't', x'00', 'queued', 'x', ?, 0)", site.ID); err != nil {
		t.Fatal(err)
	}
	state("running", 100)
}

// siteConfig is a static site; tests change one part of it.
func siteConfig() map[string]any {
	return map[string]any{
		"kind": "static", "domains": []string{"a.test"}, "redirect_domains": []string{}, "docroot": "public", "php_version": "", "front_controller": false,
		"command": []string{}, "port": 0, "https_redirect": false, "hsts": false, "maintenance": false, "lock_code": false, "writable_paths": []string{},
		"allow_ips": []string{}, "deny_ips": []string{}, "rate_limit_rps": 0, "hotlink_protection": false, "redirects": []any{}, "snippet": "", "memcached_mb": 0, "redis_mb": 0,
		"basic_auth_users": []string{}, "php": map[string]any{"memory_mb": 256, "upload_mb": 64, "max_execution_s": 60, "max_children": 5, "display_errors": false},
		"limits": map[string]any{"memory_mb": 512, "cpu_percent": 100, "tasks": 128},
	}
}

func TestOnlyAdminsChooseProxyTargets(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("mine")
	path := sitePathOf(site, "")
	proxy := func(port int) map[string]any {
		c := siteConfig()
		c["kind"], c["port"], c["domains"] = "proxy", port, []string{"mine.test"}
		return map[string]any{"config": c}
	}
	dev, admin := a.as(auth.RoleDeveloper, site.ID), a.as(auth.RoleAdmin)
	dev.want(403, "forbidden", "PUT", path, proxy(3000))
	admin.want(202, "", "PUT", path, proxy(3000))
	dev.want(403, "forbidden", "PUT", path, proxy(3001))
	dev.want(202, "", "PUT", path, proxy(3000)) // other settings stay open to developers
}
