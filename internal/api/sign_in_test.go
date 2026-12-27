package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

// from sends a request through nginx from a browser that may have signed in before.
func (a *testAPI) from(ip, path, body string, device *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "http://localhost/api"+path, strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), trustKey{}, true))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Real-IP", ip)
	r.Header.Set("X-Forwarded-Proto", "https")
	if device != nil {
		r.AddCookie(device)
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w
}

func (a *testAPI) device(u db.User) *http.Cookie {
	a.t.Helper()
	c, err := a.Auth.DeviceCookie(u, true)
	if err != nil {
		a.t.Fatal(err)
	}
	return c
}

func TestFloodOfSignInsKeepsKnownBrowsersIn(t *testing.T) {
	a := newTestAPI(t)
	owner, gone := a.user(auth.RoleOwner), a.user(auth.RoleAdmin)
	login := fmt.Sprintf(`{"email":%q,"password":%q}`, owner.Email, testPassword)
	disabled := a.device(gone)
	a.exec("UPDATE users SET disabled = 1 WHERE id = ?", gone.ID)
	known := a.device(owner)
	for i := range loginsPerListener { // from 15 sources
		if w := a.from(fmt.Sprintf("203.0.113.%d", i/loginsPerSource), "/login/passkey/begin", "", nil); w.Code != 200 {
			t.Fatalf("passkey %d: %d %s", i, w.Code, w.Body)
		}
		a.logins.allow("all:proxy", loginsPerListener)
	}
	for name, c := range map[string]struct {
		device *http.Cookie
		want   int
	}{
		"unknown": {nil, 429}, "forged": {&http.Cookie{Name: known.Name, Value: known.Value[:len(known.Value)-4] + "AAAA"}, 429}, "of a disabled account": {disabled, 429}, "known": {known, 200},
	} {
		if w := a.from("198.51.100.1", "/login", login, c.device); w.Code != c.want {
			t.Errorf("%s browser: %d %s", name, w.Code, w.Body)
		}
	}
	if w := a.from("198.51.100.1", "/login/passkey/begin", "", nil); w.Code != 200 {
		t.Errorf("passkey from elsewhere: %d", w.Code)
	}
	if w := a.from("203.0.113.1", "/login/passkey/begin", "", nil); w.Code != 429 {
		t.Errorf("a source has no limit for passkeys: %d", w.Code)
	}

	// Browsers have limits as well, alone and together.
	refused := func(device *http.Cookie, tries int) (n int) {
		for range tries {
			if a.from("198.51.100.1", "/login/passkey/begin", "", device).Code == 429 {
				n++
			}
		}
		return n
	}
	if n := refused(known, loginsPerSource); n != 1 { // it signed in once
		t.Errorf("%d refused", n)
	}
	total := 0
	for range 4 {
		total += refused(a.device(owner), loginsPerSource)
	}
	if want := 5*loginsPerSource - loginsPerAccount; total != want {
		t.Errorf("many browsers of one account: %d refused, want %d", total, want)
	}
}

func TestDisabledAccountKeepsNoAccess(t *testing.T) {
	a := newTestAPI(t)
	owner, dev := a.as(auth.RoleOwner), a.as(auth.RoleDeveloper)
	agent, err := a.Store.CreateAgent(t.Context(), db.CreateAgentParams{Name: "bot", OwnerID: owner.user.ID, Policy: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []*int64{nil, &agent} {
		if _, _, err := a.Auth.NewAPIToken(t.Context(), dev.user.ID, id, "x", true, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Store.CreateAgentConnection(t.Context(), db.CreateAgentConnectionParams{AgentID: agent, UserID: dev.user.ID, CodeHash: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/users/%d", dev.user.ID)
	left := func() int {
		return a.number("SELECT (SELECT count(*) FROM api_tokens) + (SELECT count(*) FROM agent_connections) + (SELECT count(*) FROM sessions WHERE user_id = ?)", dev.user.ID)
	}
	body := map[string]any{"role": "viewer", "disabled": false, "site_ids": []int64{}}
	owner.want(204, "", "PUT", path, body)
	if n := left(); n != 4 {
		t.Fatalf("a new role ends access: %d of 4 left", n)
	}
	body["disabled"] = true
	owner.want(204, "", "PUT", path, body)
	if n := left(); n != 0 {
		t.Errorf("%d ways in come back when the account is enabled", n)
	}
}

func TestStrangersCantHideFailedSignIns(t *testing.T) {
	a := newTestAPI(t)
	owner := a.user(auth.RoleOwner)
	count := func(where string) int { return a.number("SELECT count(*) FROM audit WHERE " + where) }
	stranger := &person{api: a}
	for range anonymousAudits + 7 {
		stranger.do("POST", "/logout", nil)
		stranger.do("POST", "/login/passkey/begin", nil)
	}
	if count("action = 'Logout'") != 0 || count("TRUE") != anonymousAudits {
		t.Fatalf("%d rows, %d of them about nobody signing out", count("TRUE"), count("action = 'Logout'"))
	}
	login := map[string]string{"email": owner.Email, "password": "wrong"}
	stranger.want(401, "", "POST", "/login", login)
	if count("action = 'Login' AND ok = 0") != 1 {
		t.Error("the failed sign-in is hidden")
	}
	for range anonymousAudits {
		a.audits.allow("sign-ins", anonymousAudits)
	}
	stranger.do("POST", "/login", map[string]string{"email": "nobody@example.com", "password": "wrong"})
	login["password"] = testPassword
	stranger.csrf = stranger.want(200, "", "POST", "/login", login)["csrf"].(string)
	if count("action = 'Login' AND ok = 1") != 1 {
		t.Error("the sign-in that worked is hidden")
	}
	stranger.want(204, "", "POST", "/logout", nil)
	if count("action = 'Logout'") != 1 {
		t.Error("a real sign-out is missing")
	}
	a.recordDropped()
	a.recordDropped()
	if count("action = 'audit-entries-dropped'") != 1 || count("json_extract(detail, '$.dropped') = 8") != 1 {
		t.Error("nothing tells of the 8 dropped entries, or twice")
	}
}

func TestWrongCodesReachTheOwner(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	secret := owner.want(200, "", "POST", "/account/totp/begin", nil)["secret"].(string)
	owner.want(200, "", "POST", "/account/totp/confirm", map[string]string{"code": codeAt(secret, time.Now())})
	login := fmt.Sprintf(`{"email":%q,"password":%q}`, owner.user.Email, testPassword)
	guess := func(failures int) int {
		t.Helper()
		a.exec("UPDATE users SET code_failures = ?, codes_locked_until = 0", failures)
		w := a.from("203.0.113.1", "/login", login, nil)
		var info struct{ Csrf string }
		if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		r := httptest.NewRequest(http.MethodPost, "http://localhost/api/login/totp", strings.NewReader(`{"code":"000000"}`))
		r = r.WithContext(context.WithValue(r.Context(), trustKey{}, true))
		for k, v := range map[string]string{"Content-Type": "application/json", "X-Real-IP": "203.0.113.1", "X-Forwarded-Proto": "https", "X-CSRF-Token": info.Csrf} {
			r.Header.Set(k, v)
		}
		r.AddCookie(w.Result().Cookies()[0])
		answer := httptest.NewRecorder()
		a.h.ServeHTTP(answer, r)
		return answer.Code
	}
	open := func() int { return a.number("SELECT count(*) FROM alerts WHERE resolved_at = 0") }
	if code := guess(8); code != 401 || open() != 0 {
		t.Fatalf("wrong code 9: %d, %d alerts", code, open())
	}
	for range 2 {
		if code := guess(9); code != 401 || open() != 1 {
			t.Fatalf("wrong code 10: %d, %d alerts", code, open())
		}
	}
	owner.want(204, "", "PUT", "/account/password", map[string]any{"current": testPassword, "new": "Another-long-password-1"})
	if open() != 0 || a.number("SELECT code_failures FROM users") != 0 {
		t.Error("the alert and the lock outlive the password")
	}

	// Who may close the alert of their own account must not flood the channels with it.
	sent := func() int { return a.number("SELECT count(*) FROM jobs WHERE kind = 'alert.notify'") }
	a.exec("INSERT INTO channels (name, kind, config_enc) VALUES ('x', 'webhook', x'')")
	before := sent()
	a.exec("UPDATE alerts SET notified = 1")
	login = strings.Replace(login, testPassword, "Another-long-password-1", 1)
	if guess(9); open() != 1 || sent() != before {
		t.Errorf("again on the same day: %d open, %d new messages", open(), sent()-before)
	}
	a.exec("UPDATE alerts SET cause = '1' WHERE cause != ''")
	if guess(9); open() != 1 || sent() != before+1 {
		t.Errorf("a day later: %d open, %d new messages", open(), sent()-before)
	}
}

func TestPeopleSeeTheGuessingOfTheirOwnCodes(t *testing.T) {
	a := newTestAPI(t)
	owner, dev, other := a.as(auth.RoleOwner), a.as(auth.RoleDeveloper), a.as(auth.RoleCustomer)
	a.exec("INSERT INTO alerts (key, severity, title, detail, opened_at) VALUES (?, 'critical', 'codes', '', 1)", auth.GuessAlertKey(dev.user.ID))
	for _, c := range []struct {
		who  *person
		want string
	}{{owner, `/users`}, {dev, `/account`}, {other, ``}} {
		body := c.who.do("GET", "/alerts", nil).Body.String()
		if strings.Contains(body, "codes") != (c.want != "") || !strings.Contains(body, c.want) {
			t.Errorf("%s sees %s", c.who.user.Email, body)
		}
	}
}

// Whoever collects cookies of known browsers must not push others out of the lists.
func TestManyBrowsersCrowdNobodyOut(t *testing.T) {
	a := newTestAPI(t)
	owner, viewer := a.as(auth.RoleOwner), a.user(auth.RoleViewer)
	mine, stolen := a.device(viewer), a.device(viewer)
	begin := func(device *http.Cookie) int { return a.from("203.0.113.1", "/login/passkey/begin", "", device).Code }
	for range 5 * loginsPerSource {
		begin(stolen)
	}
	if code := begin(mine); code != 200 {
		t.Errorf("one browser uses up the limit of the others: %d", code)
	}
	for range 2 * loginsPerAccount {
		begin(a.device(viewer))
	}
	if n := len(a.devices.counts); n > loginsPerAccount {
		t.Errorf("one account fills %d places", n)
	}
	for i := range limiterKeys + 1 {
		a.devices.allow(fmt.Sprint("x", i), 1)
	}
	login := fmt.Sprintf(`{"email":%q,"password":%q}`, owner.user.Email, testPassword)
	if w := a.from("198.51.100.1", "/login", login, nil); w.Code != 200 {
		t.Errorf("an unknown browser: %d", w.Code)
	}
	if w := a.visit("", "/login", login); w.Code != 200 {
		t.Errorf("the tunnel: %d", w.Code)
	}
	owner.want(200, "", "POST", "/reauth", map[string]string{"password": testPassword})
}

func TestOneNetworkKeepsNobodyFromPasskeys(t *testing.T) {
	a := newTestAPI(t)
	begin := func(ip string) int { return a.from(ip, "/login/passkey/begin", "", nil).Code }
	for i := range loginsPerNetwork {
		if code := begin(fmt.Sprintf("2001:db8:0:%x::1", i)); code != 200 {
			t.Fatalf("source %d: %d", i, code)
		}
	}
	if code := begin("2001:db8:0:ffff::1"); code != 429 {
		t.Errorf("a /48 has no limit: %d", code)
	}
	if n := len(a.passkeys.counts); n != loginsPerNetwork+1 {
		t.Errorf("a /48 takes %d places", n)
	}
	if code := begin("2001:db8:1::1"); code != 200 {
		t.Errorf("another network: %d", code)
	}
	for i := range limiterKeys + 1 {
		a.passkeys.allow(fmt.Sprint("x", i), 1)
		a.sources.allow(fmt.Sprint("x", i), 1)
	}
	for _, ip := range []string{"198.51.100.1", "2001:db8:2::1"} {
		if code := begin(ip); code != 200 {
			t.Errorf("passkey from %s while the list is full: %d", ip, code)
		}
		if w := a.from(ip, "/login", `{"email":"a@example.com","password":"x"}`, nil); w.Code != 429 {
			t.Errorf("password from %s while the list is full: %d", ip, w.Code)
		}
	}
}

// The attacker has the password and hopes that somebody resets the second factor.
func TestResetNeedsANewPasswordWhileCodesAreGuessed(t *testing.T) {
	a := newTestAPI(t)
	owner, dev := a.as(auth.RoleOwner), a.as(auth.RoleDeveloper)
	a.passkey(dev.user.ID)
	path := fmt.Sprintf("/users/%d", dev.user.ID)
	left := func() int { return a.number("SELECT count(*) FROM passkeys") }

	a.exec("UPDATE users SET code_failures = 10 WHERE id = ?", dev.user.ID)
	owner.want(409, "password_known", "DELETE", path+"/second-factor", nil)
	a.exec("UPDATE users SET code_failures = 0")
	a.exec("INSERT INTO alerts (key, severity, title, detail, opened_at) VALUES (?, 'critical', 'codes', '', 1)", auth.GuessAlertKey(dev.user.ID))
	for _, disabled := range []bool{true, false} {
		owner.want(204, "", "PUT", path, map[string]any{"role": "developer", "disabled": disabled, "site_ids": []int64{}})
	}
	owner.want(409, "password_known", "DELETE", path+"/second-factor", nil)
	if left() != 1 {
		t.Fatal("the second factor is gone")
	}

	again := &person{api: a}
	token, session, err := a.Auth.StartSession(t.Context(), dev.user, auth.StateFull, auth.Client{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	again.cookie, again.csrf = auth.Cookie(token, false), session.Csrf
	again.want(204, "", "PUT", "/account/password", map[string]any{"current": testPassword, "new": "Another-long-password-1"})
	owner.want(204, "", "DELETE", path+"/second-factor", nil)
	if left() != 0 {
		t.Error("nothing was reset")
	}
	owner.want(404, "not_found", "DELETE", "/users/999/second-factor", nil)
}

func TestJunkPasskeysDontHideGuessedPasswords(t *testing.T) {
	a := newTestAPI(t)
	stranger := &person{api: a}
	for range anonymousAudits + 5 {
		stranger.want(401, "", "POST", "/login/passkey/finish", map[string]any{"response": map[string]any{}})
	}
	stranger.want(401, "", "POST", "/login", map[string]string{"email": "a@example.com", "password": "wrong"})
	if n := a.number("SELECT count(*) FROM audit WHERE action = 'Login'"); n != 1 {
		t.Error("the failed sign-in is hidden")
	}
	if n := a.number("SELECT count(*) FROM audit WHERE action = 'LoginPasskeyFinish'"); n != anonymousAudits {
		t.Errorf("%d entries about passkeys", n)
	}
}

func TestPasswordIsEnoughWhenTheOwnerSaysSo(t *testing.T) {
	a := newTestAPI(t)
	user := a.user(auth.RoleOwner)
	signIn := func(want string) *person {
		p := &person{api: a, user: user}
		info := p.want(200, "", "POST", "/login", map[string]string{"email": user.Email, "password": testPassword})
		if info["state"] != want {
			t.Fatalf("signed in as %v, want %s", info["state"], want)
		}
		p.csrf, _ = info["csrf"].(string)
		return p
	}
	signIn(auth.StateEnroll).want(401, "", "GET", "/users", nil)
	a.exec("INSERT INTO settings (key, value) VALUES ('second_factor_optional', '1')")
	owner := signIn(auth.StateFull)
	owner.want(200, "", "GET", "/users", nil)
	a.exec("UPDATE sessions SET reauth_at = 1")
	owner.want(403, "reauth_required", "POST", "/account/tokens", map[string]any{"name": "x", "role": "viewer"})
	owner.want(401, "", "POST", "/reauth", map[string]string{"password": "wrong password"})
	owner.want(200, "", "POST", "/reauth", map[string]string{"password": testPassword})

	// Who has a factor is asked for it anyway, and may remove the last one.
	a.passkey(user.ID)
	signIn(auth.StateSecondFactor)
	owner.want(403, "passkey_required", "POST", "/reauth", map[string]string{"password": testPassword})
	owner.want(204, "", "DELETE", "/account/passkeys/1", nil)
	signIn(auth.StateFull)
	a.exec("UPDATE settings SET value = '0' WHERE key = 'second_factor_optional'")
	signIn(auth.StateEnroll)
}

func TestFailedSignInsAreReported(t *testing.T) {
	a := newTestAPI(t)
	owner := a.user(auth.RoleOwner)
	var log bytes.Buffer
	a.Log = slog.New(slog.NewTextHandler(&log, nil))
	body := func(password string) string { return fmt.Sprintf(`{"email":%q,"password":%q}`, owner.Email, password) }
	for _, c := range []struct {
		name, ip, password string
		device             *http.Cookie
		want               string
	}{
		{"wrong", "203.0.113.1", "wrong", nil, `level=INFO msg="sign-in failed" address=203.0.113.1` + "\n"},
		{"IPv6", "2001:db8::1", "wrong", nil, `msg="sign-in failed" address=2001:db8::1` + "\n"},
		{"right", "203.0.113.1", testPassword, nil, ""},
		{"known browser", "203.0.113.1", "wrong", a.device(owner), ""},
		{"load balancer", "10.0.0.7", "wrong", nil, ""},
		{"no address", "x address=198.51.100.1", "wrong", nil, ""},
	} {
		log.Reset()
		a.from(c.ip, "/login", body(c.password), c.device)
		if got := log.String(); (c.want == "") == strings.Contains(got, "sign-in failed") || !strings.HasSuffix(got, c.want) {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	log.Reset()
	a.as(auth.RoleViewer) // over the loopback port, whose address says nothing
	if strings.Contains(log.String(), "sign-in failed") {
		t.Error(log.String())
	}
}

func TestEmailMinutesBelongToTheAccount(t *testing.T) {
	a := newTestAPI(t)
	viewer, other := a.as(auth.RoleViewer), a.as(auth.RoleAdmin)
	for minutes, code := range map[int]int{0: 422, 11: 422, 10: 204} {
		viewer.want(code, map[bool]string{true: "invalid"}[code == 422], "PUT", "/account/display", map[string]any{"email_minutes": minutes})
	}
	if got := viewer.want(200, "", "GET", "/session", nil); got["email_minutes"] != 10.0 {
		t.Error(got["email_minutes"])
	}
	if got := other.want(200, "", "GET", "/session", nil); got["email_minutes"] != 5.0 {
		t.Error("another account:", got["email_minutes"])
	}
}
