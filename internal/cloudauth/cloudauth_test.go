package cloudauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/validate"
)

var (
	google    = App{Kind: Google, ID: "1234-abc.apps.googleusercontent.com", Secret: "app-secret"}
	microsoft = App{Kind: Microsoft, ID: "3f1c0f5e-0000-4000-8000-000000000001", Secret: "app-secret"}
)

// fake answers for Google and Microsoft and remembers what it was asked.
type fake struct {
	status int
	body   string
	host   string
	path   string
	form   url.Values
	header http.Header
}

func (f *fake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.host, f.path, f.header = r.URL.Host, r.URL.RequestURI(), r.Header
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		f.form, _ = url.ParseQuery(string(raw))
	}
	w := httptest.NewRecorder()
	w.WriteHeader(f.status)
	_, _ = io.WriteString(w, f.body)
	return w.Result(), nil
}

func (f *fake) client() Client { return Client{HTTP: &http.Client{Transport: f}} }

func TestAuthURL(t *testing.T) {
	challenge := sha256.Sum256([]byte("verifier"))
	tenant := microsoft
	tenant.Tenant = "72f988bf-86f1-41af-91ab-2d7cd011db47"
	for name, c := range map[string]struct {
		app                    App
		start, redirect, scope string
	}{
		"google":    {google, "https://accounts.google.com/o/oauth2/v2/auth?", "http://127.0.0.1:53682/", "https://www.googleapis.com/auth/drive.file"},
		"microsoft": {microsoft, "https://login.microsoftonline.com/common/oauth2/v2.0/authorize?", "http://localhost:53682/", "Files.ReadWrite offline_access"},
		"tenant":    {tenant, "https://login.microsoftonline.com/72f988bf-86f1-41af-91ab-2d7cd011db47/oauth2/v2.0/authorize?", "http://localhost:53682/", "Files.ReadWrite offline_access"},
	} {
		address := c.app.AuthURL("the-state", "verifier")
		u, err := url.Parse(address)
		if err != nil || !strings.HasPrefix(address, c.start) {
			t.Fatal(name, address, err)
		}
		q := u.Query()
		for key, want := range map[string]string{
			"client_id": c.app.ID, "redirect_uri": c.redirect, "response_type": "code", "scope": c.scope, "state": "the-state",
			"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
		} {
			if q.Get(key) != want {
				t.Errorf("%s: %s is %q", name, key, q.Get(key))
			}
		}
		if strings.Contains(address, c.app.Secret) || strings.Contains(address, "=verifier") {
			t.Errorf("%s: a secret is in the address", name)
		}
	}
}

func TestReadAnswer(t *testing.T) {
	for address, want := range map[string]Answer{
		" http://127.0.0.1:53682/?state=s&code=4/0A%2Fb&scope=x \n":   {State: "s", Code: "4/0A/b"},
		"http://localhost:53682/?code=c&state=s&session_state=1#":     {State: "s", Code: "c"},
		"http://127.0.0.1:53682/?error=access_denied&state=s":         {State: "s", Refused: "access_denied"},
		"https://evil.test/?state=s&code=c":                           {},
		"http://127.0.0.1.evil.test/?state=s&code=c":                  {},
		"http://localhost@evil.test/?state=s&code=c":                  {},
		"http://127.0.0.1:53682/":                                     {},
		"http://127.0.0.1:53682/?code=c":                              {},
		"https://accounts.google.com/o/oauth2/v2/auth?state=s&code=c": {},
		"": {},
	} {
		got, err := ReadAnswer(address)
		var m Message
		if got != want || (err == nil) != (want != Answer{}) || err != nil && !errors.As(err, &m) {
			t.Errorf("%q: %+v, %v", address, got, err)
		}
	}
}

func TestExchange(t *testing.T) {
	const good = `{"access_token":"access","refresh_token":"refresh","token_type":"Bearer","expires_in":3599,"scope":"https://www.googleapis.com/auth/drive.file"}`
	f := &fake{status: 200, body: good}
	token, err := f.client().Exchange(t.Context(), google, "the-code", "the-verifier")
	if err != nil || validate.CloudToken(token) != nil || !strings.Contains(token, `"expiry":"`+time.Now().UTC().Format("2006-")) {
		t.Fatal(token, err)
	}
	if f.host != "oauth2.googleapis.com" || f.form.Get("code_verifier") != "the-verifier" || f.form.Get("client_secret") != "app-secret" || f.form.Get("redirect_uri") != google.RedirectURI() || f.form.Get("grant_type") != "authorization_code" {
		t.Fatalf("%s %v", f.host, f.form)
	}
	f.body = `{"access_token":"a","refresh_token":"r","token_type":"bearer","expires_in":1,"scope":"https://graph.microsoft.com/Files.ReadWrite https://graph.microsoft.com/User.Read"}`
	if _, err := f.client().Exchange(t.Context(), microsoft, "c", "v"); err != nil || f.host+f.path != "login.microsoftonline.com/common/oauth2/v2.0/token" {
		t.Fatal(f.host, f.path, err)
	}

	for name, c := range map[string]struct {
		status int
		body   string
		says   string
	}{
		"wrong secret":      {401, `{"error":"invalid_client","error_description":"SECRET DETAILS"}`, "client ID and secret"},
		"old code":          {400, `{"error":"invalid_grant"}`, "Start again"},
		"other error":       {400, `{"error":"temporarily_unavailable"}`, "temporarily_unavailable"},
		"hostile code":      {400, `{"error":"<script>alert(1)</script>"}`, "status 400"},
		"not JSON":          {200, `<html>`, "can't be read"},
		"page as error":     {502, `<html>SECRET DETAILS`, "status 502"},
		"redirect":          {302, ``, "status 302"},
		"box not ticked":    {200, strings.Replace(good, "drive.file", "openid", 1), "box ticked"},
		"no refresh token":  {200, strings.Replace(good, "refresh_token", "x", 1), "lasting access"},
		"no access token":   {200, strings.Replace(good, "access_token", "x", 1), "can't use"},
		"line break inside": {200, strings.Replace(good, `"access"`, `"a\ntype = local"`, 1), "can't use"},
		"other type":        {200, strings.Replace(good, "Bearer", "mac", 1), "unknown kind"},
		"endless":           {200, `{"access_token":"` + strings.Repeat("a", maxAnswer) + `"}`, "can't be read"},
	} {
		f := &fake{status: c.status, body: c.body}
		token, err := f.client().Exchange(t.Context(), google, "c", "v")
		var m Message
		if token != "" || !errors.As(err, &m) || !strings.Contains(m.Error(), c.says) || strings.Contains(m.Error(), "SECRET") {
			t.Errorf("%s: %q, %v", name, token, err)
		}
	}
}

func TestDrive(t *testing.T) {
	const token = `{"access_token":"the-access"}`
	f := &fake{status: 200, body: `{"user":{"permissionId":"0123"}}`}
	if id, kind, err := f.client().Drive(t.Context(), google, token); err != nil || id != "0123" || kind != "" || f.host != "www.googleapis.com" || f.header.Get("Authorization") != "Bearer the-access" {
		t.Error(id, kind, err, f.host)
	}
	f.body = `{"id":"b!x-y_z","driveType":"business"}`
	if id, kind, err := f.client().Drive(t.Context(), microsoft, token); err != nil || id != "b!x-y_z" || kind != "business" || f.host != "graph.microsoft.com" {
		t.Error(id, kind, err, f.host)
	}
	for name, c := range map[string]struct {
		app    App
		status int
		body   string
	}{
		"API is off":   {google, 403, `{}`},
		"no drive":     {microsoft, 404, `{}`},
		"no ID":        {google, 200, `{}`},
		"unknown kind": {microsoft, 200, `{"id":"x","driveType":"other"}`},
		"hostile ID":   {microsoft, 200, `{"id":"x\ntype = local","driveType":"personal"}`},
	} {
		f := &fake{status: c.status, body: c.body}
		var m Message
		if id, _, err := f.client().Drive(t.Context(), c.app, token); id != "" || !errors.As(err, &m) {
			t.Errorf("%s: %q, %v", name, id, err)
		}
	}
}

// The secrets must not follow a redirect to another host.
func TestNoRedirects(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed the redirect") }))
	defer other.Close()
	server := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer server.Close()
	r, err := http.NewRequestWithContext(context.Background(), http.MethodPost, server.URL, strings.NewReader("client_secret=x"))
	if err != nil {
		t.Fatal(err)
	}
	if status, err := (Client{}).do(google, r, &struct{}{}); err != nil || status != http.StatusTemporaryRedirect {
		t.Error(status, err)
	}
}
