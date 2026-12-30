package api

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/cloudauth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/store/db"
)

// fakeCloud plays the servers of Google and Microsoft.
type fakeCloud struct {
	account string // whose storage it is
	calls   int
	scope   string   // that Google grants, empty: the one of backups
	revoked []string // tokens
	down    bool     // Google can't be reached for a revocation
}

func (f *fakeCloud) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls++
	w := httptest.NewRecorder()
	switch r.URL.Host + r.URL.Path {
	case "oauth2.googleapis.com/token":
		raw, _ := io.ReadAll(r.Body)
		if form, _ := url.ParseQuery(string(raw)); form.Get("code") != "good" || len(form.Get("code_verifier")) < 43 {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			break
		}
		fmt.Fprintf(w, `{"access_token":"access-%d","refresh_token":"refresh-%d","token_type":"Bearer","expires_in":3599,"scope":%q}`, f.calls, f.calls, cmp.Or(f.scope, "https://www.googleapis.com/auth/drive.file"))
	case "oauth2.googleapis.com/revoke":
		raw, _ := io.ReadAll(r.Body)
		if r.URL.RawQuery != "" || f.down {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{}`)
			break
		}
		form, _ := url.ParseQuery(string(raw))
		f.revoked = append(f.revoked, form.Get("token"))
		fmt.Fprint(w, `{}`)
	case "login.microsoftonline.com/common/oauth2/v2.0/token":
		fmt.Fprint(w, `{"access_token":"ms-access","refresh_token":"ms-refresh","token_type":"Bearer","expires_in":3599,"scope":"Files.ReadWrite"}`)
	case "www.googleapis.com/drive/v3/about":
		fmt.Fprintf(w, `{"user":{"permissionId":%q,"emailAddress":"private@example.com"}}`, f.account)
	case "graph.microsoft.com/v1.0/me/drive":
		fmt.Fprintf(w, `{"id":%q,"driveType":"personal"}`, f.account)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	return w.Result(), nil
}

func cloudAPI(t *testing.T) (*testAPI, *fakeCloud) {
	t.Helper()
	a := newTestAPI(t)
	if err := features.Set(t.Context(), a.Store, "cloud", true); err != nil {
		t.Fatal(err)
	}
	cloud := &fakeCloud{account: "account1"}
	a.clouds.client = cloudauth.Client{HTTP: &http.Client{Transport: cloud}}
	return a, cloud
}

func googleTarget() map[string]any {
	return map[string]any{"kind": "gdrive", "name": "My Drive", "folder": "BulwarkCP", "client_id": "1234-abc.apps.googleusercontent.com", "client_secret": "GOCSPX-app-secret"}
}

// answerTo is the address the browser ends on.
func answerTo(t *testing.T, started map[string]any, code string) map[string]any {
	t.Helper()
	u, err := url.Parse(started["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"state": {u.Query().Get("state")}, "code": {code}}
	return map[string]any{"address": started["redirect_uri"].(string) + "?" + q.Encode()}
}

const (
	startSignIn  = "/backup-targets/sign-in"
	finishSignIn = "/backup-targets/sign-in/finish"
)

func TestCloudSignIn(t *testing.T) {
	a, _ := cloudAPI(t)
	admin := a.as(auth.RoleAdmin)
	a.as(auth.RoleDeveloper).want(403, "forbidden", "POST", startSignIn, googleTarget())
	started := admin.want(200, "", "POST", startSignIn, googleTarget())
	if strings.Contains(started["url"].(string), "app-secret") || started["redirect_uri"] != "http://127.0.0.1:53682/" {
		t.Fatalf("%v", started)
	}
	done := admin.want(200, "", "POST", finishSignIn, answerTo(t, started, "good"))
	if password, _ := done["password"].(string); len(password) < 32 {
		t.Fatalf("%v", done)
	}
	admin.want(422, "invalid", "POST", finishSignIn, answerTo(t, started, "good")) // once
	list := admin.do("GET", "/backup-targets", nil).Body.String()
	if !strings.Contains(list, `"kind":"gdrive"`) || !strings.Contains(list, `"signed_out":false`) || strings.Contains(list, "secret") || strings.Contains(list, "refresh") {
		t.Fatal(list)
	}
	target, err := a.Store.GetBackupTarget(t.Context(), int64(done["id"].(float64)))
	if err != nil {
		t.Fatal(err)
	}
	place, err := jobs.OpenTarget(a.Box, target)
	if err != nil || len(place.Cloud) != 1 || place.Cloud[0].Drive != "account1" || (ops.BackupListIn{Site: "shop", Repository: target.Repository, Password: place.Password, Cloud: place.Cloud}).Validate() != nil {
		t.Fatalf("the agent would refuse it: %+v, %v", place, err)
	}
	if n := a.countRows("SELECT count(*) FROM audit WHERE detail LIKE '%secret%' OR detail LIKE '%refresh%' OR detail LIKE '%state=%'"); n != 0 {
		t.Error("the audit log has secrets")
	}

	// The same folder of the same account is one place, of another account it isn't.
	again := googleTarget()
	again["name"] = "Other"
	admin.want(422, "invalid", "POST", finishSignIn, answerTo(t, admin.want(200, "", "POST", startSignIn, again), "good"))
}

func TestCloudSignInBelongsToOneSession(t *testing.T) {
	a, cloud := cloudAPI(t)
	admin, owner := a.as(auth.RoleAdmin), a.as(auth.RoleOwner)
	started := admin.want(200, "", "POST", startSignIn, googleTarget())
	owner.want(422, "invalid", "POST", finishSignIn, answerTo(t, started, "good"))
	token, session, err := a.Auth.StartSession(t.Context(), admin.user, auth.StateFull, auth.Client{IP: "127.0.0.2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := &person{api: a, user: admin.user, cookie: auth.Cookie(token, false), csrf: session.Csrf}
	elsewhere.want(422, "invalid", "POST", finishSignIn, answerTo(t, started, "good"))
	_, robot, err := a.Auth.NewAPIToken(t.Context(), admin.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ci := &person{api: a, header: map[string][]string{"Authorization": {"Bearer " + robot}}}
	ci.want(403, "browser_only", "POST", startSignIn, googleTarget())
	ci.want(422, "invalid", "POST", finishSignIn, answerTo(t, started, "good"))
	if cloud.calls != 0 {
		t.Fatalf("%d requests for people who didn't start it", cloud.calls)
	}
	admin.want(200, "", "POST", finishSignIn, answerTo(t, started, "good")) // nobody could use it up
}

func TestCloudSignInFails(t *testing.T) {
	a, _ := cloudAPI(t)
	admin := a.as(auth.RoleAdmin)
	for field, value := range map[string]any{
		"kind": "dropbox", "name": "", "folder": "../x", "client_id": "", "client_secret": "a b", "tenant": "72f988bf-86f1-41af-91ab-2d7cd011db47",
	} {
		in := googleTarget()
		in[field] = value
		if got := admin.want(422, "invalid", "POST", startSignIn, in); got["field"] != field {
			t.Errorf("%s: %v", field, got)
		}
	}
	started := admin.want(200, "", "POST", startSignIn, googleTarget())
	admin.want(422, "invalid", "POST", finishSignIn, map[string]any{"address": "https://evil.test/?state=x&code=y"})
	admin.want(422, "invalid", "POST", finishSignIn, answerTo(t, started, "used"))
	admin.want(422, "invalid", "POST", finishSignIn, answerTo(t, started, "good")) // a failed exchange ends it, too

	started = admin.want(200, "", "POST", startSignIn, googleTarget())
	refused := answerTo(t, started, "")
	refused["address"] = strings.Replace(refused["address"].(string), "code=", "error=access_denied", 1)
	if got := admin.want(422, "invalid", "POST", finishSignIn, refused); !strings.Contains(got["message"].(string), "not allowed") {
		t.Error(got)
	}
	if n := a.countRows("SELECT count(*) FROM backup_targets"); n != 0 {
		t.Errorf("%d targets", n)
	}
	if err := features.Set(t.Context(), a.Store, "cloud", false); err != nil {
		t.Fatal(err)
	}
	if w := admin.do("POST", startSignIn, googleTarget()); w.Code < 400 {
		t.Error("the sign-in starts with the feature off")
	}
	a.as(auth.RoleOwner).want(409, "feature_off", "POST", "/system/components", map[string]any{"component": "rclone"})
	admin.want(409, "feature_off", "POST", "/system/components", map[string]any{"component": "docker"})
}

func TestWaitingSignInsAreLimited(t *testing.T) {
	var c cloudSignIns
	now := time.Now()
	for i := range int64(maxCloudSignIns) {
		if err := c.add(fmt.Sprint(i), cloudSignIn{userID: i, sessionID: i, expires: now.Add(cloudSignInLife)}, now); err != nil {
			t.Fatal(err)
		}
	}
	if c.add("x", cloudSignIn{userID: 99}, now) == nil {
		t.Error("no limit")
	}
	if err := c.add("again", cloudSignIn{userID: 3, sessionID: 3, expires: now.Add(cloudSignInLife)}, now); err != nil || len(c.waiting) != maxCloudSignIns {
		t.Errorf("a second try of a person replaces the first: %v, %d", err, len(c.waiting))
	}
	if _, err := c.take("again", &db.Session{ID: 3, UserID: 3}, now.Add(cloudSignInLife)); err == nil {
		t.Error("too late")
	}
	if err := c.add("x", cloudSignIn{userID: 99}, now.Add(cloudSignInLife)); err != nil || len(c.waiting) != 1 {
		t.Errorf("expired ones make room: %v, %d", err, len(c.waiting))
	}
}

func TestConnectAgain(t *testing.T) {
	a, cloud := cloudAPI(t)
	admin := a.as(auth.RoleAdmin)
	id := int64(admin.want(200, "", "POST", finishSignIn, answerTo(t, admin.want(200, "", "POST", startSignIn, googleTarget()), "good"))["id"].(float64))
	before, err := a.Store.GetBackupTarget(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := a.Store.SetSignedOut(t.Context(), db.SetSignedOutParams{ID: id, Old: before.CloudEnc}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if err := jobs.RaiseAlert(t.Context(), a.deps(), jobs.Alert{Key: fmt.Sprintf("backup-login:%d", id), Severity: "critical", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	connect := func(in map[string]any) map[string]any {
		in["target_id"] = id
		return admin.want(200, "", "POST", startSignIn, in)
	}
	cloud.account = "account2"
	admin.want(422, "invalid", "POST", finishSignIn, answerTo(t, connect(map[string]any{}), "good"))
	cloud.account = "account1"
	admin.want(422, "invalid", "POST", startSignIn, map[string]any{"target_id": id, "client_id": "999-abc.apps.googleusercontent.com"})
	admin.want(404, "not_found", "POST", startSignIn, map[string]any{"target_id": 99})
	done := admin.want(200, "", "POST", finishSignIn, answerTo(t, connect(map[string]any{"client_secret": "GOCSPX-new"}), "good"))
	after, err := a.Store.GetBackupTarget(t.Context(), id)
	if err != nil || done["password"] != nil || after.SignedOut != 0 || string(after.PasswordEnc) != string(before.PasswordEnc) || string(after.CloudEnc) == string(before.CloudEnc) {
		t.Fatalf("%v, %+v, %v", done, after, err)
	}
	place, err := jobs.OpenTarget(a.Box, after)
	if err != nil || place.Cloud[0].ClientSecret != "GOCSPX-new" || place.Cloud[0].ClientID != googleTarget()["client_id"] {
		t.Fatal(place, err)
	}
	if n := a.countRows("SELECT count(*) FROM alerts WHERE resolved_at = 0"); n != 0 {
		t.Error("the alert stays")
	}

	mask := &redact.Masker{Key: []byte("k")}
	if err := a.knowServer(t.Context(), mask); err != nil {
		t.Fatal(err)
	}
	var token map[string]string
	_ = json.Unmarshal([]byte(place.Cloud[0].Token), &token)
	if got := mask.Text("GOCSPX-new " + token["refresh_token"]); strings.Contains(got, "GOCSPX") || strings.Contains(got, "refresh-") {
		t.Errorf("the model would see %q", got)
	}
}

func TestPlanFormatsAndPlaces(t *testing.T) {
	a := newTestAPI(t)
	add := func(name, repository string) int64 {
		id, err := a.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{Name: name, Repository: repository, PasswordEnc: []byte("x")})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	disk, box, rest, s3 := add("disk", "local:main"), add("box", "local:other"), add("rest", "rest:https://b.test/"), add("s3", "s3:https://s3.test/b")
	site := a.site("shop")
	dev := a.as(auth.RoleDeveloper, site.ID)
	path := sitePathOf(site, "/backup-plan")
	plan := func(more ...any) map[string]any {
		out := map[string]any{"target_id": disk, "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "enabled": true}
		for i := 0; i < len(more); i += 2 {
			out[more[i].(string)] = more[i+1]
		}
		return out
	}
	for name, bad := range map[string]map[string]any{
		"second is the first": plan("second_target_id", disk), "unknown second": plan("second_target_id", 99), "unknown format": plan("format", "rar"),
		"ZIP to rest": plan("format", "zip", "second_target_id", rest), "short password": plan("format", "zip", "zip_password", "short"),
		"password with accents": plan("format", "zip", "zip_password", "Straßenbahnhof"), "both passwords": plan("zip_password", "long enough password", "generate_zip_password", true),
	} {
		if w := dev.do("PUT", path, bad); w.Code != 422 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	dev.want(409, "feature_off", "PUT", path, plan("format", "zip", "second_target_id", s3))
	dev.want(200, "", "PUT", path, plan("second_target_id", s3)) // snapshots don't need the feature there

	made, _ := dev.want(200, "", "PUT", path, plan("format", "zip", "second_target_id", box, "generate_zip_password", true))["zip_password"].(string)
	stored := func() db.BackupPlan {
		p, err := a.Store.GetBackupPlan(t.Context(), site.ID)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if got, err := jobs.ZipPassword(a.Box, stored()); err != nil || got != made || len(got) < 32 {
		t.Fatalf("%q, %q, %v", got, made, err)
	}
	shown := dev.want(200, "", "GET", path, nil)
	if shown["zip_encrypted"] != true || shown["format"] != "zip" || shown["second_target_id"] != float64(box) || shown["zip_password"] != nil {
		t.Fatal(shown)
	}

	a.exec("UPDATE sessions SET reauth_at = 1")
	dev.want(403, "reauth_required", "PUT", path, plan("target_id", box, "second_target_id", disk)) // the good backups would stay behind
	a.exec("UPDATE sessions SET reauth_at = unixepoch()")

	// An older UI doesn't know the new fields, and must not reset them.
	dev.want(200, "", "PUT", path, plan())
	if p := stored(); p.Format != "zip" || p.SecondTargetID == nil || len(p.ZipPasswordEnc) == 0 {
		t.Fatalf("%+v", p)
	}
	a.exec("UPDATE sessions SET reauth_at = 1")
	for name, less := range map[string]map[string]any{
		"other second": plan("second_target_id", s3, "format", "snapshots"), "no second": plan("second_target_id", 0), "no password": plan("zip_password", ""), "other password": plan("zip_password", "another password"),
	} {
		if w := dev.do("PUT", path, less); w.Code != 403 || !strings.Contains(w.Body.String(), "reauth_required") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	dev.want(200, "", "POST", "/reauth", map[string]string{"password": testPassword})
	dev.want(200, "", "PUT", path, plan("second_target_id", 0, "zip_password", ""))
	if p := stored(); p.SecondTargetID != nil || len(p.ZipPasswordEnc) != 0 {
		t.Fatalf("%+v", p)
	}
	dev.want(422, "invalid", "POST", sitePathOf(site, "/backups/restore"), map[string]any{"snapshot": "aabbccdd", "in_place": false, "place": "second"})
	dev.want(422, "invalid", "POST", sitePathOf(site, "/backups/restore"), map[string]any{"snapshot": "aabbccdd", "in_place": false, "place": "third"})

	dev.want(200, "", "PUT", path, plan("second_target_id", box))
	a.as(auth.RoleAdmin).want(409, "in_use", "DELETE", fmt.Sprintf("/backup-targets/%d", box), nil)
}

// A ZIP without a password can be read by everybody at the place where it goes.
func TestExposedBackupsNeedAConfirmation(t *testing.T) {
	a := newTestAPI(t)
	add := func(name, repository string) int64 {
		id, err := a.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{Name: name, Repository: repository, PasswordEnc: []byte("x")})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	disk, box, s3, b2 := add("disk", "local:main"), add("box", "local:box"), add("s3", "s3:https://s3.test/b"), add("b2", "b2:bucket")
	sealed := []byte("sealed")
	for name, c := range map[string]struct {
		old  *db.BackupPlan
		next db.SetBackupPlanParams
		want bool
	}{
		"first plan, snapshots":       {nil, db.SetBackupPlanParams{TargetID: s3, Format: "snapshots"}, false},
		"first plan, open ZIP here":   {nil, db.SetBackupPlanParams{TargetID: disk, Format: "zip"}, false},
		"first plan, open ZIP away":   {nil, db.SetBackupPlanParams{TargetID: s3, Format: "zip"}, true},
		"first plan, sealed ZIP away": {nil, db.SetBackupPlanParams{TargetID: s3, Format: "zip", ZipPasswordEnc: sealed}, false},
		"first plan, two places":      {nil, db.SetBackupPlanParams{TargetID: disk, Format: "snapshots", SecondTargetID: &box}, true},
		"snapshots become open ZIPs":  {&db.BackupPlan{TargetID: s3, Format: "snapshots"}, db.SetBackupPlanParams{TargetID: s3, Format: "zip"}, true},
		"open ZIPs move away":         {&db.BackupPlan{TargetID: disk, Format: "zip"}, db.SetBackupPlanParams{TargetID: s3, Format: "zip"}, true},
		"open ZIPs as before":         {&db.BackupPlan{TargetID: s3, Format: "zip"}, db.SetBackupPlanParams{TargetID: s3, Format: "zip", Hour: 5}, false},
		"open at the second as well":  {&db.BackupPlan{TargetID: disk, Format: "snapshots", SecondTargetID: &s3}, db.SetBackupPlanParams{TargetID: disk, Format: "zip", SecondTargetID: &s3}, true},
		"another second":              {&db.BackupPlan{TargetID: disk, Format: "snapshots", SecondTargetID: &s3}, db.SetBackupPlanParams{TargetID: disk, Format: "snapshots", SecondTargetID: &b2}, true},
		"the same second":             {&db.BackupPlan{TargetID: disk, Format: "snapshots", SecondTargetID: &s3}, db.SetBackupPlanParams{TargetID: disk, Format: "snapshots", SecondTargetID: &s3}, false},
	} {
		if got, err := exposesBackups(t.Context(), a.Store.Queries, c.old, c.next); err != nil || got != c.want {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}

	site, admin := a.site("shop"), a.as(auth.RoleAdmin)
	body := map[string]any{"target_id": disk, "second_target_id": box, "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "enabled": true}
	a.exec("UPDATE sessions SET reauth_at = 1")
	admin.want(403, "reauth_required", "PUT", sitePathOf(site, "/backup-plan"), body)
	admin.want(403, "reauth_required", "POST", "/backup-plans", body)
	if n := a.countRows("SELECT count(*) FROM backup_plans"); n != 0 {
		t.Error("the refused plan was stored")
	}
}

func TestPlanForAllWithZip(t *testing.T) {
	a := newTestAPI(t)
	disk, err := a.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{Name: "disk", Repository: "local:main", PasswordEnc: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	one, two := a.site("one"), a.site("two")
	w := a.as(auth.RoleAdmin).do("POST", "/backup-plans", map[string]any{"target_id": disk, "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "format": "zip", "zip_password": "one for all sites"})
	if w.Code != 200 || strings.Contains(w.Body.String(), "one for all") || strings.Count(w.Body.String(), `"zip_encrypted":true`) != 2 {
		t.Fatal(w.Code, w.Body)
	}
	for _, site := range []db.Site{one, two} {
		p, err := a.Store.GetBackupPlan(t.Context(), site.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := jobs.ZipPassword(a.Box, p); err != nil || got != "one for all sites" {
			t.Errorf("%s: %q, %v", site.Name, got, err)
		}
	}
}

func TestCloudStaysWhileNeeded(t *testing.T) {
	a, _ := cloudAPI(t)
	admin, owner, site := a.as(auth.RoleAdmin), a.as(auth.RoleOwner), a.site("shop")
	id := admin.want(200, "", "POST", finishSignIn, answerTo(t, admin.want(200, "", "POST", startSignIn, googleTarget()), "good"))["id"]
	plan := map[string]any{"target_id": id, "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "enabled": true}
	admin.want(200, "", "PUT", sitePathOf(site, "/backup-plan"), plan)
	owner.want(409, "in_use", "PUT", "/features/cloud", map[string]any{"enabled": false})
	plan["enabled"] = false
	admin.want(200, "", "PUT", sitePathOf(site, "/backup-plan"), plan)
	owner.want(202, "", "PUT", "/features/cloud", map[string]any{"enabled": false})
}

// zipAgent holds one ZIP.
func zipAgent(t *testing.T, a *testAPI, name string, content []byte) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "agent.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			var req proto.Request
			if proto.Read(conn, &req) == nil {
				_ = proto.Write(conn, answerZip(req, name, content))
			}
			conn.Close()
		}
	}()
	a.Agent = &ops.Client{Socket: socket}
}

func answerZip(req proto.Request, name string, content []byte) proto.Response {
	var out any
	switch req.Op {
	case "backup.zip_list":
		out = ops.BackupZipListOut{Files: []ops.StoredFile{{Name: name, Size: int64(len(content))}, {Name: "shop-20200101T000000Z.zip", Size: 5}}}
	case "backup.zip_read":
		var in ops.BackupZipReadIn
		_ = json.Unmarshal(req.Input, &in)
		out = ops.BackupZipReadOut{Data: content[in.Offset:min(int(in.Offset)+in.Length, len(content))], Size: int64(len(content))}
	default:
		return proto.Response{Done: true, Error: proto.Errorf("failed", "unexpected %s", req.Op)}
	}
	raw, _ := json.Marshal(out)
	return proto.Response{Done: true, Output: raw}
}

func TestDownloadBackup(t *testing.T) {
	a := newTestAPI(t)
	site, other := a.site("shop"), a.site("other")
	content := slices.Repeat([]byte("zip"), chunkSize) // three pieces
	const name = "shop-20261225T100000Z.zip"
	zipAgent(t, a, name, content)
	target := func(title, repository string) int64 {
		id, err := a.Store.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{Name: title, Repository: repository, PasswordEnc: a.Box.Seal(jobs.TargetLabel(title, "password"), []byte("x"))})
		if err == nil {
			err = a.Store.AddBackupFile(t.Context(), db.AddBackupFileParams{SiteID: site.ID, TargetID: id, Name: name, Sha256: strings.Repeat("ab", 32), Size: int64(len(content)), PasswordEnc: []byte("sealed"), CreatedAt: 1})
		}
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	disk, s3 := target("disk", "local:main"), target("remote", "s3:https://s3.test/b")
	for _, id := range []int64{site.ID, other.ID} {
		if err := a.Store.SetBackupPlan(t.Context(), db.SetBackupPlanParams{SiteID: id, TargetID: disk, SecondTargetID: &s3, Format: "zip", KeepDaily: 1, Enabled: 1}); err != nil {
			t.Fatal(err)
		}
	}
	dev := a.as(auth.RoleDeveloper, site.ID, other.ID)
	var list []map[string]any
	if w := dev.do("GET", sitePathOf(site, "/backups"), nil); json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list) != 1 ||
		list[0]["encrypted"] != true || list[0]["download"] != true || list[0]["file"] != name || list[0]["format"] != "zip" {
		t.Fatal(w.Code, w.Body)
	}
	raw := sitePathOf(site, "/backups/raw") + "?id=" + strings.Repeat("ab", 32)
	w := dev.do("GET", raw, nil)
	if w.Code != 200 || !slices.Equal(w.Body.Bytes(), content) || !strings.Contains(w.Header().Get("Content-Disposition"), name) || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("%d, %d bytes, %v", w.Code, w.Body.Len(), w.Header())
	}
	customer := a.as(auth.RoleCustomer, site.ID)
	if w := customer.do("GET", raw, nil); w.Code != 200 {
		t.Errorf("a customer who may restore: %d", w.Code)
	}
	a.exec("UPDATE backup_plans SET format = 'snapshots'") // which this agent can't list
	if out := customer.want(502, "failed", "GET", sitePathOf(site, "/backups"), nil); !strings.Contains(fmt.Sprint(out), "Ask your administrator") {
		t.Errorf("a customer learns why: %v", out)
	}
	a.exec("UPDATE backup_plans SET format = 'zip'")
	for name, path := range map[string]string{
		"not on this server": raw + "&place=second", "of another site": sitePathOf(other, "/backups/raw") + "?id=" + strings.Repeat("ab", 32),
		"unknown": sitePathOf(site, "/backups/raw") + "?id=../../etc/shadow",
	} {
		if w := dev.do("GET", path, nil); w.Code != 404 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	dev.want(422, "invalid", "GET", raw+"&place=third", nil)
	a.as(auth.RoleViewer, site.ID).want(403, "forbidden", "GET", raw, nil)

	a.exec("UPDATE sessions SET reauth_at = 1")
	dev.want(403, "reauth_required", "GET", raw, nil)
	if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: jobs.SettingConfirmActions, Value: "0"}); err != nil {
		t.Fatal(err)
	}
	if w := dev.do("GET", raw, nil); w.Code != 200 {
		t.Errorf("without confirmations: %d", w.Code)
	}
}
