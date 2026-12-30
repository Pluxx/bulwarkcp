package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const (
	appToken    = "token-that-nobody-sees"
	appPassword = "password-of-the-registry"
)

func appSettings(change func(config map[string]any)) map[string]any {
	c := map[string]any{
		"source": "image", "image": "ghcr.io/me/shop:1.4", "registry_user": "robot", "folder": "", "dockerfile": "", "package": "", "port": 8080, "health_path": "/health",
		"commands": map[string]any{"start": []string{"serve"}, "migrate": []string{}, "backup": []string{}, "restore": []string{}}, "volumes": []any{map[string]any{"name": "files", "path": "/data"}},
		"limits": map[string]any{"memory_mb": 512, "cpu_percent": 100, "tasks": 500}, "build": map[string]any{"minutes": 10, "memory_mb": 1024},
		"database": true, "read_only": true, "upload_mb": 300, "streaming": true,
	}
	if change != nil {
		change(c)
	}
	return map[string]any{"config": c, "env": []any{map[string]any{"name": "TOKEN", "value": appToken}}, "registry_password": appPassword}
}

func newAppBody(name string, change func(config map[string]any), more ...any) map[string]any {
	body := appSettings(change)
	maps.Copy(body, map[string]any{"name": name, "domains": []string{name + ".test"}, "certificate": false, "start": false})
	for i := 0; i < len(more); i += 2 {
		body[more[i].(string)] = more[i+1]
	}
	return body
}

// rawBody is a body as text, and none at all for "".
func rawBody(text string) any {
	if text == "" {
		return nil
	}
	return json.RawMessage(text)
}

func fromGit(c map[string]any) {
	c["source"], c["image"], c["registry_user"] = "git", "", ""
}

func gitApp(name string) map[string]any {
	body := newAppBody(name, fromGit, "repository", "git@example.com:me/shop.git", "ref", "main")
	delete(body, "registry_password")
	return body
}

func (a *testAPI) app(id int64) db.App {
	a.t.Helper()
	app, err := a.Store.GetApp(a.t.Context(), id)
	if err != nil {
		a.t.Fatal(err)
	}
	return app
}

// newApp creates an app without a release.
func (a *testAPI) newApp(p *person, body map[string]any) (id int64, path string) {
	a.t.Helper()
	id = int64(p.want(202, "", "POST", "/container-apps", body)["site_id"].(float64))
	a.work()
	return id, "/sites/" + itoa(int(id)) + "/container-app"
}

// hasRun gives an app a release that is live, and one from before with a copy of its database.
func (a *testAPI) hasRun(id int64) {
	a.t.Helper()
	app := a.app(id)
	for i, state := range []string{"ready", "live"} {
		a.exec("INSERT INTO app_releases (site_id, number, image_number, state, image, commit_id, config, env_enc, dump_size, actor, created_at) VALUES (?, ?, 1, ?, 'ghcr.io/me/shop:1.4', 'c0ffee0123456789', ?, ?, ?, 'admin@example.com', 1)",
			id, i+1, state, app.Config, app.EnvEnc, 1-i)
	}
	a.exec("UPDATE apps SET release = 2, next_release = 3, database_ready = 1 WHERE site_id = ?", id)
	a.exec("UPDATE stacks SET state = 'active' WHERE id = ?", app.StackID)
	a.exec("UPDATE sites SET state = 'active' WHERE id = ?", id)
}

func (a *testAPI) dropJobs() { a.exec("UPDATE jobs SET state = 'done' WHERE state = 'queued'") }

// lastArgs opens what the newest job was asked for.
func (a *testAPI) lastJob() (db.Job, jobs.AppReleaseArgs) {
	a.t.Helper()
	var id int64
	if err := a.Store.DB.QueryRowContext(a.t.Context(), "SELECT max(id) FROM jobs").Scan(&id); err != nil {
		a.t.Fatal(err)
	}
	job, err := a.Store.GetJob(a.t.Context(), id)
	if err != nil {
		a.t.Fatal(err)
	}
	var args jobs.AppReleaseArgs
	if err := a.Box.OpenJSON("job", job.ArgsEnc, &args); err != nil {
		a.t.Fatal(err)
	}
	return job, args
}

func TestCreateAppAndRunIt(t *testing.T) {
	a, agent := newStackAPI(t)
	agent.answer("stack.fetch_image", ops.StackFetchImageOut{Digest: "sha256:" + strings.Repeat("d", 64), ImageID: "sha256:one", Size: 5})
	admin := a.as(auth.RoleAdmin)
	body := newAppBody("shop", func(c map[string]any) { c["database"] = false }, "start", true)
	out := admin.want(202, "", "POST", "/container-apps", body)
	id := int64(out["site_id"].(float64))
	site, _ := a.Store.GetSite(t.Context(), id)
	c, err := siteconf.Parse(site)
	if err != nil || c.Kind != "proxy" || c.Domains[0] != "shop.test" || *c.UploadMb != 300 || !*c.Streaming {
		t.Fatalf("%+v %v", c, err)
	}
	app := a.app(id)
	stack := a.stackRow(int(app.StackID))
	ports := jobs.StackPorts(stack.Ports)
	if stack.Name != "shop" || stack.Recipe != jobs.AppRecipe || len(ports) != 2 || ports[0].Port != c.Port || ports[1].Port == c.Port || ports[0].Open || ports[1].Open {
		t.Fatalf("%+v %+v", stack, ports)
	}
	for _, sealed := range [][]byte{app.EnvEnc, app.RegistryEnc, stack.EnvEnc, []byte(stack.Compose), []byte(app.Config)} {
		if strings.Contains(string(sealed), appToken) || strings.Contains(string(sealed), appPassword) {
			t.Error("a secret is stored in the clear")
		}
	}
	program, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(c.Port))
	if err != nil {
		t.Fatal(err)
	}
	server := &httptest.Server{Listener: program, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "shop.test" || r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
		}
	})}}
	server.Start()
	defer server.Close()
	a.work()
	shown := admin.want(200, "", "GET", sitePathOf(site, "/container-app"), nil)
	if own := shown["app"].(map[string]any); own["state"] != "active" || own["release"] != 1.0 || own["version"] != "1.4" || shown["healthy"] != true || shown["pauses"] != true {
		t.Fatalf("%v", shown)
	}
	if list := admin.do("GET", "/container-apps", nil); !strings.Contains(list.Body.String(), `"domain":"shop.test"`) {
		t.Error(list.Body)
	}
	if a.number("SELECT count(*) FROM audit WHERE action = 'app-release' AND ok = 1") != 1 || a.number("SELECT count(*) FROM audit WHERE detail LIKE '%"+appToken+"%' OR detail LIKE '%"+appPassword+"%'") != 0 {
		t.Error("the audit log is wrong")
	}
	// Names, domains and ports belong to one app only.
	admin.want(422, "invalid", "POST", "/container-apps", newAppBody("shop", nil))
	admin.want(422, "invalid", "POST", "/container-apps", newAppBody("other", nil, "domains", []string{"shop.test"}))
	second, _ := a.newApp(admin, newAppBody("second", nil))
	for _, port := range jobs.StackPorts(a.stackRow(int(a.app(second).StackID)).Ports) {
		if port.Port == ports[0].Port || port.Port == ports[1].Port {
			t.Error("two apps share a port")
		}
	}
	if a.number("SELECT count(*) FROM sites") != 2 || a.number("SELECT count(*) FROM stacks") != 2 {
		t.Error("a refused app left something behind")
	}
}

func TestCreateAppForLater(t *testing.T) {
	a, agent := newStackAPI(t)
	agent.answer("site.deploy_key", map[string]any{"public_key": "ssh-ed25519 AAAA"})
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, gitApp("later"))
	if n := len(agent.inputs("stack.build")) + len(agent.inputs("stack.apply")); n != 0 {
		t.Error("something was built or started")
	}
	shown := admin.want(200, "", "GET", path, nil)
	if own := shown["app"].(map[string]any); own["state"] != "new" || own["release"] != 0.0 || own["source"] != "git" {
		t.Fatalf("%v", own)
	}
	if git := admin.want(200, "", "GET", "/sites/"+itoa(int(id))+"/git", nil); git["deploy_key"] != "ssh-ed25519 AAAA" || git["repository"] != "git@example.com:me/shop.git" || git["ref"] != "main" {
		t.Errorf("%v", git)
	}
	admin.want(409, "not_started", "POST", path+"/action", map[string]any{"action": "start"})
	admin.want(409, "not_started", "GET", path+"/logs?service=app", nil)
	// Settings of an app without a release are stored at once, so that a mistake can be corrected.
	body := appSettings(func(c map[string]any) { fromGit(c); c["package"] = "./cmd/shop" })
	delete(body, "registry_password")
	admin.want(202, "", "PUT", path, body)
	if job, args := a.lastJob(); job.Kind != jobs.AppSource || args.Wanted != nil || args.Reuse || !strings.Contains(a.app(id).Config, "./cmd/shop") {
		t.Errorf("%s %+v", job.Kind, args)
	}
	a.dropJobs()
	first := admin.want(202, "", "POST", path+"/update", nil)
	for body, fresh := range map[string]bool{"": false, "{}": false, `{"fresh":false}`: false} {
		if again := admin.want(202, "", "POST", path+"/update", rawBody(body)); again["job_id"] != first["job_id"] {
			t.Error("two updates wait")
		}
		if _, args := a.lastJob(); args.Fresh != fresh {
			t.Errorf("%q: %+v", body, args)
		}
	}
	for _, body := range []any{map[string]any{"fresh": true}, nil} { // what somebody asked for stays, whoever comes next
		again := admin.want(202, "", "POST", path+"/update", body)
		if _, args := a.lastJob(); again["job_id"] != first["job_id"] || !args.Fresh || args.SiteID != id {
			t.Errorf("%v: %+v", body, args)
		}
	}
	a.dropJobs()
	admin.want(202, "", "POST", path+"/update", map[string]any{"fresh": true})
	if _, args := a.lastJob(); !args.Fresh {
		t.Errorf("%+v", args)
	}
	a.dropJobs()
	image, imagePath := a.newApp(admin, newAppBody("image", nil))
	a.hasRun(image)
	if out := admin.want(422, "invalid", "POST", imagePath+"/update", map[string]any{"fresh": true}); out["field"] != "fresh" {
		t.Errorf("%v", out)
	}
	admin.want(202, "", "POST", imagePath+"/update", map[string]any{"fresh": false})
}

func TestAppInputs(t *testing.T) {
	a, _ := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	config := func(key string, value any) map[string]any {
		return newAppBody("bad", func(c map[string]any) { c[key] = value })
	}
	command := func(name string, args ...string) map[string]any {
		return newAppBody("bad", func(c map[string]any) { c["commands"].(map[string]any)[name] = args })
	}
	volume := func(name, path string) map[string]any {
		return config("volumes", []any{map[string]any{"name": name, "path": path}})
	}
	git := func(key string, value any) map[string]any {
		body := gitApp("bad")
		if _, own := body[key]; own {
			body[key] = value
		} else {
			body["config"].(map[string]any)[key] = value
		}
		return body
	}
	env := func(name, value string) map[string]any {
		return newAppBody("bad", nil, "env", []any{map[string]any{"name": name, "value": value}})
	}
	const shell = "$(touch /tmp/x);`id`"
	for i, body := range []map[string]any{
		newAppBody("../etc", nil), newAppBody("a;b", nil), newAppBody("", nil), newAppBody("bad", nil, "domains", []string{"a.test; id"}), newAppBody("bad", nil, "domains", []string{}),
		newAppBody("bad", nil, "certificate", true, "domains", []string{"*.bad.test"}),
		config("image", "ghcr.io/me/shop:1 --privileged"), config("image", "--help"), config("image", shell), config("image", ""), config("image", "file:///etc/passwd"),
		config("registry_user", "me\nroot"), config("registry_user", ""), newAppBody("bad", nil, "registry_password", ""), newAppBody("bad", nil, "registry_password", "a\nbcdefghi"),
		config("port", 0), config("port", 70000), config("health_path", "health"), config("health_path", "http://10.0.0.1/"), config("health_path", "/a b"), config("health_path", "/%zz"), config("health_path", "/a\r\nHost: x"),
		config("source", "ftp"), config("upload_mb", 0), config("limits", map[string]any{"memory_mb": 128, "cpu_percent": 100, "tasks": 500}), config("build", map[string]any{"minutes": 600, "memory_mb": 1024}),
		command("start", "a\x00b"), command("migrate", "a\nb"), command("backup", strings.Repeat("a", 1001)), command("restore", "\x1b[0m"),
		volume("../../etc", "/data"), volume("files", "/data:/host"), volume("files", "../etc"), volume("files", "/proc"), volume("files", "/tmp/x"), volume("files", "/"), volume("a/b", "/data"), volume("files", "/var/run/../../etc"),
		git("folder", "--privileged"), git("dockerfile", "build/-f"), git("package", "./--privileged"), git("folder", "../../etc"), git("folder", "/etc"), git("dockerfile", "../Dockerfile"), git("package", "./cmd -ldflags x"), git("package", shell), git("repository", "ext::sh -c id"),
		git("repository", "--upload-pack=id"), git("repository", "file:///etc"), git("ref", "--help"), git("ref", "main;id"), git("repository", ""),
		env("A B", "x"), env("LD_PRELOAD=", "x"), env("A", "x\ny"), env("DATABASE_URL", "postgres://elsewhere"), env("DOCKER_HOST", "x"),
	} {
		if w := admin.do("POST", "/container-apps", body); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), `"field"`) && !strings.Contains(w.Body.String(), "invalid") {
			t.Errorf("input %d: %d %s", i, w.Code, w.Body)
		}
	}
	if a.number("SELECT (SELECT count(*) FROM sites) + (SELECT count(*) FROM stacks) + (SELECT count(*) FROM jobs)") != 0 {
		t.Error("a refused app left something behind")
	}
}

func TestChangeApp(t *testing.T) {
	a, _ := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, newAppBody("shop", nil))
	a.hasRun(id)
	stored := a.app(id).Config
	keep := func(change func(map[string]any)) map[string]any { // like the page: names without values
		body := appSettings(change)
		body["env"] = []any{map[string]any{"name": "TOKEN", "value": ""}, map[string]any{"name": "NEW", "value": "value-of-the-new-one"}}
		delete(body, "registry_password")
		return body
	}
	admin.want(202, "", "PUT", path, keep(func(c map[string]any) { c["upload_mb"] = 500 }))
	job, args := a.lastJob()
	want := []ops.Env{{Name: "TOKEN", Value: appToken}, {Name: "NEW", Value: "value-of-the-new-one"}}
	if job.Kind != jobs.AppSettings || !args.Reuse || args.DeleteDatabase || args.Wanted == nil || !slices.Equal(args.Wanted.Env, want) || args.Wanted.Registry != appPassword || args.Wanted.Config.UploadMb != 500 {
		t.Errorf("%s %+v", job.Kind, args)
	}
	if a.app(id).Config != stored {
		t.Error("the settings changed before the release is live")
	}
	admin.want(409, "busy", "PUT", path, keep(nil))
	admin.want(409, "busy", "POST", path+"/action", map[string]any{"action": "restart"})
	admin.want(409, "busy", "POST", path+"/releases/1/activate", map[string]any{"load_dump": false})
	a.dropJobs()

	admin.want(202, "", "PUT", path, keep(func(c map[string]any) { c["image"] = "ghcr.io/me/shop:1.5" }))
	if _, args := a.lastJob(); args.Reuse || args.Wanted.Registry != appPassword {
		t.Errorf("%+v", args)
	}
	a.dropJobs()
	// A stored password never goes to another registry or user than the one it was entered for.
	for _, change := range []func(map[string]any){
		func(c map[string]any) { c["image"] = "evil.test/me/shop:1.4" }, func(c map[string]any) { c["image"] = "me/shop:1.4" }, func(c map[string]any) { c["registry_user"] = "somebody" },
	} {
		if out := admin.want(422, "invalid", "PUT", path, keep(change)); out["field"] != "registry_password" {
			t.Errorf("%v", out)
		}
	}
	off := keep(func(c map[string]any) { c["database"] = false })
	admin.want(409, "delete_database", "PUT", path, off)
	off["delete_database"] = true
	a.exec("UPDATE sessions SET reauth_at = 1")
	admin.want(403, "reauth_required", "PUT", path, off)
	a.exec("UPDATE sessions SET reauth_at = unixepoch()")
	admin.want(202, "", "PUT", path, off)
	if _, args := a.lastJob(); !args.DeleteDatabase || args.Wanted.Config.Database {
		t.Errorf("%+v", args)
	}
	a.dropJobs()
	own := keep(nil)
	own["env"] = []any{map[string]any{"name": "DATABASE_URL", "value": "postgres://elsewhere"}}
	if out := admin.want(422, "invalid", "PUT", path, own); out["field"] != "env" {
		t.Errorf("%v", out)
	}
	body := keep(fromGit)
	if out := admin.want(422, "invalid", "PUT", path, body); out["field"] != "config.source" {
		t.Errorf("%v", out)
	}
	if n := a.number("SELECT count(*) FROM audit WHERE detail LIKE '%value-of-the%' OR detail LIKE '%" + appToken + "%'"); n != 0 {
		t.Error("the audit log has values")
	}
}

// Other code could read the variables and the data of an app, so an open browser alone is not enough for it.
func TestOtherCodeNeedsConfirmation(t *testing.T) {
	a, agent := newStackAPI(t)
	agent.answer("site.deploy_key", map[string]any{"public_key": "ssh-ed25519 AAAA"})
	admin := a.as(auth.RoleAdmin)
	settings := func(change func(map[string]any)) map[string]any {
		body := appSettings(change)
		body["env"] = []any{map[string]any{"name": "TOKEN", "value": ""}}
		return body
	}
	command := func(name string) func(map[string]any) {
		return func(c map[string]any) { c["commands"].(map[string]any)[name] = []string{"/app", "print"} }
	}
	set := func(key string, value any) func(map[string]any) { return func(c map[string]any) { c[key] = value } }
	git := func(key string, value any) func(map[string]any) {
		return func(c map[string]any) { fromGit(c); c[key] = value }
	}
	id, path := a.newApp(admin, newAppBody("shop", nil))
	a.hasRun(id)
	gitID, gitPath := a.newApp(admin, gitApp("built"))
	a.hasRun(gitID)
	_, token, err := a.Auth.NewAPIToken(t.Context(), admin.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ci := &person{api: a, header: map[string][]string{"Authorization": {"Bearer " + token}}}
	a.unconfirm()
	for i, change := range []func(map[string]any){
		set("image", "ghcr.io/me/shop:1.5"), set("image", "evil.test/me/shop:1.4"), set("registry_user", "somebody"), command("start"), command("migrate"), command("backup"), command("restore"),
	} {
		if out := admin.want(403, "reauth_required", "PUT", path, settings(change)); out == nil {
			t.Error(i)
		}
		ci.want(403, "browser_only", "PUT", path, settings(change))
	}
	for name, status := range map[string]int{"LD_PRELOAD": 403, "node_options": 403, "NODE_ENV": 202, "GREETING": 202} {
		body := settings(nil)
		body["env"] = append(body["env"].([]any), map[string]any{"name": name, "value": "/data/x"})
		admin.want(status, map[int]string{403: "reauth_required"}[status], "PUT", path, body)
		a.dropJobs()
	}
	for _, key := range []string{"folder", "dockerfile"} {
		body := settings(git(key, "other"))
		delete(body, "registry_password")
		admin.want(403, "reauth_required", "PUT", gitPath, body)
	}
	body := settings(git("package", "./cmd/other"))
	delete(body, "registry_password")
	admin.want(403, "reauth_required", "PUT", gitPath, body)
	if n := a.number("SELECT count(*) FROM jobs WHERE state = 'queued'"); n != 0 {
		t.Error(n, "jobs were made")
	}
	for _, change := range []func(map[string]any){
		nil, set("port", 9090), set("health_path", "/ok"), set("upload_mb", 5), set("streaming", false), set("limits", map[string]any{"memory_mb": 600, "cpu_percent": 100, "tasks": 500}),
	} {
		admin.want(202, "", "PUT", path, settings(change))
		a.dropJobs()
	}
	ci.want(202, "", "PUT", path, settings(set("port", 9090)))
	a.dropJobs()

	repository := func(address, ref string, keep int) map[string]any {
		return map[string]any{"repository": address, "ref": ref, "build": []string{}, "shared": []string{}, "keep": keep}
	}
	const address = "git@example.com:me/shop.git"
	access := "/sites/" + itoa(int(gitID)) + "/git"
	admin.want(403, "reauth_required", "PUT", access, repository("git@evil.test:me/shop.git", "main", 5))
	admin.want(403, "reauth_required", "PUT", access, repository(address, "other", 5))
	ci.want(403, "browser_only", "PUT", access, repository(address, "other", 5))
	admin.want(200, "", "PUT", access, repository(address, "main", 6))
	a.exec("UPDATE sessions SET reauth_at = ?", time.Now().Unix())
	admin.want(200, "", "PUT", access, repository(address, "other", 5))
	body = settings(git("package", "./cmd/other"))
	delete(body, "registry_password")
	admin.want(202, "", "PUT", gitPath, body)
	if job, args := a.lastJob(); job.Kind != jobs.AppSource || args.Reuse {
		t.Errorf("%s %+v", job.Kind, args)
	}
}

// The form stores the repository first, and then the settings, which are the same.
func TestOtherRepositoryIsBuilt(t *testing.T) {
	a, agent := newStackAPI(t)
	agent.answer("site.deploy_key", map[string]any{"public_key": "ssh-ed25519 AAAA"})
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, gitApp("shop"))
	a.hasRun(id)
	save := func(kind string, reuse bool) {
		t.Helper()
		body := appSettings(fromGit)
		body["env"] = []any{map[string]any{"name": "TOKEN", "value": ""}}
		delete(body, "registry_password")
		admin.want(202, "", "PUT", path, body)
		if job, args := a.lastJob(); job.Kind != kind || args.Reuse != reuse {
			t.Errorf("%s, reuse %t; want %s, %t", job.Kind, args.Reuse, kind, reuse)
		}
		a.dropJobs()
	}
	repository := func(ref string) {
		admin.want(200, "", "PUT", "/sites/"+itoa(int(id))+"/git", map[string]any{"repository": "git@example.com:me/shop.git", "ref": ref, "build": []string{}, "shared": []string{}, "keep": 5})
	}
	repository("next")
	save(jobs.AppSettings, true) // nobody knows what the live release was built from
	note, err := json.Marshal([]any{"git@example.com:me/shop.git", "main"})
	if err != nil {
		t.Fatal(err)
	}
	a.exec("INSERT INTO settings (key, value) VALUES (?, ?)", fmt.Sprintf("app.cache:%d", id), fmt.Sprintf(`{"live":"%x"}`, sha256.Sum256(note)))
	save(jobs.AppSource, false)
	repository("main")
	save(jobs.AppSettings, true)
}

// Who may do what, and who sees what.
func TestAppRoles(t *testing.T) {
	a, agent := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, newAppBody("shop", nil))
	a.hasRun(id)
	password, err := jobs.OpenAppText(a.Box, jobs.AppDatabaseLabel(id), a.app(id).DatabaseEnc)
	if err != nil || len(password) < 32 {
		t.Fatal(password, err)
	}
	agent.out = []string{"app-a-1       | token is " + appToken, "app-b-1       | the other slot", "app-b-1       |", "database-1    | password " + password + " and " + appPassword}
	other, foreign := a.newApp(admin, newAppBody("other", nil))
	a.hasRun(other)

	actions := []struct {
		method, path string
		body         any
		admins       bool
	}{
		{"POST", "/update", nil, false}, {"POST", "/action", map[string]any{"action": "restart"}, false}, {"POST", "/releases/1/activate", map[string]any{"load_dump": false}, false},
		{"POST", "/releases/1/activate", map[string]any{"load_dump": true}, true}, {"DELETE", "/releases/1", nil, true}, {"PUT", "", appSettings(nil), true}, {"DELETE", "?backup=false", nil, true},
	}
	for role, may := range map[auth.Role]string{auth.RoleAdmin: "all", auth.RoleOwner: "all", auth.RoleDeveloper: "some", auth.RoleCustomer: "some", auth.RoleViewer: ""} {
		person := admin
		if role != auth.RoleAdmin {
			person = a.as(role, id)
		}
		for _, action := range actions {
			want := http.StatusForbidden
			if may == "all" || may == "some" && !action.admins {
				want = http.StatusAccepted
			}
			if w := person.do(action.method, path+action.path, action.body); w.Code != want {
				t.Errorf("%s %s %s: %d %s", role, action.method, action.path, w.Code, w.Body)
			}
			a.dropJobs()
			if w := person.do(action.method, foreign+action.path, action.body); may != "all" && w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
				t.Errorf("a %s of another site: %s %s: %d", role, action.method, action.path, w.Code)
			}
		}
		if may != "all" {
			for _, p := range []string{foreign, foreign + "/logs?service=app"} {
				if w := person.do("GET", p, nil); w.Code != http.StatusNotFound {
					t.Errorf("a %s of another site reads %s: %d", role, p, w.Code)
				}
			}
			person.want(403, "", "GET", "/container-apps", nil)
			person.want(403, "", "POST", "/container-apps", newAppBody("mine", nil))
		}
		w := person.do("GET", path, nil)
		text := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(text, "ghcr.io/me/shop:1.4") || !strings.Contains(text, "c0ffee0123456789") {
			t.Fatalf("%s: %d %s", role, w.Code, text)
		}
		for _, secret := range []string{appToken, appPassword, password} {
			if strings.Contains(text, secret) {
				t.Errorf("a %s sees a secret", role)
			}
		}
		for _, private := range []string{`"TOKEN"`, `"robot"`, `"serve"`, `"files"`, "The volume files"} {
			if strings.Contains(text, private) != (may == "all") {
				t.Errorf("a %s and %s: %s", role, private, text)
			}
		}
		if role == auth.RoleCustomer && strings.Contains(text, "admin@example.com") {
			t.Error("a customer sees who else works here")
		}
		logs := person.do("GET", path+"/logs?service=app", nil).Body.String()
		if !strings.Contains(logs, "token is ***") || !strings.Contains(logs, "the other slot") || strings.Contains(logs, "password") || strings.Contains(logs, appToken) {
			t.Errorf("%s: %s", role, logs)
		}
		if logs = person.do("GET", path+"/logs?service=database", nil).Body.String(); !strings.Contains(logs, `"password *** and ***"`) || strings.Contains(logs, "slot") {
			t.Errorf("%s: %s", role, logs)
		}
		if logs = person.do("GET", path+"/logs?service=app&search=token-that", nil).Body.String(); strings.Contains(logs, "***") {
			t.Errorf("the search tells a %s what is hidden: %s", role, logs)
		}
		if logs = person.do("GET", path+"/logs?service=app&search=TOKEN+is", nil).Body.String(); !strings.Contains(logs, "token is ***") {
			t.Errorf("a %s finds nothing: %s", role, logs)
		}
	}
	// How many lines the agent found would tell whether a guess is right.
	agent.out = slices.Repeat([]string{"app-a-1 | token is " + appToken}, maxLogLines)
	for query, cut := range map[string]bool{"": false, "&search=token-that": false, "&search=slot": false, "&lines=2000": false} {
		if out := admin.want(200, "", "GET", path+"/logs?service=app"+query, nil); (out["cut"] == true) != cut {
			t.Errorf("%s: cut is %v", query, out["cut"])
		}
	}
	if out := admin.want(200, "", "GET", path+"/logs?service=database", nil); out["cut"] != true {
		t.Error("nothing says that the log goes on")
	}
	admin.do("GET", "/stacks/"+itoa(int(a.app(id).StackID))+"/logs?q=token-that", nil)
	for _, search := range agent.inputs("stack.logs") {
		if strings.Contains(search, `"search"`) {
			t.Errorf("the agent searched the raw log: %v", search)
		}
	}
	admin.want(422, "invalid", "GET", path+"/logs?service=nginx", nil)
	if text := admin.do("GET", "/stacks/"+itoa(int(a.app(id).StackID))+"/logs", nil).Body.String(); strings.Contains(text, appPassword) || strings.Contains(text, appToken) {
		t.Error("the log of the stack has a secret: " + text)
	}
}

func TestActivateAppRelease(t *testing.T) {
	a, _ := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, newAppBody("shop", nil))
	a.hasRun(id)
	back := func(number int, dump bool, status int, code string) {
		t.Helper()
		admin.want(status, code, "POST", fmt.Sprintf("%s/releases/%d/activate", path, number), map[string]any{"load_dump": dump})
	}
	back(2, false, 409, "conflict")
	back(9, false, 404, "not_found")
	back(1, true, 202, "")
	if job, args := a.lastJob(); job.Kind != jobs.AppActivate || args.Activate != 1 || !args.LoadDump {
		t.Errorf("%s %+v", job.Kind, args)
	}
	a.dropJobs()
	a.exec("UPDATE app_releases SET dump_size = 0")
	back(1, true, 409, "conflict")
	a.exec("UPDATE app_releases SET state = 'failed' WHERE number = 1")
	back(1, false, 409, "conflict")
	a.exec("UPDATE app_releases SET state = 'ready' WHERE number = 1")
	a.exec("UPDATE apps SET config = replace(config, '\"database\":true', '\"database\":false')")
	back(1, false, 409, "conflict")
	a.exec("UPDATE sites SET state = 'suspended'")
	back(1, false, 409, "suspended")
	admin.want(409, "suspended", "POST", path+"/update", nil)
	admin.want(409, "suspended", "POST", path+"/action", map[string]any{"action": "start"})
	if own := admin.want(200, "", "GET", path, nil)["app"].(map[string]any); own["state"] != "stopped" {
		t.Errorf("%v", own)
	}
}

// Only administrators bring back variables from before.
func TestOwnVariablesOfARelease(t *testing.T) {
	a, _ := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, newAppBody("shop", nil))
	a.hasRun(id)
	a.everyRole(admin, id, func(role auth.Role, p *person, admins bool) {
		if role == auth.RoleViewer {
			return
		}
		p.want(202, "", "POST", path+"/releases/1/activate", map[string]any{"load_dump": false})
		if _, args := a.lastJob(); args.OwnEnv != admins {
			t.Errorf("%s: %+v", role, args)
		}
		a.dropJobs()
	})
}

func TestDeleteAppRelease(t *testing.T) {
	a, agent := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, newAppBody("shop", nil))
	a.hasRun(id)
	admin.want(409, "conflict", "DELETE", path+"/releases/2", nil)
	admin.want(404, "not_found", "DELETE", path+"/releases/9", nil)
	admin.want(202, "", "POST", path+"/update", nil)
	admin.want(409, "busy", "DELETE", path+"/releases/1", nil)
	a.dropJobs()
	admin.want(202, "", "DELETE", path+"/releases/1", nil)
	a.work()
	if a.number("SELECT count(*) FROM app_releases") != 1 || len(agent.inputs("stack.prune")) != 1 {
		t.Error("the release or its image is still there")
	}
	admin.want(404, "not_found", "POST", path+"/releases/1/activate", map[string]any{"load_dump": false})
}

// Pushes can come without end. They must not keep an administrator from acting.
func TestAdminsActWhileUpdatesWait(t *testing.T) {
	a, _ := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	id, path := a.newApp(admin, newAppBody("shop", nil))
	a.hasRun(id)
	developer := a.as(auth.RoleDeveloper, id)
	busy := func(state string) {
		a.dropJobs()
		a.exec("UPDATE jobs SET state = 'done'")
		admin.want(202, "", "POST", path+"/update", nil)
		a.exec("UPDATE jobs SET state = ? WHERE kind = 'app.update' AND state = 'queued'", state)
	}
	stop, start := map[string]any{"action": "stop"}, map[string]any{"action": "start"}
	for _, state := range []string{"queued", "running"} {
		for _, act := range []func(){
			func() { admin.want(202, "", "POST", path+"/action", stop) }, func() { admin.want(202, "", "PUT", path, appSettings(nil)) },
		} {
			busy(state)
			developer.want(409, "busy", "POST", path+"/action", stop)
			admin.want(409, "busy", "POST", path+"/action", start)
			act()
			if n := a.number("SELECT count(*) FROM jobs WHERE kind = 'app.update' AND state IN ('queued', 'running') AND cancel = 0"); n != 0 {
				t.Errorf("%s: the update goes on", state)
			}
		}
	}
	admin.want(409, "busy", "PUT", path, appSettings(nil)) // the settings before would be lost
	admin.want(202, "", "POST", path+"/action", stop)
	admin.want(409, "busy", "POST", path+"/action", stop) // nothing cuts off a stop
}

func TestDeleteApp(t *testing.T) {
	a, agent := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	agent.answer("site.disk", &proto.Error{Code: "not_found", Message: "no such site"})
	id, path := a.newApp(admin, newAppBody("shop", nil))
	admin.want(409, "not_started", "DELETE", path+"?backup=true", nil)
	a.hasRun(id)
	admin.want(409, "no_backup_plan", "DELETE", path+"?backup=true", nil)
	admin.want(202, "", "POST", path+"/update", nil)
	admin.want(202, "", "DELETE", path, nil) // what waits is over with it
	if n := a.number("SELECT count(*) FROM jobs WHERE state = 'queued' AND kind = 'app.update' AND cancel = 0"); n != 0 {
		t.Error("an update still waits")
	}
	a.work()
	var failed string
	_ = a.Store.DB.QueryRowContext(t.Context(), "SELECT coalesce(max(error), '') FROM jobs WHERE kind = 'app.delete'").Scan(&failed)
	if failed != "" {
		t.Error(failed)
	}
	if a.number("SELECT (SELECT count(*) FROM sites) + (SELECT count(*) FROM stacks) + (SELECT count(*) FROM apps) + (SELECT count(*) FROM app_releases)") != 0 || len(agent.inputs("stack.delete")) != 1 {
		t.Error("something is left")
	}
	admin.want(404, "not_found", "GET", path, nil)
	admin.want(404, "not_found", "DELETE", path, nil)
}

func TestCustomerLimitsOfApps(t *testing.T) {
	a, _ := newStackAPI(t)
	admin := a.as(auth.RoleAdmin)
	limits := func(mb int) map[string]any {
		return map[string]any{"sites": 2, "databases": 1, "disk_mb": 100, "memory_mb": mb, "cpu_percent": 50, "shell": false}
	}
	tasks := siteconf.Default().Limits.Tasks
	id, _ := a.newApp(admin, newAppBody("shop", func(c map[string]any) {
		c["limits"] = map[string]any{"memory_mb": 512, "cpu_percent": 50, "tasks": max(tasks, 400)}
	}))
	a.exec("UPDATE apps SET config = json_set(config, '$.limits.tasks', ?)", tasks)
	u := a.user(auth.RoleCustomer, id)
	a.exec("UPDATE customers SET memory_mb = 512")
	owner := a.as(auth.RoleOwner)
	owner.want(204, "", "PUT", "/users/"+itoa(int(u.ID)), map[string]any{"role": "customer", "disabled": false, "site_ids": []int64{id}, "customer": limits(768)})
	if job, args := a.lastJob(); job.Kind != jobs.AppSettings || args.Limits == nil || args.Limits.MemoryMb != 768 {
		t.Fatalf("%s %+v", job.Kind, args)
	}
	a.work()
	if c := fromJSON[apigen.AppConfig](a.app(id).Config); c.Limits.MemoryMb != 768 {
		t.Errorf("%+v", c.Limits)
	}
}
