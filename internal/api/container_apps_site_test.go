package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// everyRole calls check with somebody of each role who may see the site.
func (a *testAPI) everyRole(admin *person, site int64, check func(role auth.Role, p *person, admins bool)) {
	a.t.Helper()
	check(auth.RoleAdmin, admin, true)
	for _, role := range []auth.Role{auth.RoleOwner, auth.RoleDeveloper, auth.RoleCustomer, auth.RoleViewer} {
		check(role, a.as(role, site), role == auth.RoleOwner)
	}
}

// Rule 1: everybody who sees the site learns that it belongs to an app.
func TestSitesSayThatTheyHaveAnApp(t *testing.T) {
	a, _ := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	plain := a.site("plain")
	id, _ := a.newApp(admin, newAppBody("shop", nil))
	a.everyRole(admin, id, func(role auth.Role, p *person, admins bool) {
		if p.want(200, "", "GET", "/sites/"+itoa(int(id)), nil)["container_app"] != true {
			t.Errorf("%s: the site has no app", role)
		}
		if list := p.do("GET", "/sites", nil).Body.String(); strings.Count(list, `"container_app":true`) != 1 {
			t.Errorf("%s: %s", role, list)
		}
	})
	if _, has := admin.want(200, "", "GET", sitePathOf(plain, ""), nil)["container_app"]; has {
		t.Error("a plain site has an app")
	}
}

// Rules 2 and 3: the repository of an app is that of its site, and only administrators change it.
func TestGitOfAnApp(t *testing.T) {
	a, agent := newStackAPI(t)
	agent.answer("site.deploy_key", map[string]any{"public_key": "ssh-ed25519 AAAA"})
	admin := a.as(auth.RoleAdmin)
	id, _ := a.newApp(admin, gitApp("shop"))
	a.hasRun(id)
	image, _ := a.newApp(admin, newAppBody("image", nil))
	git := func(change ...any) map[string]any {
		body := map[string]any{"repository": "https://example.com/me/shop.git", "ref": "next", "build": []string{}, "shared": []string{}, "keep": 5}
		for i := 0; i < len(change); i += 2 {
			body[change[i].(string)] = change[i+1]
		}
		return body
	}
	path, other := "/sites/"+itoa(int(id))+"/git", "/sites/"+itoa(int(image))+"/git"
	var developer *person
	a.everyRole(admin, id, func(role auth.Role, p *person, admins bool) {
		if role == auth.RoleViewer {
			p.want(403, "", "GET", path, nil)
			return
		}
		if role == auth.RoleDeveloper {
			developer = p
		}
		out := p.want(200, "", "GET", path, nil)
		if out["ref"] == "" || (out["repository"] != "") != admins || (out["deploy_key"] != "") != admins || (out["webhook_url"] != "") != admins {
			t.Errorf("%s: %v", role, out)
		}
		status, code := 200, ""
		if !admins {
			status, code = 403, "forbidden"
		}
		p.want(status, code, "PUT", path, git())
		p.want(status, code, "POST", path+"/secret", nil)
		p.want(409, "container_app", "POST", path+"/deploy", nil)
		p.want(409, "container_app", "POST", path+"/rollback", map[string]any{"release": "20260101120000"})
		if !admins {
			p.want(403, "forbidden", "DELETE", path, nil)
			return
		}
		p.want(409, "container_app", "DELETE", path, nil)
		p.want(409, "container_app", "GET", other, nil)
		p.want(409, "container_app", "PUT", other, git())
		p.want(409, "container_app", "POST", other+"/secret", nil)
	})
	for field, value := range map[string]any{
		"build": []string{"npm-build"}, "shared": []string{"uploads"}, "check_path": "/en", "previews": map[string]any{"enabled": true, "domain": "p.test", "keep_days": 14, "max": 5, "databases": false}, "repository": "ext::sh -c id", "ref": "--help",
	} {
		if out := admin.want(422, "invalid", "PUT", path, git(field, value)); out["field"] != field {
			t.Errorf("%s: %v", field, out)
		}
	}
	// An app that runs an image now can get its repository ready to go back to it.
	a.exec("UPDATE apps SET config = replace(config, '\"source\":\"git\"', '\"source\":\"image\"') WHERE site_id = ?", id)
	a.dropJobs()
	developer.want(403, "forbidden", "PUT", path, git("ref", "evil"))
	admin.want(200, "", "PUT", path, git("ref", "back"))
	admin.want(409, "container_app", "GET", path, nil)
	admin.want(409, "container_app", "POST", path+"/secret", nil)
	a.exec("UPDATE sites SET state = 'trashed' WHERE id = ?", id)
	admin.want(404, "not_found", "PUT", path, git())
	a.exec("UPDATE sites SET state = 'active' WHERE id = ?", id)
	admin.want(200, "", "PUT", path, git())
	if n := a.number("SELECT count(*) FROM jobs WHERE state = 'queued'"); n != 0 {
		t.Error(n, "jobs were made")
	}
	d, err := a.Store.GetGitDeploy(t.Context(), id)
	if err != nil || d.Repository != "https://example.com/me/shop.git" || d.Ref != "next" || a.number("SELECT count(*) FROM jobs WHERE kind LIKE 'site.%' AND state = 'queued'") != 0 {
		t.Errorf("%+v %v", d, err)
	}
	if w := admin.do("POST", "/sites/"+itoa(int(id))+"/previews", map[string]any{"branch": "fix"}); w.Code != http.StatusConflict {
		t.Errorf("a preview of an app: %d %s", w.Code, w.Body)
	}
}

// Rule 4: whatever would leave the app and its site different from each other goes through the app.
func TestAppsAreChangedOnTheirPage(t *testing.T) {
	a, agent := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	id, _ := a.newApp(admin, newAppBody("shop", nil))
	a.hasRun(id)
	stack := "/stacks/" + itoa(int(a.app(id).StackID))
	admin.want(200, "", "PUT", stack+"/backup-plan", stackPlan(a.target("disk", "local:main")))
	path := "/sites/" + itoa(int(id))
	calls := len(agent.inputs("site.trash")) + len(agent.inputs("stack.delete"))
	config := func(change func(*apigen.SiteConfig)) map[string]any {
		site, err := a.Store.GetSite(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		c, err := siteconf.Parse(site)
		if err != nil {
			t.Fatal(err)
		}
		change(&c)
		return map[string]any{"config": c}
	}
	refused := []struct {
		method, path string
		body         any
	}{
		{"DELETE", path, nil}, {"POST", path + "/purge", nil}, {"POST", path + "/clone", map[string]any{"name": "copy", "domain": "copy.test", "staging": false, "databases": false}},
		{"PUT", path, config(func(c *apigen.SiteConfig) { c.Kind = "static" })}, {"PUT", path, config(func(c *apigen.SiteConfig) { c.Port++ })},
		{"PUT", path, config(func(c *apigen.SiteConfig) { c.UploadMb = new(1) })}, {"PUT", path, config(func(c *apigen.SiteConfig) { c.Streaming = new(false) })},
		{"PUT", stack, customStack("shop", testCompose)}, {"DELETE", stack, nil}, {"POST", stack + "/images/update", nil}, {"POST", stack + "/images", nil}, {"POST", stack + "/secrets", nil},
		{"POST", stack + "/action", map[string]any{"action": "start"}}, {"POST", stack + "/action", map[string]any{"action": "stop"}}, {"POST", stack + "/action", map[string]any{"action": "update"}},
		{"POST", stack + "/console", map[string]any{"service": "database", "command": "psql"}}, {"POST", stack + "/backups/restore", map[string]any{"snapshot": strings.Repeat("a", 64), "settings": true}},
	}
	a.everyRole(admin, id, func(role auth.Role, p *person, admins bool) {
		for _, r := range refused {
			w := p.do(r.method, r.path, r.body)
			if admins && (w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "container_app")) {
				t.Errorf("%s: %s %s: %d %s", role, r.method, r.path, w.Code, w.Body)
			}
			if w.Code < 400 {
				t.Errorf("%s: %s %s was accepted", role, r.method, r.path)
			}
		}
	})
	if n := a.number("SELECT count(*) FROM jobs WHERE state = 'queued'"); n != 0 || len(agent.inputs("site.trash"))+len(agent.inputs("stack.delete")) != calls {
		t.Error(n, "jobs were made")
	}
	// Domains and access stay on the page of the site. What the request doesn't know about stays, too.
	admin.want(202, "", "PUT", path, config(func(c *apigen.SiteConfig) {
		c.Domains, c.UploadMb, c.Streaming = append(c.Domains, "www.shop.test"), nil, nil
	}))
	if site, _ := a.Store.GetSite(t.Context(), id); !strings.Contains(site.Config, `"upload_mb":300`) || !strings.Contains(site.Config, "www.shop.test") {
		t.Error(site.Config)
	}
	a.dropJobs()
	admin.want(202, "", "POST", stack+"/backups", nil)
	if job, _ := a.Store.GetJob(t.Context(), int64(a.number("SELECT max(id) FROM jobs"))); job.LockKey != jobs.SiteLock(id) {
		t.Errorf("a backup of the stack has the lock %q", job.LockKey)
	}
	a.dropJobs()
	restore := func(status int, code string) map[string]any {
		return admin.want(status, code, "POST", stack+"/backups/restore", map[string]any{"snapshot": strings.Repeat("a", 64), "settings": false})
	}
	restore(202, "")
	a.dropJobs()
	a.exec("UPDATE sites SET state = 'suspended'")
	restore(202, "") // the app starts with its site
	a.dropJobs()
	a.exec("UPDATE apps SET config = json_set(config, '$.commands.restore', json('[\"/app\",\"load\"]'))")
	if out := restore(409, "suspended"); out["message"] != "The site of this app is offline, but the app has a command that must run after a restore. Bring the site back online first." {
		t.Error(out)
	}
	a.exec("UPDATE sites SET state = 'active'")
	restore(202, "")
}

func TestPushToAnApp(t *testing.T) {
	a, agent := newStackAPI(t)
	agent.answer("site.deploy_key", map[string]any{"public_key": "ssh-ed25519 AAAA"})
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, gitApp("shop"))
	site, _ := a.Store.GetSite(t.Context(), id)
	secret := admin.want(200, "", "POST", sitePathOf(site, "/git/secret"), nil)["secret"].(string)
	updates := func() (kinds []string) {
		rows, err := a.Store.OpenJobsOfSite(t.Context(), &id)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			kinds = append(kinds, row.Kind+" by "+row.Actor)
		}
		return kinds
	}
	push := func(branch string, status int) {
		t.Helper()
		if code := a.push(site, secret, branchPush(branch)); code != status {
			t.Errorf("a push to %s: %d", branch, code)
		}
	}
	push("fix", 204)
	if got := updates(); len(got) != 0 {
		t.Error(got)
	}
	for range 2 { // the first release, and once
		push("main", 204)
	}
	if got := updates(); !slices.Equal(got, []string{"app.update by webhook"}) {
		t.Error(got)
	}
	if code := a.push(site, "wrong", branchPush("main")); code != http.StatusUnauthorized {
		t.Error("a push without the secret:", code)
	}
	a.dropJobs()
	a.hasRun(id)
	a.exec("UPDATE stacks SET state = 'stopped'")
	push("main", 409)
	a.exec("UPDATE stacks SET state = 'active'")
	a.exec("UPDATE sites SET state = 'suspended'")
	push("main", 409)
	a.exec("UPDATE sites SET state = 'active'")
	u := a.user(auth.RoleCustomer, id)
	a.exec("UPDATE sites SET disk_bytes = ?", int64(200)<<20)
	push("main", 403)
	customer := a.sessionOf(u)
	customer.want(403, "customer_limit", "POST", path+"/update", nil)
	a.exec("UPDATE sites SET disk_bytes = 0")
	a.exec("UPDATE apps SET config = replace(config, '\"source\":\"git\"', '\"source\":\"image\"')")
	admin.want(200, "", "PUT", sitePathOf(site, "/git"), map[string]any{"repository": "git@example.com:me/shop.git", "ref": "next", "build": []string{}, "shared": []string{}, "keep": 5})
	push("next", 204)
	push("main", 204)
	if got := updates(); len(got) != 0 {
		t.Error(got)
	}
}

// Whoever recorded a push could send it again and again, and each update may stop the app for a while.
func TestRepeatedPush(t *testing.T) {
	a, agent := newStackAPI(t)
	agent.answer("site.deploy_key", map[string]any{"public_key": "ssh-ed25519 AAAA"})
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, gitApp("shop"))
	a.hasRun(id)
	site, _ := a.Store.GetSite(t.Context(), id)
	secret := admin.want(200, "", "POST", sitePathOf(site, "/git/secret"), nil)["secret"].(string)
	const live, next = "c0ffee0123456789", "da15"
	push := func(name, commit string, jobsAfter int) {
		t.Helper()
		if code := a.push(site, secret, `{"ref":"refs/heads/main","after":"`+commit+`"}`); code != http.StatusNoContent {
			t.Fatal(name, code)
		}
		if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'app.update' AND state IN ('queued', 'running')"); n != jobsAfter {
			t.Errorf("%s: %d updates, want %d", name, n, jobsAfter)
		}
	}
	running := func() { a.exec("UPDATE jobs SET state = 'running' WHERE kind = 'app.update' AND state = 'queued'") }
	push("live already", live, 0)
	push("a new one", next, 1)
	push("it waits already", next, 1)
	running()
	push("it runs already", next, 1)
	push("back to the one before", live, 2)
	a.exec("UPDATE jobs SET state = 'done'")
	admin.want(202, "", "POST", path+"/update", nil) // by hand, so only its release knows the commit
	running()
	push("nobody knows what is built", next, 2)
	a.dropJobs()
	a.exec("INSERT INTO app_releases (site_id, number, image_number, state, commit_id, config, created_at) VALUES (?, 3, 3, 'working', ?, '{}', 1)", id, next)
	push("it was built just now", next, 1)
	a.exec("UPDATE jobs SET state = 'failed'")
	a.exec("UPDATE app_releases SET state = 'failed' WHERE number = 3")
	push("the last update failed", live, 1)
	a.dropJobs()
	a.exec("DELETE FROM app_releases WHERE number = 3")
	a.exec("UPDATE stacks SET state = 'failed'")
	push("the app failed", live, 1)
}

func TestComposeFileOfAnApp(t *testing.T) {
	a, _ := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	id, _ := a.newApp(admin, newAppBody("shop", nil))
	path := "/stacks/" + itoa(int(a.app(id).StackID))
	if out := admin.want(200, "", "GET", path, nil); !strings.Contains(out["compose"].(string), "serve") {
		t.Errorf("%v", out)
	}
	bot, err := a.Auth.PrincipalFor(t.Context(), admin.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	bot.Token = &db.ApiToken{AgentID: new(int64(1))}
	ctx := context.WithValue(t.Context(), ctxKey{}, &request{who: bot, detail: map[string]any{}})
	shown, err := a.GetStack(ctx, apigen.GetStackRequestObject{ID: a.app(id).StackID})
	if out, ok := shown.(apigen.GetStack200JSONResponse); err != nil || !ok || out.Compose != nil || out.Env != nil {
		t.Errorf("an agent sees the commands: %+v %v", shown, err)
	}
}

func (a *testAPI) sessionOf(u db.User) *person {
	a.t.Helper()
	token, session, err := a.Auth.StartSession(a.t.Context(), u, auth.StateFull, auth.Client{IP: "127.0.0.1"}, nil)
	if err != nil {
		a.t.Fatal(err)
	}
	return &person{api: a, user: u, cookie: auth.Cookie(token, false), csrf: session.Csrf}
}
