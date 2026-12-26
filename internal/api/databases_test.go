package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// newDataAPI is an API with databases switched on and an agent that has only MariaDB.
func newDataAPI(t *testing.T) *testAPI {
	t.Helper()
	a := newTestAPI(t)
	if err := features.Set(t.Context(), a.Store, "databases", true); err != nil {
		t.Fatal(err)
	}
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
				res := proto.Response{Done: true, Output: json.RawMessage(`{}`)}
				if strings.Contains(string(req.Input), "postgresql") {
					res = proto.Response{Done: true, Error: proto.Errorf("not_found", "postgresql is not installed")}
				}
				_ = proto.Write(conn, res)
			}
			conn.Close()
		}
	}()
	a.Agent = &ops.Client{Socket: socket}
	return a
}

func (a *testAPI) database(site db.Site, name string) (db.Database, string) {
	a.t.Helper()
	d, err := jobs.AddDatabase(a.t.Context(), a.Store.Queries, a.Box, site.ID, "mariadb", name)
	if err == nil {
		err = a.Store.SetDatabaseState(a.t.Context(), db.SetDatabaseStateParams{State: jobs.DatabaseActive, ID: d.ID})
	}
	if err != nil {
		a.t.Fatal(err)
	}
	password, err := jobs.DatabasePassword(a.Box, d)
	if err != nil {
		a.t.Fatal(err)
	}
	return d, password
}

func TestDatabaseAccess(t *testing.T) {
	a := newDataAPI(t)
	mine, other := a.site("mine"), a.site("other")
	a.database(mine, "mine")
	foreign, _ := a.database(other, "other")
	dev := a.as(auth.RoleDeveloper, mine.ID)
	path := fmt.Sprintf("/databases/%d", foreign.ID)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"DELETE", path, nil}, {"POST", path + "/password", nil}, {"PUT", path + "/password", nil}, {"POST", path + "/ldb", nil},
		{"POST", path + "/dump", nil}, {"POST", path + "/import", map[string]any{"path": "app/a.sql"}},
		{"POST", "/databases", map[string]any{"engine": "mariadb", "name": "x", "site_id": other.ID}},
	} {
		dev.want(404, "not_found", c.method, c.path, c.body)
	}
	for _, query := range []string{"", fmt.Sprintf("?site_id=%d", other.ID)} {
		if body := dev.do("GET", "/databases"+query, nil).Body.String(); strings.Contains(body, `"other"`) {
			t.Errorf("list%s shows a foreign database: %s", query, body)
		}
	}
}

func TestCreateDatabase(t *testing.T) {
	a := newDataAPI(t)
	site := a.site("shop")
	p := a.as(auth.RoleDeveloper, site.ID)
	input := func(engine, name string) map[string]any {
		return map[string]any{"engine": engine, "name": name, "site_id": site.ID}
	}
	p.want(409, "engine_missing", "POST", "/databases", input("postgresql", "shop"))
	p.want(422, "invalid", "POST", "/databases", input("mariadb", "Shop; DROP"))
	p.want(422, "invalid", "POST", "/databases", map[string]any{"engine": "mariadb", "name": "shop"})
	p.want(202, "", "POST", "/databases", input("mariadb", "shop"))
	p.want(422, "invalid", "POST", "/databases", input("mariadb", "shop"))
	rows, err := a.Store.ListDatabases(t.Context())
	if err != nil || len(rows) != 1 || rows[0].State != jobs.DatabasePending {
		t.Fatalf("databases: %+v %v", rows, err)
	}
	p.want(409, "conflict", "POST", fmt.Sprintf("/databases/%d/dump", rows[0].ID), nil)
	p.want(202, "", "DELETE", fmt.Sprintf("/databases/%d", rows[0].ID), nil)
}

func TestImportPath(t *testing.T) {
	a := newDataAPI(t)
	site := a.site("shop")
	d, _ := a.database(site, "shop")
	p, path := a.as(auth.RoleDeveloper, site.ID), fmt.Sprintf("/databases/%d/import", d.ID)
	for _, bad := range []string{"", "../other/app/a.sql", "app/../../other/a.sql", "logs/access.log", "/etc/passwd"} {
		p.want(422, "invalid", "POST", path, map[string]any{"path": bad})
	}
	p.want(202, "", "POST", path, map[string]any{"path": "app/a.sql"})
}

func TestDatabaseSecrets(t *testing.T) {
	a := newDataAPI(t)
	site := a.site("shop")
	d, password := a.database(site, "shop")
	p, path := a.as(auth.RoleDeveloper, site.ID), fmt.Sprintf("/databases/%d", d.ID)

	ldbSecretFile = filepath.Join(t.TempDir(), "secret")
	p.want(409, "ldb_missing", "POST", path+"/ldb", nil)
	if err := os.WriteFile(ldbSecretFile, []byte(strings.Repeat("s", 64)), 0o600); err != nil {
		t.Fatal(err)
	}
	login := p.want(200, "", "POST", path+"/ldb", nil)
	if login["url"] != "http://localhost:8444/sso.php" || login["token"] == "" {
		t.Fatalf("login: %v", login)
	}
	owner, err := a.Auth.PrincipalFor(t.Context(), a.user(auth.RoleOwner).ID)
	if err != nil {
		t.Fatal(err)
	}
	at := &request{https: true, host: "2001:db8::5", who: owner, detail: map[string]any{}}
	if _, err := a.OpenLdb(context.WithValue(t.Context(), ctxKey{}, at), apigen.OpenLdbRequestObject{ID: d.ID}); err == nil || !strings.Contains(err.Error(), "IPv6") {
		t.Errorf("at an IPv6 address: %v", err)
	}
	a.exec("UPDATE sessions SET reauth_at = 1")
	p.want(403, "reauth_required", "POST", path+"/ldb", nil) // as good as the password
	a.exec("UPDATE sessions SET reauth_at = strftime('%s','now')")
	p.want(202, "", "PUT", path+"/password", nil)
	for _, get := range []string{"/databases", "/jobs", "/sites/" + itoa(int(site.ID))} {
		if body := p.do("GET", get, nil).Body.String(); strings.Contains(body, password) {
			t.Errorf("%s shows the password", get)
		}
	}
	if got := p.want(200, "", "POST", path+"/password", nil)["password"]; got != password {
		t.Fatalf("password: %v", got)
	}
	var leaked int
	if err := a.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM audit WHERE instr(detail || target, ?) > 0", password).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("the audit log holds the password: %d %v", leaked, err)
	}
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sessions SET reauth_at = 1"); err != nil {
		t.Fatal(err)
	}
	p.want(403, "reauth_required", "POST", path+"/password", nil)
}

func TestLdbURL(t *testing.T) {
	for _, c := range []struct {
		in   request
		want string
	}{
		{request{host: "localhost"}, "http://localhost:8444/sso.php"},
		{request{host: "::1"}, "http://127.0.0.1:8444/sso.php"},
		{request{host: "127.0.0.2"}, "http://127.0.0.2:8444/sso.php"},
		{request{host: "192.0.2.1"}, "http://127.0.0.1:8444/sso.php"},
		{request{host: "panel.example.com", https: true}, "https://panel.example.com:844/sso.php"},
	} {
		if got := ldbURL(&c.in); got != c.want {
			t.Errorf("%s: %s", c.in.host, got)
		}
	}
}

func TestBackupTargets(t *testing.T) {
	a := newDataAPI(t)
	p := a.as(auth.RoleAdmin)
	s3 := func(repository string, env ...map[string]string) map[string]any {
		return map[string]any{"name": "remote", "repository": repository, "env": env}
	}
	key := map[string]string{"name": "AWS_SECRET_ACCESS_KEY", "value": "very-secret-key"}
	for _, bad := range []map[string]any{
		s3("sftp:user@host:/backups"), s3("gdrive:BulwarkCP"), s3("/srv/backups"), s3("s3:https://user:pass@s3.example.com/bucket"),
		s3("s3:https://s3.example.com/bucket", map[string]string{"name": "LD_PRELOAD", "value": "/tmp/x"}), s3("local:main", key),
	} {
		p.want(422, "invalid", "POST", "/backup-targets", bad)
	}
	created := p.want(200, "", "POST", "/backup-targets", s3("s3:https://s3.example.com/bucket", key))
	password, _ := created["password"].(string)
	if len(password) < 32 {
		t.Fatalf("password: %q", password)
	}
	if body := p.do("GET", "/backup-targets", nil).Body.String(); strings.Contains(body, password) || strings.Contains(body, key["value"]) || !strings.Contains(body, "s3.example.com") {
		t.Fatalf("list: %s", body)
	}

	mine, other := a.site("mine"), a.site("other")
	dev := a.as(auth.RoleDeveloper, mine.ID)
	if rows := dev.list("/backup-targets"); len(rows) != 1 || rows[0]["repository"] != "" || rows[0]["name"] != "remote" {
		t.Errorf("somebody with one site sees %v", rows)
	}
	backups, foreign := fmt.Sprintf("/sites/%d/backup", mine.ID), fmt.Sprintf("/sites/%d/backup", other.ID)
	plan := map[string]any{"target_id": created["id"], "hour": 3, "keep_daily": 7, "keep_weekly": 4, "keep_monthly": 6, "enabled": true}
	dev.want(409, "no_backup_plan", "POST", backups+"s", nil)
	dev.want(404, "not_found", "PUT", foreign+"-plan", plan)
	dev.want(404, "not_found", "POST", foreign+"s", nil)
	plan["keep_daily"] = 0
	dev.want(422, "invalid", "PUT", backups+"-plan", plan)
	plan["keep_daily"] = 7
	if w := dev.do("PUT", backups+"-plan", plan); w.Code != http.StatusOK {
		t.Fatalf("plan: %d %s", w.Code, w.Body)
	}
	if got := dev.want(200, "", "GET", backups+"-plan", nil); got["target_id"] != created["id"] || got["enabled"] != true {
		t.Fatalf("plan: %v", got)
	}
	dev.want(202, "", "POST", backups+"s", nil)
	dev.want(422, "invalid", "POST", backups+"s/restore", map[string]any{"snapshot": "latest", "in_place": true})
	dev.want(422, "invalid", "POST", backups+"s/restore", map[string]any{"snapshot": "aabbccdd", "in_place": true, "files": false})
	dev.want(202, "", "POST", backups+"s/restore", map[string]any{"snapshot": "aabbccdd", "in_place": true})

	target := fmt.Sprintf("/backup-targets/%v", created["id"])
	p.want(409, "in_use", "DELETE", target, nil)
	plan["enabled"] = false
	dev.do("PUT", backups+"-plan", plan)
	if w := p.do("DELETE", target, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
}
