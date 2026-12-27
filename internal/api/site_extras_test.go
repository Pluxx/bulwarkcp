package api

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// siteAgent answers the agent operations of the site pages from one file in memory.
type siteAgent struct {
	mu   sync.Mutex
	file []byte
	path string // where the file really is
	ops  []string

	packs     []ops.Pack
	ownServer []ops.PackServer // as allowed by pack.configure
}

func (f *siteAgent) answer(req proto.Request) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, req.Op)
	switch req.Op {
	case "pack.list":
		return ops.PackListOut{Packs: f.packs}
	case "pack.configure":
		var in ops.PackConfigureIn
		_ = json.Unmarshal(req.Input, &in)
		f.ownServer = append(f.ownServer, in.OwnServer)
		return struct{}{}
	case "file.read":
		var in ops.FileReadIn
		_ = json.Unmarshal(req.Input, &in)
		if f.file == nil {
			return proto.Errorf("not_found", "there is no such file")
		}
		end := min(int(in.Offset)+in.Length, len(f.file))
		return ops.FileReadOut{Data: f.file[in.Offset:end], Size: int64(len(f.file)), ETag: "0123456789abcdef", Path: cmp.Or(f.path, in.Path)}
	case "file.write":
		var in ops.FileWriteIn
		_ = json.Unmarshal(req.Input, &in)
		f.file = append(f.file[:in.Offset], in.Data...)
		return ops.FileWriteOut{ETag: "0123456789abcdef"}
	case "site.deploy_key":
		return ops.SiteDeployKeyOut{PublicKey: "ssh-ed25519 AAAA bulwarkcp"}
	case "site.releases":
		return ops.SiteReleasesOut{Releases: []string{}}
	}
	return struct{}{}
}

func withAgent(t *testing.T, a *testAPI) *siteAgent {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "a.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	f := &siteAgent{}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			var req proto.Request
			if proto.Read(conn, &req) == nil {
				reply := proto.Response{Done: true}
				switch answer := f.answer(req).(type) {
				case error:
					errors.As(answer, &reply.Error)
				default:
					reply.Output, _ = json.Marshal(answer)
				}
				_ = proto.Write(conn, reply)
			}
			conn.Close()
		}
	}()
	a.Agent.Socket = socket
	return f
}

func sitePathOf(s db.Site, rest string) string { return "/sites/" + itoa(int(s.ID)) + rest }

func queued(t *testing.T, a *testAPI, kind string) (n int) {
	t.Helper()
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM jobs WHERE kind = ?", kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The permission table is keyed by the generated method names; a mismatch locks everyone out.
func TestPermissionNames(t *testing.T) {
	iface := reflect.TypeFor[apigen.StrictServerInterface]()
	for method := range iface.Methods() {
		if _, ok := permissions[method.Name]; !ok {
			t.Errorf("%s has no permission", method.Name)
		}
	}
}

func TestForeignSiteExtras(t *testing.T) {
	a := newTestAPI(t)
	agent := withAgent(t, a)
	mine, other := a.site("mine"), a.site("other")
	dev := a.as(auth.RoleDeveloper, mine.ID)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/env", nil}, {"PUT", "/env", map[string]string{"name": "A", "value": "b"}},
		{"GET", "/files?path=.", nil}, {"GET", "/files/raw?path=a", nil}, {"POST", "/files/delete", map[string]string{"path": "a"}},
		{"GET", "/cron", nil}, {"POST", "/cron/1/run", nil}, {"GET", "/wordpress", nil}, {"POST", "/wordpress/updates", map[string]string{"install": "all"}}, {"GET", "/git", nil}, {"POST", "/git/deploy", nil}, {"GET", "/ssh-keys", nil}, {"GET", "/logs?log=access", nil},
	} {
		dev.want(404, "not_found", c.method, sitePathOf(other, c.path), c.body)
	}
	if len(agent.ops) != 0 {
		t.Fatalf("the agent was called: %v", agent.ops)
	}
	// IDs of another site's rows must not work through one's own site.
	cron, err := a.Store.CreateCronJob(t.Context(), db.CreateCronJobParams{SiteID: other.ID, Name: "x", Schedule: "daily", Command: `["true"]`, TimeoutS: 1})
	if err != nil {
		t.Fatal(err)
	}
	key, err := a.Store.AddSshKey(t.Context(), db.AddSshKeyParams{SiteID: other.ID, Name: "x", PublicKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"/run", ""} {
		method := map[string]string{"/run": "POST", "": "DELETE"}[suffix]
		dev.want(404, "not_found", method, sitePathOf(mine, "/cron/"+itoa(int(cron))+suffix), nil)
	}
	dev.want(404, "not_found", "PUT", sitePathOf(mine, "/cron/"+itoa(int(cron))), map[string]any{"name": "y", "schedule": "daily", "command": []string{"id"}, "timeout_s": 1, "enabled": true})
	dev.want(404, "not_found", "DELETE", sitePathOf(mine, "/ssh-keys/"+itoa(int(key))), nil)
}

func TestSiteSecretsStayInside(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("shop")
	p := a.as(auth.RoleDeveloper, site.ID)
	p.want(202, "", "PUT", sitePathOf(site, "/env"), map[string]string{"name": "API_KEY", "value": "s3cret-value"})
	p.want(202, "", "PUT", sitePathOf(site, "/basic-auth"), map[string]string{"user": "anna", "password": "s3cret-value"})
	p.want(422, "invalid", "PUT", sitePathOf(site, "/env"), map[string]string{"name": "1BAD", "value": "x"})
	p.want(422, "invalid", "PUT", sitePathOf(site, "/basic-auth"), map[string]string{"user": "anna", "password": "short"})
	for _, path := range []string{"/env", ""} {
		body := p.do("GET", sitePathOf(site, path), nil).Body.String()
		if strings.Contains(body, "s3cret") || strings.Contains(body, "$2a$") {
			t.Fatalf("secret in %s: %s", path, body)
		}
	}
	logins, err := a.Store.ListSiteLogins(t.Context(), site.ID)
	if err == nil && len(logins) == 1 { // nginx takes the hash through the agent, and its cost decides how fast pages load
		if cost, _ := bcrypt.Cost([]byte(logins[0].Hash)); cost != basicAuthCost || validate.BcryptHash(logins[0].Hash) != nil {
			t.Errorf("hash with cost %d: %v", cost, validate.BcryptHash(logins[0].Hash))
		}
	}
	if err != nil || len(logins) != 1 || validate.BcryptHash(logins[0].Hash) != nil {
		t.Fatalf("logins: %v %v", logins, err)
	}
	var plain int
	err = a.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM audit WHERE detail LIKE '%s3cret%'").Scan(&plain)
	if err != nil || plain != 0 {
		t.Fatalf("secret in the audit log: %d %v", plain, err)
	}
	p.want(404, "not_found", "DELETE", sitePathOf(site, "/env?name=NOPE"), nil)
}

func TestSSHKeyValidation(t *testing.T) {
	line := func(k any) string {
		pub, err := ssh.NewPublicKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
	}
	ed, _, _ := ed25519.GenerateKey(rand.Reader)
	weak, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	a := newTestAPI(t)
	site := a.site("shop")
	p := a.as(auth.RoleDeveloper, site.ID)
	add := func(status int, key string) {
		t.Helper()
		p.want(status, "", "POST", sitePathOf(site, "/ssh-keys"), map[string]string{"name": "laptop", "public_key": key})
	}
	add(422, line(&weak.PublicKey))
	add(422, `command="/bin/sh" `+line(ed))
	add(422, line(ed)+"\n"+line(ed))
	add(422, "not a key")
	add(202, line(ed)+" me@laptop")
	add(422, line(ed))

	// The key would outlive the token.
	_, token, err := a.Auth.NewAPIToken(t.Context(), p.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	ci := &person{api: a, header: map[string][]string{"Authorization": {"Bearer " + token}}}
	ci.want(403, "browser_only", "POST", sitePathOf(site, "/ssh-keys"), map[string]string{"name": "ci", "public_key": line(other)})
	var keys []map[string]any
	_ = json.Unmarshal(p.do("GET", sitePathOf(site, "/ssh-keys"), nil).Body.Bytes(), &keys)
	if len(keys) != 1 || !strings.HasPrefix(keys[0]["fingerprint"].(string), "SHA256:") {
		t.Fatalf("keys: %v", keys)
	}
}

func TestFileTransfer(t *testing.T) {
	a := newTestAPI(t)
	agent := withAgent(t, a)
	site := a.site("shop")
	p := a.as(auth.RoleDeveloper, site.ID)

	content := bytes.Repeat([]byte("<script>alert(1)</script>"), 50000) // more than two pieces
	r := httptest.NewRequest(http.MethodPut, "http://localhost/api"+sitePathOf(site, "/files/raw?path=evil.html&offset=0&final=true"), bytes.NewReader(content))
	r.AddCookie(p.cookie)
	r.Header.Set("X-CSRF-Token", p.csrf)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != http.StatusNoContent || !bytes.Equal(agent.file, content) {
		t.Fatalf("upload: %d %s, %d bytes arrived", w.Code, w.Body, len(agent.file))
	}

	w = p.do("GET", sitePathOf(site, "/files/raw?path=evil.html"), nil)
	h := w.Header()
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), content) || h.Get("Content-Type") != "application/octet-stream" ||
		h.Get("Content-Disposition") != "attachment; filename=evil.html" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download: %d %v, %d bytes", w.Code, h, w.Body.Len())
	}
	if got := p.want(200, "", "GET", sitePathOf(site, "/files/content?path=evil.html"), nil); got["text"] != string(content) {
		t.Fatal("editor content differs")
	}
	agent.file = make([]byte, maxEditable+1)
	p.want(413, "too_large", "GET", sitePathOf(site, "/files/content?path=big"), nil)
	p.want(422, "invalid", "POST", sitePathOf(site, "/files/delete"), map[string]string{"path": "."})
	p.want(422, "invalid", "POST", sitePathOf(site, "/files/archive"), map[string]string{"path": "../other"})
}

func TestDeployHook(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site, plain := a.site("shop"), a.site("plain")
	p := a.as(auth.RoleDeveloper, site.ID)
	p.want(409, "conflict", "POST", sitePathOf(site, "/git/deploy"), nil)
	got := p.want(200, "", "PUT", sitePathOf(site, "/git"), map[string]any{"repository": "https://github.com/a/b", "ref": "main", "build": []string{}, "shared": []string{}, "keep": 3})
	if _, ok := got["secret"]; ok {
		t.Fatal("secret in the settings")
	}
	if got["webhook_secret_set"] != false {
		t.Error("a secret that nobody created")
	}
	secret := ""
	hook := func(id int64, key, body string) *httptest.ResponseRecorder {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(body))
		r := httptest.NewRequest(http.MethodPost, "http://localhost/api/hooks/"+itoa(int(id)), strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w
	}
	const main = `{"ref":"refs/heads/main"}`
	if w := hook(site.ID, "", main); w.Code != 401 {
		t.Fatalf("a call before there is a secret: %d", w.Code)
	}
	secret = p.want(200, "", "POST", sitePathOf(site, "/git/secret"), nil)["secret"].(string)
	if p.want(200, "", "GET", sitePathOf(site, "/git"), nil)["webhook_secret_set"] != true {
		t.Error("the new secret isn't known")
	}
	wrong := hook(site.ID, "wrong", main)
	for _, w := range []*httptest.ResponseRecorder{hook(plain.ID, secret, main), hook(9999, secret, main)} {
		if w.Code != 401 || wrong.Code != 401 || w.Body.String() != wrong.Body.String() {
			t.Fatalf("answers differ: %d %s / %d %s", w.Code, w.Body, wrong.Code, wrong.Body)
		}
	}
	if w := hook(site.ID, secret, `{"ref":"refs/heads/dev"}`); w.Code != 204 || queued(t, a, "site.deploy") != 0 {
		t.Fatalf("other branch: %d", w.Code)
	}
	for _, body := range []string{main, main, "payload=%7B%22ref%22%3A%22refs%2Fheads%2Fmain%22%7D"} {
		if w := hook(site.ID, secret, body); w.Code != 204 {
			t.Fatalf("hook: %d %s", w.Code, w.Body)
		}
	}
	if n := queued(t, a, "site.deploy"); n != 1 {
		t.Fatalf("%d deploys queued", n)
	}
	send := func(id int64, body string, header map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://localhost/api/hooks/"+itoa(int(id)), strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		for name, value := range header {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w
	}
	sign := func(body string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	gitlab := map[string]string{"X-Gitlab-Token": secret}
	const bitbucket = `{"push":{"changes":[{"new":null},{"new":{"type":"branch","name":"main"}}]}}`
	for name, c := range map[string]struct {
		body   string
		header map[string]string
		code   int
		queued int
	}{
		"gitlab":         {`{"ref":"refs/heads/main","after":"da15"}`, gitlab, 204, 1},
		"gitlab deleted": {`{"ref":"refs/heads/main","after":"0000000000"}`, gitlab, 204, 0},
		"bitbucket":      {bitbucket, map[string]string{"X-Hub-Signature": sign(bitbucket)}, 204, 1},
		"gitea":          {main, map[string]string{"X-Hub-Signature-256": sign(main), "X-Hub-Signature": "sha1=ab", "X-Gitea-Signature": "ab"}, 204, 1},
		"wrong token":    {main, map[string]string{"X-Gitlab-Token": secret + "x"}, 401, 0},
		"two schemes":    {main, map[string]string{"X-Gitlab-Token": secret, "X-Hub-Signature-256": sign(main)}, 401, 0},
		"sha1 only":      {main, map[string]string{"X-Hub-Signature": "sha1=ab"}, 401, 0},
		"no proof":       {main, nil, 401, 0},
	} {
		if _, err := a.Store.DB.ExecContext(t.Context(), "DELETE FROM jobs WHERE kind = 'site.deploy'"); err != nil {
			t.Fatal(err)
		}
		if w := send(site.ID, c.body, c.header); w.Code != c.code || queued(t, a, "site.deploy") != c.queued {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		} else if c.code == 401 && w.Body.String() != wrong.Body.String() {
			t.Errorf("%s: answers differ: %s", name, w.Body)
		}
	}
	for _, id := range []int64{plain.ID, 9999} {
		if w := send(id, main, gitlab); w.Code != 401 || w.Body.String() != wrong.Body.String() {
			t.Errorf("token for %d: %d %s", id, w.Code, w.Body)
		}
	}
	if w := hook(site.ID, secret, strings.Repeat("x", maxHook+1)); w.Code != 413 {
		t.Fatalf("large body: %d", w.Code)
	}
	for range hooksPerMinute {
		hook(site.ID, "wrong", main)
	}
	if w := hook(site.ID, secret, main); w.Code != 429 {
		t.Fatalf("rate limit: %d", w.Code)
	}
}

func TestCloneOfAnAppGetsItsOwnPort(t *testing.T) {
	a := newTestAPI(t)
	app, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "app", Config: `{"kind":"app","domains":["app.test"],"command":["node","server.js"],"port":3000}`})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "active", ID: app.ID}); err != nil {
		t.Fatal(err)
	}
	a.as(auth.RoleAdmin).want(202, "", "POST", sitePathOf(app, "/clone"), map[string]any{"name": "copy", "domain": "copy.test", "staging": true, "databases": false})
	var port int
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT config ->> 'port' FROM sites WHERE name = 'copy'").Scan(&port); err != nil || port == 3000 {
		t.Fatalf("port of the copy: %d %v", port, err)
	}
}

func TestCloneOfASiteWithADatabase(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("shop")
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "active", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	d, err := jobs.AddDatabase(t.Context(), a.Store.Queries, a.Box, site.ID, "mariadb", "shop")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SetDatabaseState(t.Context(), db.SetDatabaseStateParams{State: jobs.DatabaseActive, ID: d.ID}); err != nil {
		t.Fatal(err)
	}
	password, _ := jobs.DatabasePassword(a.Box, d)
	p := a.as(auth.RoleAdmin)
	for name, value := range map[string]string{"DB_PASSWORD": password, "DB_HOST": "127.0.0.1", "DATABASE_URL": "mysql://shop:" + password + "@127.0.0.1/shop", "OTHER": "kept"} {
		p.want(202, "", "PUT", sitePathOf(site, "/env"), map[string]string{"name": name, "value": value})
	}
	clone := func(status int, name string, staging, databases bool) {
		t.Helper()
		p.want(status, "", "POST", sitePathOf(site, "/clone"), map[string]any{"name": name, "domain": name + ".test", "staging": staging, "databases": databases})
	}
	clone(422, "stage", true, false)
	clone(422, "stage", true, true) // the databases feature is off
	clone(202, "plain", false, false)
	if err := features.Set(t.Context(), a.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
	clone(202, "stage", true, true)
	sites, err := a.Store.ListSites(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sites {
		if s.ID == site.ID {
			continue
		}
		env, err := siteconf.Build(t.Context(), a.Store.Queries, a.Box, s)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, e := range env.Env {
			got[e.Name] = e.Value
		}
		if strings.Contains(toJSON(got), password) || got["OTHER"] != "kept" {
			t.Errorf("%s: live access left: %v", s.Name, got)
		}
		if s.Name == "plain" && len(got) != 1 {
			t.Errorf("without databases: %v", got)
		}
		if s.Name == "stage" && (!strings.Contains(got["DATABASE_URL"], "mysql://stage:") || !strings.HasSuffix(got["DATABASE_URL"], "/stage") || got["DB_HOST"] != "127.0.0.1") {
			t.Errorf("with databases: %v", got)
		}
	}
}

func TestEditorTakesAFullFileAndGitSwitchOffExplains(t *testing.T) {
	a := newTestAPI(t)
	agent := withAgent(t, a)
	site := a.site("shop")
	p := a.as(auth.RoleDeveloper, site.ID)
	text := strings.Repeat("\x01", maxEditable) // six bytes each in JSON
	p.want(200, "", "PUT", sitePathOf(site, "/files/content"), map[string]string{"path": "a.txt", "text": text})
	if string(agent.file) != text {
		t.Fatalf("%d bytes arrived", len(agent.file))
	}
	p.want(409, "conflict", "PUT", sitePathOf(site, "/git"), map[string]any{"repository": "", "ref": "", "build": []string{}, "shared": []string{}, "keep": 3})
}

func TestCloneAndPush(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("shop")
	if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "active", ID: site.ID}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.AddSiteDomain(t.Context(), db.AddSiteDomainParams{Domain: "shop.test", SiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	p := a.as(auth.RoleAdmin)
	p.want(202, "", "PUT", sitePathOf(site, "/env"), map[string]string{"name": "KEY", "value": "v"})
	clone := func(status int, name, domain string, staging bool) {
		t.Helper()
		p.want(status, "", "POST", sitePathOf(site, "/clone"), map[string]any{"name": name, "domain": domain, "staging": staging, "databases": false})
	}
	clone(422, "stage", "shop.test", true)
	clone(202, "stage", "staging.shop.test", true)
	clone(202, "copy", "copy.shop.test", false)
	sites, err := a.Store.ListSites(t.Context())
	if err != nil || len(sites) != 3 {
		t.Fatalf("sites: %d %v", len(sites), err)
	}
	for _, s := range sites {
		if s.ID == site.ID {
			continue
		}
		if err := a.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "active", ID: s.ID}); err != nil {
			t.Fatal(err)
		}
		want, err := siteconf.Build(t.Context(), a.Store.Queries, a.Box, s)
		if err != nil || !strings.Contains(want.Snippet, "noindex") || len(want.Env) != 1 || want.Env[0].Value != "v" {
			t.Fatalf("%s: %+v %v", s.Name, want, err)
		}
		status := map[string]int{"stage": 202, "copy": 409}[s.Name]
		p.want(status, "", "POST", sitePathOf(s, "/push"), nil)
	}
}

func TestWildcardSiteRefusesCertificate(t *testing.T) {
	a := newTestAPI(t)
	p := a.as(auth.RoleAdmin)
	got := p.want(422, "invalid", "POST", "/sites", map[string]any{"name": "wild", "certificate": true, "config": siteConfigInput("*.shop.test")})
	if got["field"] != "certificate" {
		t.Fatalf("%v", got)
	}
}
