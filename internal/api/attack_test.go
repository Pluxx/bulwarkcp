package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // what authenticator apps use
	"encoding/base32"
	"encoding/binary"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func codeAt(secret string, at time.Time) string {
	raw, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	mac := hmac.New(sha1.New, raw)
	_ = binary.Write(mac, binary.BigEndian, at.Unix()/30)
	sum := mac.Sum(nil)
	o := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[o:o+4])&0x7fffffff%1_000_000)
}

func TestSiteIDHasOneForm(t *testing.T) {
	a := newTestAPI(t)
	for i := range 10 {
		a.site(fmt.Sprintf("s%d", i+1))
	}
	dev := a.as(auth.RoleDeveloper, 8)
	for _, id := range []string{"10", "010", "0b1000", "0x8", "+8", "08", "8%20", "8x"} {
		if w := dev.do("GET", "/sites/"+id, nil); w.Code == 200 {
			t.Errorf("/sites/%s: %s", id, w.Body)
		}
	}
	dev.want(200, "", "GET", "/sites/8", nil)
}

// burst sends requests at once and counts how many were checked against the secret.
func burst(n int, send func(i int) int) int {
	var checked atomic.Int32
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if send(i) == 401 {
				checked.Add(1)
			}
		})
	}
	wg.Wait()
	return int(checked.Load())
}

func TestParallelGuesses(t *testing.T) {
	a := newTestAPI(t)
	owner := a.user(auth.RoleOwner)
	guess := func(email string) int {
		return burst(20, func(i int) int {
			return (&person{api: a}).do("POST", "/login", map[string]string{"email": email, "password": fmt.Sprintf("wrong password %d", i)}).Code
		})
	}
	known, unknown := guess(owner.Email), guess("nobody@example.com")
	if known > 5 || known != unknown {
		t.Fatalf("checked %d guesses for an account and %d for an unknown address", known, unknown)
	}
}

func TestSecondFactorGuesses(t *testing.T) {
	a := newTestAPI(t)
	p := a.as(auth.RoleOwner)
	secret := p.want(200, "", "POST", "/account/totp/begin", nil)["secret"].(string)
	code := codeAt(secret, time.Now())
	p.want(200, "", "POST", "/account/totp/confirm", map[string]string{"code": code})
	p.want(401, "invalid_login", "POST", "/reauth", map[string]string{"code": code}) // the setup already used it

	q := &person{api: a}
	q.csrf = q.want(200, "", "POST", "/login", map[string]string{"email": p.user.Email, "password": testPassword})["csrf"].(string)
	checked := burst(19, func(i int) int {
		return (&person{api: a, cookie: q.cookie, csrf: q.csrf}).do("POST", "/login/totp", map[string]string{"code": fmt.Sprintf("%06d", i)}).Code
	})
	if checked > 5 {
		t.Fatalf("%d codes checked", checked)
	}
	// The lock is for new sign-ins. The person who is signed in goes on working.
	p.want(200, "", "POST", "/reauth", map[string]string{"code": codeAt(secret, time.Now().Add(30*time.Second))})
	for range 5 {
		p.want(401, "invalid_login", "POST", "/reauth", map[string]string{"code": "000000"})
	}
	p.want(401, "signed_out", "POST", "/reauth", map[string]string{"code": "000000"})
	p.want(401, "signed_out", "GET", "/sites", nil)
}

func TestStrangersAreMetered(t *testing.T) {
	a := newTestAPI(t)
	stranger := &person{api: a}
	big := map[string]any{"response": map[string]any{"a": strings.Repeat("x", smallBody)}}
	stranger.want(413, "too_large", "POST", "/login/passkey/finish", big)
	for range anonymousAudits + 50 {
		stranger.do("POST", "/login/passkey/begin", nil)
	}
	var rows int
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM audit").Scan(&rows); err != nil || rows > anonymousAudits {
		t.Fatalf("%d audit rows, %v", rows, err)
	}
	if v := stranger.want(200, "", "GET", "/session", nil)["version"]; v != nil && v != "" {
		t.Fatalf("the version is public: %v", v)
	}
	viewer := a.as(auth.RoleViewer)
	for range loginsPerSource + 5 {
		viewer.do("POST", "/reauth/passkey/begin", nil)
	}
	stranger.want(200, "", "POST", "/login/passkey/begin", nil)
}

func TestOnlyStarterCancels(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("shop")
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper, site.ID)
	start := func(by db.User) string {
		id, err := jobs.Enqueue(t.Context(), a.Store.Queries, a.Box, jobs.Spec{Kind: "site.scan", SiteID: &site.ID, UserID: &by.ID})
		if err != nil {
			t.Fatal(err)
		}
		return "/jobs/" + itoa(int(id)) + "/cancel"
	}
	dev.want(403, "forbidden", "POST", start(admin.user), nil)
	dev.want(204, "", "POST", start(dev.user), nil)
	admin.want(204, "", "POST", start(dev.user), nil)
}

// The change of these is stored already: without the job, the panel and the server would differ.
func TestStoredChangesAreNotCanceled(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	for _, c := range []struct {
		kind, state string
		status      int
	}{
		{"site.create", "queued", 409}, {"site.apply", "running", 409}, {"site.purge", "queued", 409}, {"panel.apply", "queued", 409}, {"panel.apply", "running", 409}, {"database.create", "queued", 204}, {"site.ssh_keys", "running", 409},
		{"nginx.protocols", "queued", 409}, {"nginx.protocols", "running", 204}, {"cron.apply", "queued", 204}, {"stack.apply", "queued", 204}, {"stack.apply", "running", 204}, {"backup.run", "queued", 204}, {"site.apply", "done", 204},
	} {
		id, err := jobs.Enqueue(t.Context(), a.Store.Queries, a.Box, jobs.Spec{Kind: c.kind})
		if err != nil {
			t.Fatal(err)
		}
		a.exec("UPDATE jobs SET state = ?, finished_at = ? WHERE id = ?", c.state, flag(c.state == "done"), id)
		job := admin.want(200, "", "GET", "/jobs/"+itoa(int(id)), nil)["job"].(map[string]any)
		if job["cancelable"] != (c.status == 204 && c.state != "done") {
			t.Errorf("%s %s: cancelable is %v", c.state, c.kind, job["cancelable"])
		}
		if w := admin.do("POST", "/jobs/"+itoa(int(id))+"/cancel", nil); w.Code != c.status {
			t.Errorf("%s %s: %d %s", c.state, c.kind, w.Code, w.Body)
		}
		if c.status == 409 && a.number("SELECT count(*) FROM jobs WHERE id = ? AND state = ? AND cancel = 0", id, c.state) != 1 {
			t.Errorf("%s %s was canceled all the same", c.state, c.kind)
		}
		if after := admin.want(200, "", "GET", "/jobs/"+itoa(int(id)), nil)["job"].(map[string]any); c.status == 204 && after["cancelable"] != false {
			t.Errorf("%s %s can be canceled again", c.state, c.kind)
		}
	}
}

func TestStreamEndsWithItsAccess(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	id, token, err := a.Auth.NewAPIToken(t.Context(), owner.user.ID, nil, "ci", true, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.Auth.Bearer(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	if fresh, err := a.Auth.Refresh(t.Context(), p); err != nil || fresh == nil {
		t.Fatalf("valid token: %v %v", fresh, err)
	}
	if _, err := a.Store.DeleteToken(t.Context(), db.DeleteTokenParams{ID: id, UserID: owner.user.ID}); err != nil {
		t.Fatal(err)
	}
	if fresh, err := a.Auth.Refresh(t.Context(), p); err != nil || fresh != nil {
		t.Fatalf("a revoked token goes on: %v %v", fresh, err)
	}
	other := a.as(auth.RoleAdmin)
	if again, _, err := a.Auth.NewAPIToken(t.Context(), other.user.ID, nil, "ci", true, time.Hour); err != nil || again != id {
		t.Fatalf("the database doesn't reuse the ID %d, but gives %d: %v", id, again, err)
	}
	if fresh, err := a.Auth.Refresh(t.Context(), p); err != nil || fresh != nil {
		t.Fatalf("goes on as %+v: %v", fresh, err)
	}
	session, first, err := a.Auth.StartSession(t.Context(), owner.user, auth.StateFull, auth.Client{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p, err = a.Auth.Session(t.Context(), session, ""); err != nil || p == nil {
		t.Fatal(err)
	}
	if _, second, err := a.Auth.StartSession(t.Context(), other.user, auth.StateFull, auth.Client{}, &first); err != nil || second.ID != first.ID {
		t.Fatalf("session %d after %d: %v", second.ID, first.ID, err)
	}
	if fresh, err := a.Auth.Refresh(t.Context(), p); err != nil || fresh != nil {
		t.Fatalf("a closed session goes on as %+v: %v", fresh, err)
	}
}

func TestEnrollOnlyTheFirstFactor(t *testing.T) {
	a := newTestAPI(t)
	u := a.user(auth.RoleOwner)
	login := func() *person {
		p := &person{api: a, user: u}
		p.csrf = p.want(200, "", "POST", "/login", map[string]string{"email": u.Email, "password": testPassword})["csrf"].(string)
		return p
	}
	thief, owner := login(), login()
	secret := owner.want(200, "", "POST", "/account/totp/begin", nil)["secret"].(string)
	owner.want(200, "", "POST", "/account/totp/confirm", map[string]string{"code": codeAt(secret, time.Now())})
	thief.want(401, "signed_out", "POST", "/account/passkeys/begin", nil)
}

// Without the app, a passkey is the only second step: the codes that came with the app no longer count.
func TestRecoveryCodesEndWithTheApp(t *testing.T) {
	a := newTestAPI(t)
	u := a.user(auth.RoleOwner)
	p := &person{api: a, user: u}
	login := map[string]string{"email": u.Email, "password": testPassword}
	p.csrf = p.want(200, "", "POST", "/login", login)["csrf"].(string)
	secret := p.want(200, "", "POST", "/account/totp/begin", nil)["secret"].(string)
	codes := p.want(200, "", "POST", "/account/totp/confirm", map[string]string{"code": codeAt(secret, time.Now())})["codes"].([]any)
	p.csrf = p.want(200, "", "GET", "/session", nil)["csrf"].(string)
	a.passkey(u.ID)
	p.want(204, "", "DELETE", "/account/totp", nil)

	again := &person{api: a, user: u}
	info := again.want(200, "", "POST", "/login", login)
	again.csrf = info["csrf"].(string)
	if shown := info["user"].(map[string]any); info["state"] != "second_factor" || shown["passkeys"] != 1.0 || shown["email"] != "" {
		t.Errorf("the second step has to offer the passkey: %v", info)
	}
	again.want(401, "invalid_login", "POST", "/login/recovery", map[string]any{"code": codes[0]})
}

func TestRevokedInvite(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	link := owner.want(200, "", "POST", "/users/invite", map[string]any{"email": "wrong@example.com", "role": "admin"})["url"].(string)
	_, token, _ := strings.Cut(link, "#")
	token, _ = url.QueryUnescape(token)
	a.as(auth.RoleAdmin).want(403, "forbidden", "GET", "/invites", nil)
	w := owner.do("GET", "/invites", nil)
	var open []apigen.OpenInvite
	if err := json.Unmarshal(w.Body.Bytes(), &open); err != nil || len(open) != 1 || open[0].Email != "wrong@example.com" || strings.Contains(w.Body.String(), token) {
		t.Fatalf("%s %v", w.Body, err)
	}
	owner.want(204, "", "DELETE", "/invites/"+itoa(int(open[0].ID)), nil)
	owner.want(404, "not_found", "DELETE", "/invites/"+itoa(int(open[0].ID)), nil)
	if w := (&person{api: a}).do("POST", "/setup", map[string]string{"token": token, "name": "X", "email": "wrong@example.com", "password": testPassword}); w.Code < 400 {
		t.Fatalf("a revoked link still works: %s", w.Body)
	}
}
