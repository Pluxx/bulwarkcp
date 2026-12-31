package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const testPassword = "Correct-horse-battery-staple-1"

type testAPI struct {
	*Server
	t *testing.T
	h http.Handler
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st, Box: box, Auth: &auth.Passkeys{Service: &auth.Service{Store: st, Box: box}}, Agent: &ops.Client{Socket: filepath.Join(t.TempDir(), "none")}, Hub: &events.Hub{Store: st}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test"}
	s.ai.module = &jobs.Module{}
	return &testAPI{Server: s, t: t, h: s.Handler(http.NotFoundHandler())}
}

// person is a browser: it keeps the session cookie and the CSRF token.
type person struct {
	api    *testAPI
	user   db.User
	cookie *http.Cookie
	csrf   string
	header http.Header
}

func (a *testAPI) user(role auth.Role, sites ...int64) db.User {
	a.t.Helper()
	var limits *db.Customer
	if role == auth.RoleCustomer {
		limits = &db.Customer{MaxSites: 2, MaxDatabases: 1, DiskMb: 100, MemoryMb: 256, CpuPercent: 50}
	}
	token, _, err := a.Auth.Invite(a.t.Context(), "", role, sites, limits)
	if err != nil {
		a.t.Fatal(err)
	}
	u, err := a.Auth.Accept(a.t.Context(), token, string(role), string(role)+"@example.com", testPassword)
	if err != nil {
		a.t.Fatal(err)
	}
	return u
}

// as signs a new user in, past the second factor and just confirmed.
func (a *testAPI) as(role auth.Role, sites ...int64) *person {
	a.t.Helper()
	u := a.user(role, sites...)
	token, session, err := a.Auth.StartSession(a.t.Context(), u, auth.StateFull, auth.Client{IP: "127.0.0.1"}, nil)
	if err != nil {
		a.t.Fatal(err)
	}
	return &person{api: a, user: u, cookie: auth.Cookie(token, false), csrf: session.Csrf}
}

func (p *person) do(method, path string, body any) *httptest.ResponseRecorder {
	p.api.t.Helper()
	var in io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		in = bytes.NewReader(raw)
	}
	r := httptest.NewRequest(method, "http://localhost:8443/api"+path, in)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if p.cookie != nil {
		r.AddCookie(p.cookie)
	}
	if p.csrf != "" {
		r.Header.Set("X-CSRF-Token", p.csrf)
	}
	maps.Copy(r.Header, p.header)
	w := httptest.NewRecorder()
	p.api.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName(false) {
			p.cookie = c
		}
	}
	return w
}

func (p *person) want(status int, code, method, path string, body any) map[string]any {
	p.api.t.Helper()
	w := p.do(method, path, body)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != status || (code != "" && out["code"] != code) {
		p.api.t.Fatalf("%s %s: got %d %s, want %d %s", method, path, w.Code, w.Body, status, code)
	}
	return out
}

func (a *testAPI) site(name string) db.Site {
	a.t.Helper()
	s, err := a.Store.CreateSite(a.t.Context(), db.CreateSiteParams{Name: name, Config: `{"kind":"static","domains":["` + name + `.test"]}`, CreatedAt: time.Now().Unix()})
	if err != nil {
		a.t.Fatal(err)
	}
	return s
}

func TestEveryOperationHasPermission(t *testing.T) {
	if len(permissions) < 150 {
		t.Fatalf("only %d permissions", len(permissions))
	}
	for name, p := range permissions {
		if p.Role == auth.RolePublic && p.Reauth {
			t.Errorf("%s: public and reauth", name)
		}
		if p.Role != auth.RolePublic && !p.Role.Has(auth.RoleViewer) {
			t.Errorf("%s: unknown role %q", name, p.Role)
		}
	}
}

func TestSignIn(t *testing.T) {
	a := newTestAPI(t)
	if got := (&person{api: a}).want(200, "", "GET", "/session", nil)["state"]; got != "setup" {
		t.Fatalf("empty panel: %v", got)
	}
	a.user(auth.RoleOwner)
	p := &person{api: a}
	p.want(401, "invalid_login", "POST", "/login", map[string]string{"email": "owner@example.com", "password": "wrong"})
	p.want(401, "invalid_login", "POST", "/login", map[string]string{"email": "nobody@example.com", "password": testPassword})
	info := p.want(200, "", "POST", "/login", map[string]string{"email": "owner@example.com", "password": testPassword})
	if info["state"] != "enroll" {
		t.Fatalf("without a second factor: %v", info["state"])
	}
	p.want(401, "signed_out", "GET", "/sites", nil)
	if c := p.cookie; !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie: %v", c)
	}
}

func TestRequestForgery(t *testing.T) {
	a := newTestAPI(t)
	p := a.as(auth.RoleOwner)
	token := p.csrf
	p.csrf = ""
	p.want(403, "csrf", "POST", "/account/tokens", map[string]any{"name": "x", "read_only": true, "days": 1})
	p.csrf = token
	p.header = http.Header{"Sec-Fetch-Site": {"cross-site"}}
	if w := p.do("POST", "/account/tokens", map[string]any{"name": "x", "read_only": true, "days": 1}); w.Code != 403 {
		t.Fatalf("cross-site: %d", w.Code)
	}
}

func TestOtherWebsitesGetNoAnswer(t *testing.T) {
	a := newTestAPI(t)
	p := a.as(auth.RoleOwner)
	for site, want := range map[string]int{"same-site": 403, "cross-site": 403, "same-origin": 200, "none": 200, "": 200} {
		p.header = http.Header{"Sec-Fetch-Site": {site}, "Sec-Fetch-Mode": {"navigate"}}
		if site == "" {
			p.header = nil
		}
		for _, where := range []string{"/session", "/sites"} {
			if w := p.do("GET", where, nil); w.Code != want || want == 403 && !strings.Contains(w.Body.String(), "cross_site") {
				t.Errorf("%s from %q: %d %s", where, site, w.Code, w.Body)
			}
		}
	}
}

// A page on another port of the same host can plant cookies. Which one is ours can't be told, so none counts.
func TestPlantedCookiesSignNobodyIn(t *testing.T) {
	a := newTestAPI(t)
	owner, attacker := a.as(auth.RoleOwner), a.as(auth.RoleViewer)
	get := func(cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8443/api/sites/1/files", nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w
	}
	if w := get(owner.cookie); w.Code == 401 || len(w.Result().Cookies()) != 0 {
		t.Fatalf("one cookie: %d", w.Code)
	}
	for _, both := range [][]*http.Cookie{{attacker.cookie, owner.cookie}, {owner.cookie, attacker.cookie}, {owner.cookie, owner.cookie}} {
		w := get(both...)
		if w.Code != 401 {
			t.Errorf("two session cookies: %d %s", w.Code, w.Body)
		}
		gone := map[string]int{}
		for _, c := range w.Result().Cookies() {
			if c.Name != auth.CookieName(false) || c.MaxAge >= 0 || c.Value != "" {
				t.Errorf("%v", c)
			}
			gone[c.Path]++
		}
		for _, path := range []string{"/", "/api", "/api/", "/api/sites", "/api/sites/1", "/api/sites/1/files"} {
			if gone[path] != 2 { // with and without a partition
				t.Errorf("%s: %d cookies removed", path, gone[path])
			}
		}
	}

	// The next sign-in works, also while a planted cookie of a known browser is still there.
	raw, _ := json.Marshal(map[string]string{"email": owner.user.Email, "password": testPassword})
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8443/api/login", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	for _, value := range []string{"x", "y"} {
		r.AddCookie(&http.Cookie{Name: auth.CookieName(false), Value: value})
		r.AddCookie(&http.Cookie{Name: auth.DeviceCookieName(false), Value: value})
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	var last *http.Cookie // browsers keep the last one of a name and path
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.CookieName(false) && c.Path == "/" && !c.Partitioned {
			last = c
		}
	}
	if w.Code != 200 || last == nil || last.Value == "" || last.MaxAge < 0 {
		t.Fatalf("sign-in: %d %s, %v", w.Code, w.Body, last)
	}
	if n := len(cookiePaths("/" + strings.Repeat("a/", 1000))); n > maxCookiePaths+2 {
		t.Errorf("a long address removes %d cookies", n)
	}
}

func TestHostAndProxyHeaders(t *testing.T) {
	a := newTestAPI(t)
	for host, want := range map[string]int{"localhost:8443": 200, "127.0.0.1:8443": 200, "[::1]:8443": 200, "evil.example": 421, "panel.example.com": 200, "10.0.0.1": 421} {
		if host == "panel.example.com" {
			if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: "hostname", Value: host}); err != nil {
				t.Fatal(err)
			}
		}
		r := httptest.NewRequest(http.MethodGet, "/api/session", nil)
		r.Host = host
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", host, w.Code, want)
		}
	}

	owner := a.user(auth.RoleOwner)
	login := func(trusted bool) {
		raw, _ := json.Marshal(map[string]string{"email": owner.Email, "password": testPassword})
		r := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(raw))
		r.Host = "localhost"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Real-IP", "203.0.113.9")
		r.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), trustKey{}, trusted)))
		if w.Code != 200 {
			t.Fatalf("login: %d %s", w.Code, w.Body)
		}
		if got := w.Result().Cookies()[0].Secure; got != trusted {
			t.Errorf("secure cookie: %v with trusted=%v", got, trusted)
		}
		var ip string
		if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT ip FROM sessions ORDER BY id DESC LIMIT 1").Scan(&ip); err != nil {
			t.Fatal(err)
		}
		if (ip == "203.0.113.9") != trusted {
			t.Errorf("address %s with trusted=%v", ip, trusted)
		}
	}
	login(false)
	login(true)
}

func TestAccess(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	dev := a.as(auth.RoleDeveloper, mine.ID)
	dev.want(200, "", "GET", "/sites/"+itoa(int(mine.ID)), nil)
	dev.want(404, "not_found", "GET", "/sites/"+itoa(int(other.ID)), nil)
	dev.want(403, "forbidden", "GET", "/users", nil)
	var sites []map[string]any
	_ = json.Unmarshal(dev.do("GET", "/sites", nil).Body.Bytes(), &sites)
	if len(sites) != 1 || sites[0]["name"] != "mine" {
		t.Fatalf("sites: %v", sites)
	}

	owner := a.as(auth.RoleOwner)
	owner.want(403, "feature_off", "GET", "/stacks", nil)
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sessions SET reauth_at = 1"); err != nil {
		t.Fatal(err)
	}
	owner.want(403, "reauth_required", "POST", "/users/invite", map[string]any{"email": "a@example.com", "role": "viewer"})
	owner.want(200, "", "POST", "/reauth", map[string]any{"password": testPassword})
	owner.want(200, "", "POST", "/users/invite", map[string]any{"email": "a@example.com", "role": "viewer"})
	owner.want(409, "last_owner", "PUT", "/users/"+itoa(int(owner.user.ID)), map[string]any{"role": "viewer", "disabled": false, "site_ids": []int64{}})

	var entries int
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM audit WHERE action = 'InviteUser'").Scan(&entries); err != nil || entries == 0 {
		t.Fatalf("the invitation is not in the audit log: %v", err)
	}
}

func TestAPITokens(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	_, token, err := a.Auth.NewAPIToken(t.Context(), owner.user.ID, nil, "ci", true, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ci := &person{api: a, header: http.Header{"Authorization": {"Bearer " + token}}}
	ci.want(200, "", "GET", "/session", nil)
	ci.want(403, "read_only_token", "POST", "/sites", map[string]any{"name": "x", "config": map[string]any{}, "certificate": false})
	ci.header = http.Header{"Authorization": {"Bearer bcp_wrong"}}
	ci.want(401, "signed_out", "GET", "/session", nil)
	_, token, err = a.Auth.NewAPIToken(t.Context(), owner.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ci.header = http.Header{"Authorization": {"Bearer " + token}}
	ci.want(403, "browser_only", "POST", "/users/invite", map[string]any{"email": "a@example.com", "role": "viewer"})
}

func TestCreateSite(t *testing.T) {
	a := newTestAPI(t)
	p := a.as(auth.RoleAdmin)
	config := func(domains ...string) map[string]any {
		return map[string]any{"name": "shop", "certificate": false, "config": map[string]any{
			"kind": "static", "domains": domains, "redirect_domains": []string{}, "docroot": "public", "https_redirect": true, "php_version": "",
			"php": map[string]any{"memory_mb": 256, "upload_mb": 64, "max_execution_s": 60, "max_children": 5, "display_errors": false}, "limits": map[string]any{"memory_mb": 512, "cpu_percent": 100, "tasks": 128},
			"front_controller": false, "command": []string{}, "port": 0, "hsts": false, "maintenance": false, "lock_code": false, "writable_paths": []string{}, "allow_ips": []string{}, "deny_ips": []string{},
			"rate_limit_rps": 0, "hotlink_protection": false, "snippet": "", "redirects": []any{}, "memcached_mb": 0, "redis_mb": 0, "basic_auth_users": []string{},
		}}
	}
	p.want(422, "invalid", "POST", "/sites", config("not a domain"))
	p.want(202, "", "POST", "/sites", config("Bücher.example"))
	second := config("xn--bcher-kva.example")
	second["name"] = "shop2"
	p.want(422, "invalid", "POST", "/sites", second)
	sites, err := a.Store.ListSites(t.Context())
	if err != nil || len(sites) != 1 {
		t.Fatalf("a refused site must leave nothing behind: %v %v", sites, err)
	}
}

func TestEventAccess(t *testing.T) {
	a := newTestAPI(t)
	mine, other := a.site("mine"), a.site("other")
	dev := a.as(auth.RoleDeveloper, mine.ID)
	p, err := a.Auth.PrincipalFor(t.Context(), dev.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		event db.Event
		want  bool
	}{{db.Event{SiteID: &mine.ID}, true}, {db.Event{SiteID: &other.ID}, false}, {db.Event{AdminOnly: 1}, false}, {db.Event{}, true}} {
		if got := mayReceive(p, c.event); got != c.want {
			t.Errorf("%+v: %v", c.event, got)
		}
	}
	admin := a.as(auth.RoleAdmin).user
	review := db.Event{Type: "job.log", AdminOnly: 1, Data: `{"id":1,"lines":["x"],"review":true}`}
	if !mayReceive(&auth.Principal{User: admin, Session: &db.Session{}}, review) || mayReceive(&auth.Principal{User: admin, Token: &db.ApiToken{}}, review) {
		t.Error("the log of a review is for an administrator in a browser, not for a token")
	}
}
