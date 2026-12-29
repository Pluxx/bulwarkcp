package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const firefox = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"

func TestBrowserName(t *testing.T) {
	const webkit = " AppleWebKit/537.36 (KHTML, like Gecko) "
	for agent, want := range map[string]string{
		firefox: "Firefox on Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64)" + webkit + "Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0":                             "Edge on Windows",
		"Mozilla/5.0 (Linux; Android 16)" + webkit + "Chrome/140.0.0.0 Mobile Safari/537.36":                                              "Chrome on Android",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15":           "Safari on macOS",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/140.0 Mobile Safari/604.1": "Chrome on iPhone",
		"<b>https://evil.test</b>\nCall us": "An unknown browser on an unknown system", "": "An unknown browser on an unknown system",
	} {
		if got := browserName(agent); got != want {
			t.Errorf("%q: %q", agent, got)
		}
	}
}

func TestSignInAlerts(t *testing.T) {
	a := newTestAPI(t)
	open := func() int {
		return a.number("SELECT count(*) FROM alerts WHERE key LIKE 'new-browser:%' AND resolved_at = 0")
	}
	setting := func(key, value string) {
		t.Helper()
		if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: key, Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	setting(jobs.SettingOptional2FA, "1")

	// The browser that makes an account is known from then on.
	token, _, err := a.Auth.Invite(t.Context(), "", auth.RoleOwner, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	made := a.from("203.0.113.5", "/setup", fmt.Sprintf(`{"token":%q,"name":"Anna","email":"anna@example.com","password":%q}`, token, testPassword), nil)
	var device *http.Cookie
	for _, c := range made.Result().Cookies() {
		if c.Name == auth.DeviceCookieName(true) {
			device = c
		}
	}
	if made.Code != 200 || device == nil || open() != 0 {
		t.Fatalf("a new account: %d %s, cookie %v, %d alerts", made.Code, made.Body, device, open())
	}
	login := func(email string, device *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		w := a.from("203.0.113.5", "/login", fmt.Sprintf(`{"email":%q,"password":%q}`, email, testPassword), device)
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return w
	}
	if login("anna@example.com", device); open() != 0 {
		t.Fatal("an alert about a known browser")
	}
	setting(jobs.SettingSignInAlerts, "0")
	if login("anna@example.com", nil); open() != 0 {
		t.Fatal("an alert although they are off")
	}
	setting(jobs.SettingSignInAlerts, "1")
	dev, other := a.as(auth.RoleDeveloper), a.as(auth.RoleViewer)
	a.from("203.0.113.5", "/login", fmt.Sprintf(`{"email":%q,"password":"wrong"}`, dev.user.Email), nil)
	if open() != 0 {
		t.Fatal("an alert about a failed sign-in")
	}
	login(dev.user.Email, device) // known, but for another account
	login("anna@example.com", nil)
	if open() != 2 {
		t.Fatalf("%d alerts", open())
	}
	if mine := dev.list("/alerts?open=true"); len(mine) != 1 || mine[0]["severity"] != "info" || mine[0]["page"] != "/account" {
		t.Errorf("the person doesn't see it: %v", mine)
	}
	if theirs := other.list("/alerts?open=true"); len(theirs) != 0 {
		t.Errorf("a stranger sees %v", theirs)
	}

	// The second factor is what completes a sign-in.
	a.exec("UPDATE users SET totp_enabled = 1 WHERE id = ?", other.user.ID)
	if login(other.user.Email, nil); open() != 2 {
		t.Error("an alert about half a sign-in")
	}
}

func TestPanelAtAnAddress(t *testing.T) {
	a, _ := newSystemAPI(t)
	owner := a.as(auth.RoleOwner)
	save := func(changes map[string]any) (int, string) {
		t.Helper()
		body := map[string]any{"require_2fa": true, "acme_email": "", "acme_staging": false, "hostname": "", "panel_ips": []string{"0.0.0.0/0"}, "auto_security_updates": true, "report": "off", "server_ips": []string{"203.0.113.5", "2001:db8::5"}}
		maps.Copy(body, changes)
		w := owner.do("PUT", "/settings", body)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		field, _ := out["field"].(string)
		return w.Code, field
	}
	for hostname, field := range map[string]string{
		"203.0.113.6": "hostname", "10.0.0.5": "hostname", "127.0.0.1": "hostname", "100.64.0.1": "hostname", "0.0.0.0": "hostname", "fe80::1%eth0": "hostname", "203.0.113.5:443": "hostname",
		"[2001:db8::5]": "panel_ips", // from IPv4 only
	} {
		if code, got := save(map[string]any{"hostname": hostname}); code != 422 || got != field {
			t.Errorf("%s: %d %s", hostname, code, got)
		}
	}
	addPasskey := func(u db.User) {
		a.exec("INSERT INTO passkeys (user_id, credential_id, credential, name, created_at) VALUES (?, randomblob(8), '{}', 'key', 1)", u.ID)
	}
	dev := a.user(auth.RoleDeveloper)
	addPasskey(dev)
	a.exec("UPDATE users SET disabled = 1 WHERE id = ?", dev.ID) // somebody can enable it later
	if code, field := save(map[string]any{"hostname": "203.0.113.5"}); code != 422 || field != "hostname" {
		t.Errorf("somebody with a passkey only is locked out: %d %s", code, field)
	}
	a.exec("UPDATE users SET totp_enabled = 1 WHERE id = ?", dev.ID)
	if code, _ := save(map[string]any{"hostname": " [2001:0DB8::5] ", "panel_ips": []string{"::/0"}}); code != 200 {
		t.Fatalf("a fine address: %d", code)
	}
	if got := owner.want(200, "", "GET", "/settings", nil)["hostname"]; got != "2001:db8::5" {
		t.Errorf("saved as %v", got)
	}
	if code, _ := save(map[string]any{"hostname": "2001:db8::5", "panel_ips": []string{"::/0"}, "server_ips": []string{}}); code != 200 {
		t.Errorf("other settings can't be saved after the server moved: %d", code)
	}

	// From here on nobody may end up with a passkey as the only way in.
	owner.want(409, "passkey_unavailable", "POST", "/account/passkeys/begin", nil)
	addPasskey(owner.user)
	a.exec("UPDATE users SET totp_enabled = 1 WHERE id = ?", owner.user.ID)
	owner.want(409, "last_factor", "DELETE", "/account/totp", nil)

	a.exec("INSERT OR REPLACE INTO settings (key, value) VALUES ('hostname', '2001:db8::5')")
	at := func(host, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://localhost/api"+path, strings.NewReader("{}"))
		r.Host = host
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w
	}
	if w := at("[2001:db8::5]", "/login/passkey/begin"); w.Code != 409 || !strings.Contains(w.Body.String(), "passkey_unavailable") {
		t.Errorf("a passkey at an address: %d %s", w.Code, w.Body)
	}
	if w := at("[2001:db8::6]", "/login/passkey/begin"); w.Code != http.StatusMisdirectedRequest {
		t.Errorf("another address: %d", w.Code)
	}
}

// setup-link lets in only the address of whoever installs; that ends with the first account, but a list from the settings stays.
func TestSetupLimitEndsWithTheFirstAccount(t *testing.T) {
	const limit, chosen = `["198.51.100.7"]`, `["203.0.113.0/24"]`
	for _, c := range []struct{ now, want string }{{limit, `["0.0.0.0/0","::/0"]`}, {chosen, chosen}} {
		a := newTestAPI(t)
		for key, value := range map[string]string{jobs.SettingOptional2FA: "1", jobs.SettingSetupIPs: limit, jobs.SettingPanelIPs: c.now} {
			if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: key, Value: value}); err != nil {
				t.Fatal(err)
			}
		}
		token, _, err := a.Auth.Invite(t.Context(), "", auth.RoleOwner, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if w := a.from("198.51.100.7", "/setup", fmt.Sprintf(`{"token":%q,"name":"Anna","email":"anna@example.com","password":%q}`, token, testPassword), nil); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		got, err := a.Store.Setting(t.Context(), jobs.SettingPanelIPs)
		if err != nil || got != c.want {
			t.Errorf("%s became %s, %v", c.now, got, err)
		}
		if jobsMade := a.number("SELECT count(*) FROM jobs WHERE kind = 'panel.apply'"); (jobsMade == 1) != (c.now == limit) {
			t.Errorf("%s: %d jobs", c.now, jobsMade)
		}
	}
}
