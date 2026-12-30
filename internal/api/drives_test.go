package api

import (
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/store/db"
)

const (
	driveSignIn = "/drives/sign-in"
	driveFinish = "/drives/sign-in/finish"
	readOnly    = "https://www.googleapis.com/auth/drive.readonly"
)

func driveAPI(t *testing.T) (*testAPI, *fakeCloud) {
	t.Helper()
	a, cloud := cloudAPI(t)
	cloud.scope = readOnly
	if err := features.Set(t.Context(), a.Store, "drives", true); err != nil {
		t.Fatal(err)
	}
	return a, cloud
}

// driveAgent answers drive.list with out, or with the error code.
func driveAgent(t *testing.T, a *testAPI, out ops.DriveListOut, code *string) {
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
				raw, _ := json.Marshal(out)
				res := proto.Response{Done: true, Output: raw}
				if code != nil && *code != "" {
					res = proto.Response{Done: true, Error: proto.Errorf(*code, "refused")}
				}
				_ = proto.Write(conn, res)
			}
			conn.Close()
		}
	}()
	a.Agent = &ops.Client{Socket: socket}
}

func googleDrive(name, project string) map[string]any {
	return map[string]any{"kind": "gdrive", "name": name, "client_id": project + "-abc.apps.googleusercontent.com", "client_secret": "GOCSPX-drive-secret"}
}

// connect signs a drive in and returns its ID.
func connect(t *testing.T, p *person, in map[string]any) int64 {
	t.Helper()
	started := p.want(200, "", "POST", driveSignIn, in)
	return int64(p.want(200, "", "POST", driveFinish, answerTo(t, started, "good"))["id"].(float64))
}

func drivePathOf(id int64, rest string) string { return fmt.Sprintf("/drives/%d%s", id, rest) }

func storedDrive(t *testing.T, a *testAPI, id int64) db.Drife {
	t.Helper()
	d, err := a.Store.DriveToDrop(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDriveSignIn(t *testing.T) {
	a, cloud := driveAPI(t)
	dev := a.as(auth.RoleDeveloper)
	started := dev.want(200, "", "POST", driveSignIn, googleDrive("Mine", "55"))
	if address := started["url"].(string); !strings.Contains(address, "drive.readonly") || strings.Contains(address, "drive.file") || strings.Contains(address, "secret") {
		t.Fatal(address)
	}
	admin := a.as(auth.RoleAdmin)
	// The two kinds of sign-in can't finish each other.
	admin.want(422, "invalid", "POST", finishSignIn, answerTo(t, admin.want(200, "", "POST", driveSignIn, googleDrive("Theirs", "55")), "good"))
	admin.want(422, "invalid", "POST", driveFinish, answerTo(t, admin.want(200, "", "POST", startSignIn, googleTarget()), "good"))
	cloud.scope = "https://www.googleapis.com/auth/drive.file"
	dev.want(422, "invalid", "POST", driveFinish, answerTo(t, started, "good"))
	cloud.scope = readOnly
	id := connect(t, dev, googleDrive("Mine", "55"))
	list := dev.do("GET", "/drives", nil).Body.String()
	if !strings.Contains(list, `"open":false`) || strings.Contains(list, "secret") || strings.Contains(list, "refresh") {
		t.Fatal(list)
	}
	account, err := jobs.OpenDrive(a.Box, storedDrive(t, a, id))
	if err != nil || account.Drive != "account1" || (ops.DriveListIn{Kind: "gdrive", Account: account, Path: "."}).Validate() != nil {
		t.Fatalf("the agent would refuse it: %+v, %v", account, err)
	}
	mask := &redact.Masker{Key: []byte("k")}
	if err := a.knowServer(t.Context(), mask); err != nil || strings.Contains(mask.Text(account.ClientSecret), "GOCSPX") {
		t.Error("the model would see the secret", err)
	}

	dev.want(422, "invalid", "POST", driveSignIn, googleDrive("Mine", "55"))
	dev.want(422, "invalid", "POST", driveSignIn, googleDrive(" ", "55"))
	for i := range maxDrives - 1 {
		connect(t, dev, googleDrive(fmt.Sprint("More ", i), "55"))
	}
	dev.want(409, "too_many", "POST", driveSignIn, googleDrive("Sixth", "55"))

	// Connecting again needs the same account, and closes what was open.
	dev.want(204, "", "POST", drivePathOf(id, "/open"), nil)
	again := func(code string, status int) {
		started := dev.want(200, "", "POST", driveSignIn, map[string]any{"drive_id": id})
		dev.want(status, code, "POST", driveFinish, answerTo(t, started, "good"))
	}
	cloud.account = "account2"
	again("invalid", 422)
	cloud.account = "account1"
	again("", 200)
	dev.want(409, "drive_closed", "GET", drivePathOf(id, "/files?path=."), nil)

	ms := map[string]any{"kind": "onedrive", "name": "One", "client_id": "app", "client_secret": "s"}
	if started := admin.want(200, "", "POST", driveSignIn, ms); !strings.Contains(started["url"].(string), "Files.Read+offline_access") {
		t.Error(started)
	}
	if n := a.countRows("SELECT count(*) FROM audit WHERE detail LIKE '%Mine%' OR detail LIKE '%secret%' OR detail LIKE '%refresh%'"); n != 0 {
		t.Error("the audit log has names or secrets")
	}
}

func TestDriveAndBackupsUseOtherProjects(t *testing.T) {
	a, fake := driveAPI(t)
	admin := a.as(auth.RoleAdmin)
	backup := googleTarget() // project 1234
	waiting := admin.want(200, "", "POST", driveSignIn, googleDrive("Early", "1234"))
	fake.scope = ""
	admin.want(200, "", "POST", finishSignIn, answerTo(t, admin.want(200, "", "POST", startSignIn, backup), "good"))
	admin.want(422, "invalid", "POST", driveSignIn, googleDrive("Late", "1234"))
	fake.scope = readOnly
	admin.want(422, "invalid", "POST", driveFinish, answerTo(t, waiting, "good")) // the backup came in between

	connect(t, admin, googleDrive("Mine", "55"))
	backup["name"], backup["folder"], backup["client_id"] = "Second", "Two", "55-xyz.apps.googleusercontent.com"
	admin.want(422, "invalid", "POST", startSignIn, backup)
}

// Nobody gets at the drive of somebody else, and no token at any.
func TestDrivesBelongToOnePerson(t *testing.T) {
	a, cloud := driveAPI(t)
	dev, owner := a.as(auth.RoleDeveloper), a.as(auth.RoleOwner)
	driveAgent(t, a, ops.DriveListOut{}, nil)
	id := connect(t, dev, googleDrive("Mine", "55"))
	copyIn := map[string]any{"paths": []string{"a"}, "folder": ".", "site_id": a.site("shop").ID}
	colleague := a.as(auth.RoleAdmin)
	for name, p := range map[string]*person{"owner": owner, "colleague": colleague} {
		p.want(404, "not_found", "POST", drivePathOf(id, "/open"), nil)
		p.want(404, "not_found", "GET", drivePathOf(id, "/files?path=."), nil)
		p.want(404, "not_found", "POST", drivePathOf(id, "/copy"), copyIn)
		p.want(404, "not_found", "POST", driveSignIn, map[string]any{"drive_id": id})
		if w := p.do("GET", "/drives", nil); strings.TrimSpace(w.Body.String()) != "[]" {
			t.Errorf("%s sees %s", name, w.Body)
		}
	}
	colleague.want(404, "not_found", "DELETE", drivePathOf(id, ""), nil)
	a.as(auth.RoleViewer).want(403, "forbidden", "GET", "/drives", nil)
	a.as(auth.RoleCustomer).want(403, "forbidden", "GET", "/drives", nil)
	colleague.want(403, "forbidden", "GET", "/drives/all", nil)
	if all := owner.do("GET", "/drives/all", nil).Body.String(); !strings.Contains(all, dev.user.Email) || strings.Contains(all, "Mine") || strings.Contains(all, "private@example.com") {
		t.Error(all)
	}

	_, secret, err := a.Auth.NewAPIToken(t.Context(), dev.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ci := &person{api: a, header: map[string][]string{"Authorization": {"Bearer " + secret}}}
	for method, path := range map[string]string{"GET": drivePathOf(id, "/files?path=."), "DELETE": drivePathOf(id, "")} {
		ci.want(403, "browser_only", method, path, nil)
	}
	ci.want(403, "browser_only", "POST", drivePathOf(id, "/open"), nil)
	ci.want(403, "browser_only", "POST", driveSignIn, googleDrive("x", "55"))

	// Whatever the server is set to, an open browser alone opens nothing.
	a.exec("UPDATE sessions SET reauth_at = 1")
	if err := a.Store.SetSetting(t.Context(), db.SetSettingParams{Key: jobs.SettingConfirmActions, Value: "0"}); err != nil {
		t.Fatal(err)
	}
	dev.want(403, "reauth_required", "POST", drivePathOf(id, "/open"), nil)
	dev.want(403, "reauth_required", "POST", driveSignIn, googleDrive("x", "55"))

	owner.want(204, "", "DELETE", drivePathOf(id, ""), nil)
	if len(cloud.revoked) != 1 || !strings.HasPrefix(cloud.revoked[0], "refresh-") || a.countRows("SELECT count(*) FROM drives") != 0 {
		t.Error(cloud.revoked)
	}
}

func TestDisconnectDrive(t *testing.T) {
	a, cloud := driveAPI(t)
	dev := a.as(auth.RoleDeveloper)
	first, second := connect(t, dev, googleDrive("One", "55")), connect(t, dev, googleDrive("Two", "55"))
	dev.want(204, "", "DELETE", drivePathOf(first, ""), nil)
	if len(cloud.revoked) != 0 {
		t.Error("revoking would cut off the other drive of the same account")
	}
	cloud.down = true
	id, err := jobs.Enqueue(t.Context(), a.Store.Queries, a.Box, jobs.Spec{Kind: jobs.DriveCopyKind, Args: jobs.DriveCopyArgs{DriveID: second}})
	if err != nil {
		t.Fatal(err)
	}
	dev.want(204, "", "DELETE", drivePathOf(second, ""), nil)
	if job, err := a.Store.GetJob(t.Context(), id); err != nil || job.State != "canceled" {
		t.Errorf("the copy goes on without its drive: %+v, %v", job, err)
	}
	if a.countRows("SELECT count(*) FROM drives") != 0 {
		t.Error("the drive stays")
	}
}

func TestDriveFiles(t *testing.T) {
	a, _ := driveAPI(t)
	dev := a.as(auth.RoleDeveloper)
	id := connect(t, dev, googleDrive("Mine", "55"))
	code := ""
	entries := []ops.DriveEntry{{Name: "a.txt"}, {Name: "shell.PHP"}, {Name: ".htaccess"}, {Name: ".env.local"}, {Name: "x.phtml."}, {Name: "y.php", Dir: true}}
	driveAgent(t, a, ops.DriveListOut{Entries: entries, Twice: 1, Token: `{"access_token":"new","refresh_token":"r","token_type":"Bearer","expiry":"2030-01-01T00:00:00Z"}`}, &code)
	files := drivePathOf(id, "/files?path=.")
	dev.want(409, "drive_closed", "GET", files, nil)
	dev.want(204, "", "POST", drivePathOf(id, "/open"), nil)

	before := storedDrive(t, a, id)
	out := dev.want(200, "", "GET", files, nil)
	var runs []bool
	for _, e := range out["entries"].([]any) {
		runs = append(runs, e.(map[string]any)["runs"].(bool))
	}
	if !slices.Equal(runs, []bool{false, true, true, true, true, false}) || out["twice"] != float64(1) {
		t.Fatal(out)
	}
	if account, err := jobs.OpenDrive(a.Box, storedDrive(t, a, id)); err != nil || !strings.Contains(account.Token, `"new"`) || string(before.AccountEnc) == string(storedDrive(t, a, id).AccountEnc) {
		t.Error("the new token was not stored", err)
	}
	dev.want(422, "invalid", "GET", drivePathOf(id, "/files?path=../x"), nil)

	// Another session of the same person, and an hour without use.
	token, session, err := a.Auth.StartSession(t.Context(), dev.user, auth.StateFull, auth.Client{IP: "127.0.0.2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	(&person{api: a, user: dev.user, cookie: auth.Cookie(token, false), csrf: session.Csrf}).want(409, "drive_closed", "GET", files, nil)
	for key, grant := range a.driveGrants.open {
		grant.until = time.Now()
		a.driveGrants.open[key] = grant
	}
	dev.want(409, "drive_closed", "GET", files, nil)

	dev.want(204, "", "POST", drivePathOf(id, "/open"), nil)
	code = "sign_in"
	dev.want(502, "sign_in", "GET", files, nil)
	if storedDrive(t, a, id).SignedOut != 1 {
		t.Error("not marked as signed out")
	}
	if err := features.Set(t.Context(), a.Store, "drives", false); err != nil {
		t.Fatal(err)
	}
	dev.want(403, "feature_off", "GET", files, nil)
}

func TestDriveGrantsAreLimited(t *testing.T) {
	var g driveGrants
	now := time.Now()
	for i := range int64(maxDriveGrants + 1) {
		g.add(&db.Session{ID: i, Csrf: "c"}, 1, now.Add(time.Duration(i)))
	}
	if len(g.open) != maxDriveGrants || g.has(&db.Session{Csrf: "c"}, 1, now, false) {
		t.Errorf("%d grants; the oldest makes room", len(g.open))
	}
	if g.has(&db.Session{ID: 1, Csrf: "reused ID"}, 1, now, false) {
		t.Error("another session got the grant")
	}
}

func TestCopyFromDrive(t *testing.T) {
	a, _ := driveAPI(t)
	mine, other := a.site("mine"), a.site("other")
	dev, admin := a.as(auth.RoleDeveloper, mine.ID), a.as(auth.RoleAdmin)
	open := func(p *person) string {
		id := connect(t, p, googleDrive("Mine", "55"))
		p.want(204, "", "POST", drivePathOf(id, "/open"), nil)
		return drivePathOf(id, "/copy")
	}
	path, admins := open(dev), open(admin)
	in := func(key string, id int64, paths ...string) map[string]any {
		return map[string]any{"paths": paths, "folder": "up", key: id}
	}
	dev.want(404, "not_found", "POST", path, in("site_id", other.ID, "a"))
	dev.want(403, "forbidden", "POST", path, in("workspace_id", 1, "a"))
	admin.want(403, "feature_off", "POST", admins, in("workspace_id", 1, "a"))
	for _, bad := range []map[string]any{
		in("site_id", mine.ID, "../a"), in("site_id", mine.ID, "/a"), in("site_id", mine.ID, "."), {"paths": []string{"a"}, "folder": "."},
		{"paths": []string{"a"}, "folder": "../x", "site_id": mine.ID}, {"paths": []string{"a"}, "folder": ".", "site_id": mine.ID, "workspace_id": 1},
		{"paths": []string{}, "folder": ".", "site_id": mine.ID},
	} {
		dev.want(422, "invalid", "POST", path, bad)
	}
	job := int64(dev.want(202, "", "POST", path, in("site_id", mine.ID, "private/a", "b"))["job_id"].(float64))
	got, err := a.Store.GetJob(t.Context(), job)
	if err != nil || got.Title != "Copy 2 entries from Google Drive into mine" || got.LockKey != jobs.DriveCopyLock(dev.user.ID) || *got.SiteID != mine.ID {
		t.Errorf("%+v %v", got, err)
	}
	if a.countRows("SELECT count(*) FROM audit WHERE detail LIKE '%private%'") != 0 || a.countRows("SELECT count(*) FROM audit WHERE action = 'CopyFromDrive' AND detail LIKE '%mine%'") == 0 {
		t.Error("the audit log names paths, or not the site")
	}
	a.exec("UPDATE sites SET state = 'trashed' WHERE id = ?", mine.ID)
	dev.want(404, "not_found", "POST", path, in("site_id", mine.ID, "a"))

	if err := features.Set(t.Context(), a.Store, "coding", true); err != nil {
		t.Fatal(err)
	}
	a.exec("INSERT INTO coding_workspaces (id, name, state, created_at) VALUES (7, 'lab', ?, 1)", jobs.WorkspaceReady)
	admin.want(202, "", "POST", admins, in("workspace_id", 7, "a"))
	admin.want(404, "not_found", "POST", admins, in("workspace_id", 8, "a"))
}

func TestDriveFeature(t *testing.T) {
	a, _ := driveAPI(t)
	owner, dev := a.as(auth.RoleOwner), a.as(auth.RoleDeveloper, a.site("shop").ID)
	id := connect(t, dev, googleDrive("Mine", "55"))
	dev.want(204, "", "POST", drivePathOf(id, "/open"), nil)
	if err := features.Set(t.Context(), a.Store, "cloud", false); err != nil {
		t.Fatal(err)
	}
	owner.want(202, "", "POST", "/system/components", map[string]any{"component": "rclone"}) // drives need it, too
	site, err := a.Store.ListSites(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	job := int64(dev.want(202, "", "POST", drivePathOf(id, "/copy"), map[string]any{"paths": []string{"a"}, "folder": ".", "site_id": site[0].ID})["job_id"].(float64))
	owner.want(202, "", "PUT", "/features/drives", map[string]any{"enabled": false})
	if got, err := a.Store.GetJob(t.Context(), job); err != nil || got.State != "canceled" || len(a.driveGrants.open) != 0 {
		t.Errorf("%+v, %v", got, err)
	}
	owner.want(409, "feature_off", "POST", "/system/components", map[string]any{"component": "rclone"})
}

// A password that somebody else set opens the account, so the drives go. One that people choose themselves keeps them.
func TestPasswordAndDrives(t *testing.T) {
	a, _ := driveAPI(t)
	dev := a.as(auth.RoleDeveloper)
	connect(t, dev, googleDrive("Mine", "55"))
	dev.want(204, "", "PUT", "/account/password", map[string]any{"current": testPassword, "new": "Another long passphrase 7 $"})
	if a.countRows("SELECT count(*) FROM drives") != 1 {
		t.Fatal("the own new password took the drive")
	}
	err := a.Store.Tx(t.Context(), func(q *db.Queries) error {
		_, err := a.Auth.ReplacePassword(t.Context(), q, dev.user)
		return err
	})
	if err != nil || a.countRows("SELECT count(*) FROM drives") != 0 {
		t.Error("the drive stays", err)
	}
}

// signIn is another session of a user who exists.
func (a *testAPI) signIn(u db.User) *person {
	a.t.Helper()
	token, session, err := a.Auth.StartSession(a.t.Context(), u, auth.StateFull, auth.Client{IP: "127.0.0.3"}, nil)
	if err != nil {
		a.t.Fatal(err)
	}
	return &person{api: a, user: u, cookie: auth.Cookie(token, false), csrf: session.Csrf}
}

// The log of a copy names files of a private drive: only the person who started it reads it.
func TestDriveCopyLogIsPrivate(t *testing.T) {
	a, _ := driveAPI(t)
	a.enable("agents")
	site := a.site("shop")
	dev, owner := a.as(auth.RoleDeveloper, site.ID), a.as(auth.RoleOwner)
	id := connect(t, dev, googleDrive("Mine", "55"))
	dev.want(204, "", "POST", drivePathOf(id, "/open"), nil)
	job := int64(dev.want(202, "", "POST", drivePathOf(id, "/copy"), map[string]any{"paths": []string{"a"}, "folder": ".", "site_id": site.ID})["job_id"].(float64))
	if err := a.Store.AddJobLog(t.Context(), db.AddJobLogParams{JobID: job, Line: "Copied diary.txt"}); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/jobs/%d", job)
	if body := dev.do("GET", path, nil).Body.String(); !strings.Contains(body, "diary") {
		t.Fatal(body)
	}
	_, secret, err := a.Auth.NewAPIToken(t.Context(), dev.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ci := &person{api: a, header: map[string][]string{"Authorization": {"Bearer " + secret}}}
	for name, p := range map[string]*person{"owner": owner, "viewer": a.as(auth.RoleViewer, site.ID), "customer": a.as(auth.RoleCustomer, site.ID), "token of the starter": ci} {
		if w := p.do("GET", path, nil); w.Code != 200 || strings.Contains(w.Body.String(), "diary") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if text, failed := owner.robot("bot", `{sites: ["*"], allow: {observe: "*"}}`).use("get_job", map[string]any{"id": job}); failed || strings.Contains(text, "diary") {
		t.Error("an agent reads it", text)
	}

	event := db.Event{Type: "job.log", SiteID: &site.ID, Data: fmt.Sprintf(`{"id":%d,"lines":["diary"],"only":%d}`, job, dev.user.ID)}
	if mayReceive(&auth.Principal{User: owner.user, Session: &db.Session{}}, event) {
		t.Error("an owner gets the lines")
	}
	if mayReceive(&auth.Principal{User: dev.user, Session: &db.Session{}}, db.Event{Type: "job.log", Data: event.Data}) != true {
		t.Error("the starter gets no lines")
	}
	if mayReceive(&auth.Principal{User: dev.user, Token: &db.ApiToken{}}, db.Event{Type: "job.log", Data: event.Data}) {
		t.Error("a token gets the lines")
	}
}

func TestDriveCopiesAreCanceled(t *testing.T) {
	a, cloud := driveAPI(t)
	site := a.site("shop")
	dev, owner := a.as(auth.RoleDeveloper, site.ID), a.as(auth.RoleOwner)
	queue := func() (drive, job int64) {
		drive = connect(t, dev, googleDrive(fmt.Sprint("D", a.countRows("SELECT count(*) FROM jobs")), "55"))
		dev.want(204, "", "POST", drivePathOf(drive, "/open"), nil)
		in := map[string]any{"paths": []string{"a"}, "folder": ".", "site_id": site.ID}
		return drive, int64(dev.want(202, "", "POST", drivePathOf(drive, "/copy"), in)["job_id"].(float64))
	}
	state := func(job int64) string {
		got, err := a.Store.GetJob(t.Context(), job)
		if err != nil {
			t.Fatal(err)
		}
		return got.State
	}
	user := fmt.Sprintf("/users/%d", dev.user.ID)
	drive, first := queue()
	_, second := queue()
	dev.want(204, "", "DELETE", drivePathOf(drive, ""), nil)
	if state(first) != "canceled" || state(second) != "queued" {
		t.Fatal("disconnect", state(first), state(second))
	}
	owner.want(204, "", "PUT", user, map[string]any{"role": "developer", "disabled": false, "site_ids": []int64{site.ID}})
	if state(second) != "queued" {
		t.Fatal("nothing changed")
	}
	owner.want(204, "", "PUT", user, map[string]any{"role": "developer", "disabled": false, "site_ids": []int64{}})
	if state(second) != "canceled" {
		t.Fatal("site taken away")
	}
	a.exec("INSERT INTO site_grants (user_id, site_id) VALUES (?, ?)", dev.user.ID, site.ID)
	dev = a.signIn(dev.user)
	_, third := queue()
	before := len(cloud.revoked)
	owner.want(204, "", "DELETE", user, nil)
	if state(third) != "canceled" || a.countRows("SELECT count(*) FROM drives") != 0 || len(cloud.revoked) == before {
		t.Fatal("deleted", state(third), cloud.revoked)
	}
}

func TestDriveListingLimitsAndLifetime(t *testing.T) {
	a, _ := driveAPI(t)
	dev := a.as(auth.RoleDeveloper)
	id := connect(t, dev, googleDrive("Mine", "55"))
	dev.want(204, "", "POST", drivePathOf(id, "/open"), nil)
	driveAgent(t, a, ops.DriveListOut{}, nil)
	for range maxListings {
		a.listings.enterUpTo(dev.user.ID, maxListings)
	}
	dev.want(429, "too_many", "GET", drivePathOf(id, "/files?path=."), nil)

	var g driveGrants
	session, now := &db.Session{ID: 1, Csrf: "c"}, time.Now()
	g.add(session, 1, now)
	for at := now; at.Before(now.Add(driveLongest)); at = at.Add(driveIdle / 2) {
		if !g.has(session, 1, at, true) {
			t.Fatal("closed while in use", at.Sub(now))
		}
	}
	if g.has(session, 1, now.Add(driveLongest), true) {
		t.Error("open for longer than 8 hours")
	}
}
