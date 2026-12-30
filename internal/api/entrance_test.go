package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/entrance"
	"bulwarkcp/internal/jobs"
)

func TestSecretEntrance(t *testing.T) {
	a := newTestAPI(t)
	a.exec("INSERT INTO settings (key, value) VALUES (?, 'panel.example.com')", jobs.SettingHostname)
	ask := func(method, target string, change func(*http.Request)) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, "https://panel.example.com/", strings.NewReader("{}"))
		r.URL.Path = target
		r.Header.Set("X-Real-IP", "203.0.113.9")
		r.Header.Set("X-Forwarded-Proto", "https")
		if change != nil {
			change(r)
		}
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), trustKey{}, true)))
		return w
	}
	hidden := func(w *httptest.ResponseRecorder) bool {
		return w.Code == http.StatusNotFound && w.Header().Get("X-Accel-Redirect") == nothingPage && w.Body.String() == nothingHere
	}
	cookies := func(w *httptest.ResponseRecorder) (out []*http.Cookie) {
		for _, line := range w.Header().Values("Set-Cookie") {
			c, err := http.ParseSetCookie(line)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, c)
		}
		return out
	}
	if res := ask("GET", "/api/session", nil); res.Code != http.StatusOK {
		t.Fatalf("off: %d", res.Code)
	}
	secret, err := entrance.Renew(t.Context(), a.Store, a.Box)
	if err != nil || len(secret) != 20 {
		t.Fatal(secret, err)
	}
	var stored string
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT value FROM settings WHERE key = 'entrance'").Scan(&stored); err != nil || strings.Contains(stored, secret) {
		t.Fatalf("%q %v", stored, err)
	}
	for _, path := range []string{"/", "/login", "/healthz", "/api/session", "/api/login", "/_app/version.json", "/.env", "/api/mcp", "/.well-known/oauth-authorization-server", "/manifest.webmanifest", "/icons/app-192.png", "/icons/apple-touch.png", "/" + secret[:19], "/" + secret + "x", "/x/" + secret} {
		if res := ask("GET", path, nil); !hidden(res) || len(cookies(res)) != 0 {
			t.Errorf("%s: %d %v", path, res.Code, cookies(res))
		}
	}
	if !hidden(ask("POST", "/"+secret, nil)) || !hidden(ask("POST", "/api/login", nil)) {
		t.Error("a stranger can send something")
	}
	for _, token := range []string{"", "wrong"} {
		if !hidden(ask("GET", "/api/session", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) })) {
			t.Errorf("token %q shows the panel", token)
		}
	}

	var cookie *http.Cookie
	for path, want := range map[string]string{"": "/", "/": "/", "/setup": "/setup", "//elsewhere.example": "/elsewhere.example", `/\elsewhere.example`: "/%5Celsewhere.example", "/../..//x": "/x"} {
		res := ask("GET", "/"+secret+path, nil)
		if got := res.Header().Get("Location"); res.Code != http.StatusSeeOther || got != want || len(cookies(res)) != 1 {
			t.Fatalf("%q: %d %q", path, res.Code, got)
		}
		cookie = cookies(res)[0]
	}
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || strings.Contains(cookie.Value, secret) {
		t.Errorf("%+v", cookie)
	}
	with := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value}) }
	if res := ask("GET", "/api/session", with); res.Code != http.StatusOK || cookies(res)[0].Value != cookie.Value {
		t.Errorf("inside: %d, or the cookie runs out", res.Code)
	}
	if res := ask("GET", nothingPage, nil); res.Header().Get("X-Accel-Redirect") != "" {
		t.Error("an old nginx config would go in circles")
	}
	if !hidden(ask("GET", "/", func(r *http.Request) { r.Host = "other.example.com" })) {
		t.Error("another host name shows the panel")
	}

	// Those that can't open a page first.
	if !hidden(ask("POST", "/api/hooks/../login", nil)) {
		t.Error("a path around the webhooks shows that there is a panel")
	}
	if hidden(ask("POST", "/api/hooks/1", nil)) || !hidden(ask("GET", "/api/hooks/1", nil)) {
		t.Error("webhooks")
	}
	a.enable("agents")
	if hidden(ask("GET", "/.well-known/oauth-authorization-server", nil)) || hidden(ask("POST", "/api/mcp", nil)) {
		t.Error("AI apps can't connect")
	}
	for _, path := range []string{"/healthz", "/api/session"} { // the updater, on the same socket
		if res := ask("GET", path, func(r *http.Request) { r.Host = "localhost"; r.Header.Del("X-Real-IP") }); res.Code != http.StatusOK {
			t.Errorf("updater, %s: %d", path, res.Code)
		}
	}

	if _, err := entrance.Renew(t.Context(), a.Store, a.Box); err != nil {
		t.Fatal(err)
	}
	if !hidden(ask("GET", "/api/session", with)) || !hidden(ask("GET", "/"+secret, nil)) {
		t.Error("the old address still works")
	}
	a.exec("UPDATE settings SET value = 'damaged' WHERE key = 'entrance'")
	if !hidden(ask("GET", "/", nil)) {
		t.Error("a damaged setting shows the panel")
	}
}

func TestEntranceSetting(t *testing.T) {
	a := newTestAPI(t)
	a.exec("INSERT INTO settings (key, value) VALUES (?, 'panel.example.com')", jobs.SettingHostname)
	owner := a.as(auth.RoleOwner)
	if w := a.as(auth.RoleAdmin).do("GET", "/settings/entrance", nil); w.Code != http.StatusForbidden {
		t.Errorf("an admin reads it: %d", w.Code)
	}
	set := func(body map[string]any) (out apigen.Entrance) {
		t.Helper()
		w := owner.do("PUT", "/settings/entrance", body)
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return fromJSON[apigen.Entrance](w.Body.String())
	}
	first := set(map[string]any{"enabled": true})
	if !first.Enabled || !strings.HasPrefix(deref(first.URL), "https://panel.example.com/") {
		t.Fatalf("%+v", first)
	}
	if again := set(map[string]any{"enabled": true}); deref(again.URL) != deref(first.URL) {
		t.Error("switching on again changes the address")
	}
	if renewed := set(map[string]any{"enabled": true, "renew": true}); deref(renewed.URL) == deref(first.URL) {
		t.Error("not renewed")
	}
	if n := a.number("SELECT count(*) FROM audit WHERE detail LIKE '%' || ? || '%'", strings.TrimPrefix(deref(first.URL), "https://panel.example.com/")); n != 0 {
		t.Error("the audit log holds the address")
	}
	a.exec("INSERT OR REPLACE INTO settings (key, value) VALUES (?, '0')", jobs.SettingConfirmActions)
	a.unconfirm()
	if w := owner.do("PUT", "/settings/entrance", map[string]any{"enabled": false}); w.Code != http.StatusForbidden {
		t.Errorf("without a confirmation: %d", w.Code)
	}
}
