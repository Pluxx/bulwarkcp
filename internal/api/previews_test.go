package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

func gitBody(more map[string]any) map[string]any {
	body := map[string]any{"repository": "https://github.com/a/b", "ref": "main", "build": []string{}, "shared": []string{}, "keep": 3}
	for k, v := range more {
		body[k] = v
	}
	return body
}

func previewRules(change ...any) map[string]any {
	rules := map[string]any{"enabled": true, "domain": "preview.shop.test", "keep_days": 14, "max": 5, "databases": false}
	for i := 0; i < len(change); i += 2 {
		rules[change[i].(string)] = change[i+1]
	}
	return map[string]any{"previews": rules}
}

// push sends a signed event.
func (a *testAPI) push(site db.Site, secret, body string) int {
	a.t.Helper()
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	r := httptest.NewRequest(http.MethodPost, "http://localhost/api/hooks/"+itoa(int(site.ID)), strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w.Code
}

func (a *testAPI) previews(p *person, site db.Site) (out []map[string]any) {
	a.t.Helper()
	if err := json.Unmarshal(p.do("GET", sitePathOf(site, "/previews"), nil).Body.Bytes(), &out); err != nil {
		a.t.Fatal(err)
	}
	return out
}

func branchPush(branch string) string { return `{"ref":"refs/heads/` + branch + `","after":"da15"}` }

func TestPushedRefs(t *testing.T) {
	refs := func(name string, gone bool, commit string) []pushedRef { return []pushedRef{{name, gone, commit}} }
	const dev = "refs/heads/dev"
	for name, c := range map[string]struct {
		body string
		want []pushedRef
	}{
		"push":              {`{"ref":"refs/heads/dev","after":"da15"}`, refs(dev, false, "da15")},
		"github deleted":    {`{"ref":"refs/heads/dev","deleted":true,"after":"0000"}`, refs(dev, true, "0000")},
		"gitlab deleted":    {`{"ref":"refs/heads/dev","after":"0000000000"}`, refs(dev, true, "0000000000")},
		"gitea delete":      {`{"ref":"dev","ref_type":"branch","pusher_type":"user"}`, refs(dev, true, "")},
		"github create":     {`{"ref":"dev","ref_type":"branch","pusher_type":"user","master_branch":"main"}`, refs("dev", false, "")},
		"gitea create":      {`{"ref":"dev","ref_type":"branch","sha":"da15"}`, refs("dev", false, "")},
		"deleted tag":       {`{"ref":"dev","ref_type":"tag","pusher_type":"user"}`, refs("refs/tags/dev", true, "")},
		"bitbucket":         {`{"push":{"changes":[{"new":{"type":"branch","name":"dev","target":{"hash":"da15"}}}]}}`, refs(dev, false, "da15")},
		"bitbucket deleted": {`{"push":{"changes":[{"old":{"type":"branch","name":"dev"},"new":null}]}}`, refs(dev, true, "")},
		"pull request":      {`{"action":"opened","pull_request":{"head":{"ref":"dev"}}}`, nil},
		"merge request":     {`{"object_kind":"merge_request","object_attributes":{"source_branch":"dev"}}`, nil},
		"nonsense":          {`[1]`, nil},
	} {
		if got := pushedRefs([]byte(c.body)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	many := `{"push":{"changes":[` + strings.TrimSuffix(strings.Repeat(`{"new":{"type":"branch","name":"dev"}},`, 500), ",") + `]}}`
	if n := len(pushedRefs([]byte(many))); n != maxPushedRefs {
		t.Errorf("%d branches of one event", n)
	}
}

func TestPreviewSettingsAreForAdmins(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site, taken := a.site("shop"), a.site("taken")
	if err := a.Store.AddSiteDomain(t.Context(), db.AddSiteDomainParams{Domain: "taken.test", SiteID: taken.ID}); err != nil {
		t.Fatal(err)
	}
	dev, admin := a.as(auth.RoleDeveloper, site.ID), a.as(auth.RoleAdmin)
	put := func(p *person, status int, more map[string]any) map[string]any {
		t.Helper()
		return p.want(status, "", "PUT", sitePathOf(site, "/git"), gitBody(more))
	}
	put(dev, 403, previewRules())
	put(admin, 200, previewRules())
	got := put(dev, 200, map[string]any{"check_path": "/en/start"})
	if got["check_path"] != "/en/start" || got["previews"].(map[string]any)["enabled"] != true {
		t.Errorf("kept: %v", got)
	}
	put(dev, 200, previewRules()) // the same again
	put(dev, 403, previewRules("databases", true))
	if got = put(dev, 200, nil); got["check_path"] != "/en/start" {
		t.Error("a missing path deleted the stored one")
	}
	for _, path := range []string{"en", "//bank.test/", "/a b", "/a#b", `/\bank.test`, "https://bank.test/", "/%zz", "/ä", "/" + strings.Repeat("a", 600)} {
		put(dev, 422, map[string]any{"check_path": path})
	}
	for _, change := range [][]any{{"domain", ""}, {"domain", "*.shop.test"}, {"domain", "taken.test"}, {"domain", "a b"}, {"keep_days", 0}, {"keep_days", 91}, {"max", 0}, {"max", 21}} {
		put(admin, 422, previewRules(change...))
	}
	copied, err := a.Store.CreateSite(t.Context(), db.CreateSiteParams{Name: "stage", Config: `{"kind":"static","domains":["stage.test"]}`, ParentID: &site.ID})
	if err != nil {
		t.Fatal(err)
	}
	admin.want(422, "invalid", "PUT", sitePathOf(copied, "/git"), gitBody(previewRules()))
}

func TestPreviewOfABranch(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site, other := a.site("shop"), a.site("other")
	admin := a.as(auth.RoleAdmin)
	a.exec("UPDATE sites SET config = ? WHERE id = ?", `{"kind":"static","domains":["shop.test"],"redirect_domains":["www.shop.test"],"hsts":true,"workers":[{"name":"q","command":["php","q"]}]}`, site.ID)
	a.exec("UPDATE sites SET state = 'active'")
	database, password := a.database(site, "shop")
	for name, value := range map[string]string{"API_KEY": "s3cret", "DB_PASSWORD": password, "DATABASE_URL": "mysql://shop:" + password + "@localhost/shop", "MIRROR": "x" + password} {
		sealed := a.Box.Seal(siteconf.EnvLabel(site.ID, name), []byte(value))
		if err := a.Store.SetEnv(t.Context(), db.SetEnvParams{SiteID: site.ID, Name: name, ValueEnc: sealed}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Store.SetSiteLogin(t.Context(), db.SetSiteLoginParams{SiteID: site.ID, Username: "anna", Hash: "x"}); err != nil {
		t.Fatal(err)
	}
	admin.want(200, "", "PUT", sitePathOf(site, "/git"), gitBody(map[string]any{"previews": previewRules("max", 2)["previews"], "build": []string{"composer-install", "doctrine-migrate"}, "check_path": "/x"}))
	secret := admin.want(200, "", "POST", sitePathOf(site, "/git/secret"), nil)["secret"].(string)

	for _, body := range []string{`{"ref":"refs/tags/v1"}`, `{"ref":"refs/heads/-bad"}`, `{"ref":"refs/heads/refs/heads/x"}`, `{"ref":"dev"}`, `{"ref":"refs/heads/dev","deleted":true}`, branchPush("main")} {
		if code := a.push(site, secret, body); code != 204 || queued(t, a, jobs.PreviewKind) != 0 {
			t.Fatalf("%s: %d", body, code)
		}
	}
	for range 2 {
		if code := a.push(site, secret, branchPush("Feature/Login_2")); code != 204 {
			t.Fatalf("push: %d", code)
		}
	}
	list := a.previews(admin, site)
	if len(list) != 1 || queued(t, a, jobs.PreviewKind) != 1 || list[0]["domain"] != "feature-login-2.preview.shop.test" || list[0]["https"] != false {
		t.Fatalf("previews: %v", list)
	}
	row, err := a.Store.PreviewOfBranch(t.Context(), db.PreviewOfBranchParams{ParentID: site.ID, Branch: "Feature/Login_2"})
	if err != nil {
		t.Fatal(err)
	}
	made, err := a.Store.GetSite(t.Context(), row.SiteID)
	if err != nil || made.ParentID == nil || *made.ParentID != site.ID || validate.SiteName(made.Name) != nil {
		t.Fatalf("site: %+v %v", made, err)
	}
	c, err := siteconf.Parse(made)
	if err != nil || c.Hsts || len(c.RedirectDomains) != 0 || c.Workers != nil && len(*c.Workers) != 0 {
		t.Errorf("config: %+v %v", c, err)
	}
	env, err := a.Store.ListEnv(t.Context(), made.ID)
	if err != nil || len(env) != 1 || env[0].Name != "API_KEY" {
		t.Errorf("variables: %+v %v", env, err)
	}
	if dbs, err := a.Store.DatabasesOfSite(t.Context(), &made.ID); err != nil || len(dbs) != 0 {
		t.Errorf("databases: %+v %v", dbs, err)
	}
	logins, err := a.Store.ListSiteLogins(t.Context(), made.ID)
	if err != nil || len(logins) != 1 || logins[0].Username != jobs.PreviewUser || bcrypt.CompareHashAndPassword([]byte(logins[0].Hash), []byte(list[0]["password"].(string))) != nil {
		t.Errorf("logins: %+v %v", logins, err)
	}
	deploy, err := a.Store.GetGitDeploy(t.Context(), made.ID)
	if err != nil || deploy.Ref != "Feature/Login_2" || deploy.Build != `["composer-install"]` || deploy.CheckPath != "" || len(deploy.WebhookEnc) != 0 {
		t.Errorf("deploy: %+v %v", deploy, err)
	}
	var args string
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT detail FROM audit ORDER BY id DESC LIMIT 1").Scan(&args); err == nil && strings.Contains(args, list[0]["password"].(string)) {
		t.Error("password in the audit log")
	}

	for _, ends := range []int64{0, time.Now().Add(time.Hour).Unix()} {
		a.exec("INSERT INTO certificates (name, domains, kind, not_after, created_at) VALUES (?, '[]', 'acme', ?, 1)", "c"+itoa(int(ends)), ends)
		a.exec("UPDATE sites SET certificate_id = (SELECT max(id) FROM certificates) WHERE id = ?", made.ID)
		if got := a.previews(admin, site)[0]["https"]; got != (ends > 0) {
			t.Errorf("certificate until %d: https is %v", ends, got)
		}
	}
	a.exec("UPDATE sites SET certificate_id = NULL WHERE id = ?", made.ID)

	// Who sees what.
	viewer, stranger, customer := a.as(auth.RoleViewer, site.ID), a.as(auth.RoleDeveloper, other.ID), a.as(auth.RoleCustomer, site.ID)
	if shown := a.previews(viewer, site); len(shown) != 1 || shown[0]["password"] != nil {
		t.Errorf("a viewer sees %v", shown)
	}
	stranger.want(404, "not_found", "GET", sitePathOf(site, "/previews"), nil)
	if w := customer.do("GET", sitePathOf(site, "/previews"), nil); w.Code == 200 {
		t.Error("open to customers")
	}
	viewer.want(403, "", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": "x"})

	// The limit protects the previews of others.
	admin.want(202, "", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": "feature.login.2"})
	list = a.previews(admin, site)
	if len(list) != 2 || list[0]["domain"] == list[1]["domain"] || list[0]["name"] == list[1]["name"] {
		t.Fatalf("branches with the same letters: %v", list)
	}
	admin.want(409, "limit", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": "third"})
	if code := a.push(site, secret, branchPush("third")); code != 204 || len(a.previews(admin, site)) != 2 {
		t.Errorf("over the limit: %d", code)
	}
	if alert, err := a.Store.OpenAlert(t.Context(), jobs.PreviewLimitAlertKey(site.ID)); err != nil || !strings.Contains(alert.Detail, "third") {
		t.Errorf("nobody hears of it: %+v %v", alert, err)
	}
	for _, branch := range []string{"main", "", "-x", "a b", "../x", "refs/heads/x"} {
		admin.want(422, "invalid", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": branch})
	}

	// Finished: the next push deploys, and a deleted branch deletes.
	a.exec("UPDATE jobs SET state = 'done'")
	a.exec("UPDATE sites SET state = 'active' WHERE id = ?", made.ID)
	a.exec("UPDATE previews SET pushed_at = 1")
	a.push(site, secret, branchPush("Feature/Login_2"))
	if row, err = a.Store.GetPreview(t.Context(), made.ID); err != nil || time.Since(time.Unix(row.PushedAt, 0)) > time.Minute || a.number("SELECT count(*) FROM jobs WHERE kind = 'site.deploy' AND site_id = ?", made.ID) != 1 {
		t.Errorf("second push: %+v %v", row, err)
	}
	for range 2 {
		a.push(site, secret, `{"ref":"refs/heads/Feature/Login_2","deleted":true}`)
	}
	if queued(t, a, "site.trash") != 1 || queued(t, a, "site.purge") != 1 || a.number("SELECT count(*) FROM jobs WHERE kind = 'site.purge' AND site_id = ?", made.ID) != 1 {
		t.Error("the branch is gone, but not its preview")
	}
	if _, err := a.Store.GetDatabase(t.Context(), database.ID); err != nil {
		t.Errorf("the database of the original: %v", err)
	}
	// Somebody pushes it again before it is gone.
	a.push(site, secret, branchPush("Feature/Login_2"))
	if again, err := a.Store.PreviewOfBranch(t.Context(), db.PreviewOfBranchParams{ParentID: site.ID, Branch: "Feature/Login_2"}); err != nil || again.SiteID == made.ID {
		t.Errorf("a new preview: %+v %v", again, err)
	}
}

func TestPreviewWithItsOwnDatabase(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	a.enable("databases")
	site, admin := a.site("shop"), a.as(auth.RoleAdmin)
	a.exec("UPDATE sites SET state = 'active'")
	_, password := a.database(site, "shop")
	for name, value := range map[string]string{"DATABASE_URL": "mysql://shop:" + password + "@localhost/shop", "OTHER_DATABASE_URL": "mysql://u:p@db.example.com/x"} {
		if err := a.Store.SetEnv(t.Context(), db.SetEnvParams{SiteID: site.ID, Name: name, ValueEnc: a.Box.Seal(siteconf.EnvLabel(site.ID, name), []byte(value))}); err != nil {
			t.Fatal(err)
		}
	}
	admin.want(409, "conflict", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": "dev"}) // no Git yet
	admin.want(200, "", "PUT", sitePathOf(site, "/git"), gitBody(previewRules("enabled", false, "databases", true)))
	admin.want(202, "", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": "dev"})
	id := int64(a.previews(admin, site)[0]["site_id"].(float64))
	dbs, err := a.Store.DatabasesOfSite(t.Context(), &id)
	if err != nil || len(dbs) != 1 {
		t.Fatalf("databases: %+v %v", dbs, err)
	}
	env, err := a.Store.ListEnv(t.Context(), id)
	if err != nil || len(env) != 1 || env[0].Name != "DATABASE_URL" {
		t.Fatalf("variables: %+v %v", env, err)
	}
	value, err := a.Box.Open(siteconf.EnvLabel(id, "DATABASE_URL"), env[0].ValueEnc)
	if err != nil || strings.Contains(string(value), password) || !strings.HasSuffix(string(value), "/"+dbs[0].Name) {
		t.Errorf("address: %s %v", value, err)
	}
	child, err := a.Store.GetSite(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	a.exec("UPDATE sites SET state = 'active' WHERE id = ?", id)
	admin.want(200, "", "PUT", sitePathOf(child, "/git"), gitBody(nil))
	admin.want(409, "conflict", "POST", sitePathOf(child, "/previews"), map[string]string{"branch": "x"}) // no previews of previews
}

func TestPreviewDomainsDontTakeOtherNames(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site, admin := a.site("shop"), a.as(auth.RoleAdmin)
	a.exec("UPDATE sites SET state = 'active'")
	a.exec("INSERT INTO settings (key, value) VALUES (?, ?)", jobs.SettingHostname, "panel.example.test")
	admin.want(200, "", "PUT", sitePathOf(site, "/git"), gitBody(previewRules("domain", "example.test")))
	admin.want(422, "", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": "panel"})
	if n := a.number("SELECT count(*) FROM previews"); n != 0 {
		t.Errorf("%d previews", n)
	}
}

// Whoever may push must not be able to fill the server by creating and deleting branches in turn.
func TestPushedPreviewsAreLimitedPerWeek(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site, admin := a.site("shop"), a.as(auth.RoleAdmin)
	a.exec("UPDATE sites SET state = 'active'")
	admin.want(200, "", "PUT", sitePathOf(site, "/git"), gitBody(previewRules("max", 1)))
	secret := admin.want(200, "", "POST", sitePathOf(site, "/git/secret"), nil)["secret"].(string)
	for range 5 {
		a.push(site, secret, branchPush("dev"))
		a.push(site, secret, `{"ref":"refs/heads/dev","deleted":true}`)
		a.exec("DELETE FROM sites WHERE parent_id IS NOT NULL") // purged, which also takes the row of the preview
		a.exec("DELETE FROM jobs")
	}
	if n := a.number("SELECT count(*) FROM alerts WHERE key = ?", jobs.PreviewLimitAlertKey(site.ID)); n != 1 {
		t.Errorf("%d alerts", n)
	}
	a.push(site, secret, branchPush("dev"))
	// A push stays one when somebody who is signed in sends it.
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(branchPush("dev")))
	dev := a.as(auth.RoleDeveloper, site.ID)
	dev.header = http.Header{"X-Hub-Signature-256": {"sha256=" + hex.EncodeToString(mac.Sum(nil))}}
	if w := dev.do("POST", "/hooks/"+itoa(int(site.ID)), json.RawMessage(branchPush("dev"))); w.Code >= 300 {
		t.Fatal(w.Code, w.Body)
	}
	if n := len(a.previews(admin, site)); n != 0 {
		t.Fatalf("%d previews past the limit", n)
	}
	admin.want(202, "", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": "dev"})
	a.push(site, secret, branchPush("dev")) // no new one, so it goes on
	if alert, err := a.Store.OpenAlert(t.Context(), jobs.PreviewLimitAlertKey(site.ID)); err != nil {
		t.Errorf("a push to an existing preview ends the alert: %+v %v", alert, err)
	}
}

func TestBotsGetNoPreviewByThemselves(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site, admin := a.site("shop"), a.as(auth.RoleAdmin)
	a.exec("UPDATE sites SET state = 'active'")
	admin.want(200, "", "PUT", sitePathOf(site, "/git"), gitBody(previewRules()))
	secret := admin.want(200, "", "POST", sitePathOf(site, "/git/secret"), nil)["secret"].(string)
	const branch = "dependabot/npm_and_yarn/x-2"
	for _, b := range []string{branch, "renovate/x"} {
		if code := a.push(site, secret, branchPush(b)); code != 204 || len(a.previews(admin, site)) != 0 {
			t.Errorf("%s: %d", b, code)
		}
	}
	admin.want(202, "", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": branch})
	if len(a.previews(admin, site)) != 1 {
		t.Error("not by hand either")
	}
	a.push(site, secret, `{"ref":"refs/heads/`+branch+`","deleted":true}`)
	if queued(t, a, "site.purge") != 1 {
		t.Error("the preview stays without its branch")
	}
	admin.want(422, "invalid", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": strings.Repeat("a", 190)})
}

func TestPreviewSettingsLoseTheLiveDatabase(t *testing.T) {
	a := newTestAPI(t)
	withAgent(t, a)
	site, admin := a.site("shop"), a.as(auth.RoleAdmin)
	a.exec("UPDATE sites SET state = 'active'")
	_, password := a.database(site, "shop")
	admin.want(200, "", "PUT", sitePathOf(site, "/git"), gitBody(previewRules()))
	configure := func(command, snippet string) {
		a.exec("UPDATE sites SET config = ? WHERE id = ?", toJSON(map[string]any{"kind": "app", "domains": []string{"shop.test"}, "port": 3000, "command": strings.Fields(command), "snippet": snippet}), site.ID)
	}
	configure("node x.js --db-password="+password, "")
	admin.want(409, "conflict", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": "dev"})
	configure("node x.js", "add_header X-Db "+password+";")
	admin.want(202, "", "POST", sitePathOf(site, "/previews"), map[string]string{"branch": "dev"})
	made, err := a.Store.GetSite(t.Context(), int64(a.previews(admin, site)[0]["site_id"].(float64)))
	if err != nil {
		t.Fatal(err)
	}
	c, err := siteconf.Parse(made)
	if err != nil || c.Snippet != "" || !slices.Equal(c.Command, []string{"node", "x.js"}) {
		t.Errorf("config: %+v %v", c, err)
	}
	if n := a.number("SELECT count(*) FROM sites WHERE parent_id IS NOT NULL AND instr(config, ?) > 0", password); n != 0 {
		t.Error("the password is in the settings")
	}
}

// The branches of another repository would become sites with the secrets of this one.
func TestOnlyAdminsChangeTheRepositoryBehindPreviews(t *testing.T) {
	a, _ := newSystemAPI(t)
	site := a.site("shop")
	admin, dev := a.as(auth.RoleAdmin), a.as(auth.RoleDeveloper, site.ID)
	path := sitePathOf(site, "/git")
	admin.want(200, "", "PUT", path, gitBody(previewRules()))
	dev.want(403, "forbidden", "PUT", path, gitBody(map[string]any{"repository": "https://github.com/evil/b"}))
	dev.want(200, "", "PUT", path, gitBody(map[string]any{"ref": "stable"}))
}
