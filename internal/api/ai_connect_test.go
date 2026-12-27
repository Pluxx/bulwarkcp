package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const (
	appID    = "https://app.example/oauth/client.json"
	verifier = "abcdefghijklmnopqrstuvwxyz0123456789-_ABCDEFG"
)

func (a *testAPI) token(form url.Values) (int, map[string]any) {
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8443"+tokenPath, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestConnectApp(t *testing.T) {
	a := newTestAPI(t)
	a.enable("agents")
	description := `{"client_id":"` + appID + `","client_name":"My\u202e App","redirect_uris":["http://localhost/callback","https://app.example/cb"],"token_endpoint_auth_method":"none"}`
	a.ai.fetch = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(description)), Header: http.Header{}, Request: r}, nil
	})}
	owner := a.as(auth.RoleOwner)
	a.site("mine")
	r := owner.robot("bot", `{sites: ["*"], allow: {observe: "*"}}`)
	sum := sha256.Sum256([]byte(verifier))
	ask := func(edit func(map[string]any)) map[string]any {
		in := map[string]any{"client_id": appID, "redirect_uri": "http://localhost:51234/callback", "code_challenge": base64.RawURLEncoding.EncodeToString(sum[:]), "state": "s&1", "resource": "http://localhost:8443/api/mcp"}
		if edit != nil {
			edit(in)
		}
		return in
	}
	got := owner.want(200, "", "POST", "/agents/connect/check", ask(nil))
	if got["name"] != "My App" || got["host"] != "app.example" || got["local"] != true {
		t.Errorf("app: %v", got)
	}
	for field, value := range map[string]string{
		"client_id": "http://app.example/x", "redirect_uri": "https://evil.example/cb", "code_challenge": "plain", "resource": "https://other.example/api/mcp",
	} {
		owner.want(422, "invalid", "POST", "/agents/connect/check", ask(func(in map[string]any) { in[field] = value }))
	}
	owner.want(422, "invalid", "POST", "/agents/connect/check", ask(func(in map[string]any) { in["client_id"] = "https://127.0.0.1/x" }))
	connect := fmt.Sprintf("/agents/%d/connect", r.id)
	a.as(auth.RoleAdmin).want(403, "forbidden", "POST", connect, ask(nil))

	begin := func() url.Values {
		t.Helper()
		back, err := url.Parse(owner.want(200, "", "POST", connect, ask(nil))["redirect"].(string))
		if err != nil || back.Host != "localhost:51234" || back.Query().Get("state") != "s&1" || back.Query().Get("iss") != "http://localhost:8443" {
			t.Fatalf("redirect %v %v", back, err)
		}
		return url.Values{"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")}, "client_id": {appID}, "redirect_uri": {"http://localhost:51234/callback"}, "code_verifier": {verifier}}
	}
	form := begin()
	if w := r.send("tools/list", nil, nil); w.Code != 401 {
		t.Errorf("the token from before still works: %d", w.Code)
	}
	code, out := a.token(form)
	if code != 200 || out["token_type"] != "Bearer" {
		t.Fatalf("token: %d %v", code, out)
	}
	works := func(token any, want int) {
		t.Helper()
		r.token, _ = token.(string)
		if w := r.send("tools/list", nil, nil); w.Code != want {
			t.Errorf("tools: %d, want %d", w.Code, want)
		}
	}
	works(out["access_token"], 200)
	if list := owner.do("GET", "/agents", nil).Body.String(); !strings.Contains(list, `"app":"My App"`) {
		t.Errorf("agents: %s", list)
	}
	if code, again := a.token(form); code != 400 || again["error"] != "invalid_grant" {
		t.Errorf("the code worked twice: %d", code)
	}

	refresh := func(token any) (int, map[string]any) {
		return a.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token.(string)}, "client_id": {appID}})
	}
	code, next := refresh(out["refresh_token"])
	if code != 200 {
		t.Fatalf("refresh: %d %v", code, next)
	}
	works(out["access_token"], 401)
	works(next["access_token"], 200)
	if code, _ := refresh(out["refresh_token"]); code != 400 { // a copy of the old one
		t.Errorf("an old refresh token worked: %d", code)
	}
	works(next["access_token"], 401)
	if code, _ := refresh(next["refresh_token"]); code != 400 {
		t.Errorf("after a stolen token: %d", code)
	}

	for field, value := range map[string]string{"code_verifier": strings.Repeat("x", 43), "client_id": "https://evil.example/x", "redirect_uri": "http://localhost:1/callback"} {
		form = begin()
		form.Set(field, value)
		if code, _ := a.token(form); code != 400 {
			t.Errorf("wrong %s: %d", field, code)
		}
		if n := a.number("SELECT count(*) FROM agent_connections"); n != 0 {
			t.Errorf("wrong %s: another try is possible", field)
		}
	}
	code, out = a.token(begin())
	if code != 200 {
		t.Fatal(code)
	}
	row := db.AgentConnection{AgentID: 1, ClientID: appID, Challenge: "of an app that was replaced"}
	if _, err := a.connectionTokens(t.Context(), row); !errors.Is(err, errGrant) {
		t.Errorf("a replaced app got a token: %v", err)
	}
	works(out["access_token"], 200)
	owner.want(204, "", "POST", "/agents/pause", nil)
	works(out["access_token"], 401)
	if code, _ := refresh(out["refresh_token"]); code != 400 {
		t.Errorf("after pausing all agents: %d", code)
	}
}

func TestConnectMetadata(t *testing.T) {
	a := newTestAPI(t)
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost:8443"+path, nil))
		return w.Code, w.Body.String()
	}
	if code, _ := get(serverMetadata); code != 404 {
		t.Errorf("feature off: %d", code)
	}
	a.enable("agents")
	if _, body := get(resourceMetadata + mcpPath); !strings.Contains(body, `"resource":"http://localhost:8443/api/mcp"`) {
		t.Error(body)
	}
	if _, body := get(serverMetadata); !strings.Contains(body, `"token_endpoint":"http://localhost:8443/api/oauth/token"`) || !strings.Contains(body, `["S256"]`) {
		t.Error(body)
	}
	w := (&robot{api: a, token: "x"}).send("tools/list", nil, nil)
	if got := w.Header().Get("WWW-Authenticate"); got != `Bearer resource_metadata="http://localhost:8443/.well-known/oauth-protected-resource/api/mcp"` {
		t.Error(got)
	}
}
