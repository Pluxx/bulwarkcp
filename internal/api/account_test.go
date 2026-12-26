package api

import (
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/store/db"
)

func (a *testAPI) passkey(userID int64) {
	a.t.Helper()
	if _, err := a.Store.CreatePasskey(a.t.Context(), db.CreatePasskeyParams{UserID: userID, CredentialID: []byte("x"), Credential: "{}", Name: "key"}); err != nil {
		a.t.Fatal(err)
	}
}

func TestPasskeyAccountsConfirmWithIt(t *testing.T) {
	a := newTestAPI(t)
	owner := a.as(auth.RoleOwner)
	a.passkey(owner.user.ID)
	a.exec("UPDATE sessions SET reauth_at = 1")
	owner.want(403, "passkey_required", "POST", "/reauth", map[string]string{"password": testPassword})
	owner.want(403, "reauth_required", "POST", "/users/invite", map[string]any{"email": "a@example.com", "role": "viewer"})
}

func TestTokensEndWithTheCredentials(t *testing.T) {
	a := newTestAPI(t)
	owner, viewer := a.as(auth.RoleOwner), a.as(auth.RoleViewer)
	tokens := func(p *person) int { return len(p.list("/account/tokens")) }
	add := func(p *person) {
		t.Helper()
		if _, _, err := a.Auth.NewAPIToken(t.Context(), p.user.ID, nil, "ci", false, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	add(owner)
	add(viewer)
	const next = "Another-good-password-1"
	changed := viewer.do("PUT", "/account/password", map[string]any{"current": testPassword, "new": next, "delete_tokens": false})
	if changed.Code != 204 || !strings.Contains(changed.Header().Get("Set-Cookie"), auth.DeviceCookieName(false)+"=") {
		t.Errorf("the browser isn't known any more after a new password: %d %v", changed.Code, changed.Header())
	}
	if tokens(viewer) != 1 {
		t.Error("a token to keep is gone")
	}
	viewer.want(204, "", "PUT", "/account/password", map[string]any{"current": next, "new": testPassword})
	if tokens(viewer) != 0 {
		t.Error("the token survives a new password")
	}
	add(viewer)
	owner.want(204, "", "DELETE", "/users/"+itoa(int(viewer.user.ID))+"/second-factor", nil)
	if n := a.number("SELECT count(*) FROM api_tokens"); n != 1 || tokens(owner) != 1 {
		t.Errorf("%d tokens after the reset", n)
	}
}

func TestFewerBackupsNeedConfirmation(t *testing.T) {
	a, _ := newStackAPI(t) // its agent finds no backups
	site, target := a.site("shop"), a.target("box", "local:main")
	dev := a.as(auth.RoleDeveloper, site.ID)
	path := sitePathOf(site, "/backup-plan")
	plan := func(daily, weekly, monthly int, on bool) map[string]any {
		return map[string]any{"target_id": target, "hour": 3, "keep_daily": daily, "keep_weekly": weekly, "keep_monthly": monthly, "enabled": on}
	}
	a.exec("UPDATE sessions SET reauth_at = 1")
	dev.want(200, "", "PUT", path, plan(7, 4, 6, true)) // the first plan, and one that keeps more
	dev.want(200, "", "PUT", path, plan(8, 4, 6, true))
	for _, less := range []map[string]any{plan(7, 4, 6, true), plan(8, 3, 6, true), plan(80, 4, 0, true), plan(8, 4, 6, false)} {
		dev.want(403, "reauth_required", "PUT", path, less)
	}
	_, token, err := a.Auth.NewAPIToken(t.Context(), dev.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ci := &person{api: a, header: map[string][]string{"Authorization": {"Bearer " + token}}}
	ci.want(403, "browser_only", "PUT", path, plan(1, 0, 0, false))
	dev.want(200, "", "POST", "/reauth", map[string]string{"password": testPassword})
	dev.want(200, "", "PUT", path, plan(1, 0, 0, false))
	if permissions["SetBackupPlan"].Tier != "" {
		t.Error("the plan is offered to AI")
	}
}

func TestNamesAreShownAsTheyAre(t *testing.T) {
	for name, ok := range map[string]bool{
		"Laptop (Büro) 🔑": true, strings.Repeat("ü", 60): true, strings.Repeat("a", 61): false, "a\nb": false, "a\tb": false, "a\x00": false, "a\u202eb": false, "a\x1b[2J": false, "\xff": false,
	} {
		if err := checkName(name); (err == nil) != ok {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, bad := range [][2]string{{"Anna https://evil.test", "a@example.com"}, {"WWW.evil", "a@example.com"}, {"evil.test/x", "a@example.com"}, {"a\u202eb", "a@example.com"}, {"Anna", "a\u202e@example.com"}} {
		if checkAccount(bad[0], bad[1]) == nil {
			t.Errorf("an account %q", bad)
		}
	}
	if err := checkAccount("J.Smith (St. Clair)", "a@example.com"); err != nil {
		t.Error(err)
	}
	a := newTestAPI(t)
	site := a.site("shop")
	dev := a.as(auth.RoleDeveloper, site.ID)
	dev.want(422, "invalid", "POST", sitePathOf(site, "/cron"), map[string]any{"name": "a\nb", "schedule": "daily", "command": []string{"true"}, "timeout_s": 60, "enabled": true})
	dev.want(422, "invalid", "POST", sitePathOf(site, "/ssh-keys"), map[string]any{"name": "a\x1bb", "public_key": "ssh-ed25519 AAAA"})
}

func TestDNSAccountsStayHiddenFromDevelopers(t *testing.T) {
	a := newTestAPI(t)
	site := a.site("shop")
	if _, err := a.Store.CreateDNSAccount(t.Context(), db.CreateDNSAccountParams{Name: "hidden-account", Provider: "cloudflare", CredentialsEnc: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	shown := func(role auth.Role, id string) string {
		p, err := a.Auth.PrincipalFor(t.Context(), a.user(role, site.ID).ID)
		if err != nil {
			t.Fatal(err)
		}
		args, err := decodeArgs([]byte(`{"dns_account_id":` + id + `}`))
		if err != nil {
			t.Fatal(err)
		}
		if err := a.nameIDs(toolCaller{who: p, base: &request{}}.as(t.Context()), args); err != nil {
			return err.Error()
		}
		return toJSON(args["dns_account_id"])
	}
	if got := shown(auth.RoleDeveloper, "1"); got != "1" {
		t.Errorf("a developer sees %s", got)
	}
	if got := shown(auth.RoleAdmin, "1"); !strings.Contains(got, "hidden-account") {
		t.Errorf("an admin sees %s", got)
	}
}
