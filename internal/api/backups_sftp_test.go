package api

import (
	"strings"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/sftplink"
)

func TestSFTPTarget(t *testing.T) {
	a := newTestAPI(t)
	admin := a.as(auth.RoleAdmin)
	const address = "sftp://me@nas.example.com:23/backups"
	a.as(auth.RoleDeveloper).want(403, "forbidden", "POST", "/backup-targets/sftp-host-key", map[string]any{"repository": address})
	admin.want(422, "invalid", "POST", "/backup-targets/sftp-host-key", map[string]any{"repository": "s3:https://s3.example.com/b"})
	admin.want(422, "invalid", "POST", "/backup-targets/sftp-host-key", map[string]any{"repository": "sftp://me@127.0.0.1/a"})

	_, known, err := sftplink.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	add := func(name string, env ...any) map[string]any {
		return map[string]any{"name": name, "repository": address + "/" + name, "env": env}
	}
	variable := func(name, value string) any { return map[string]any{"name": name, "value": value} }
	admin.want(422, "invalid", "POST", "/backup-targets", add("unknown", variable("SFTP_PASSWORD", "secret")))
	admin.want(422, "invalid", "POST", "/backup-targets", add("own", variable("SFTP_HOST_KEY", known), variable("SFTP_KEY", "x")))
	if got := admin.want(200, "", "POST", "/backup-targets", add("password", variable("SFTP_HOST_KEY", known), variable("SFTP_PASSWORD", "secret"))); got["public_key"] != nil {
		t.Errorf("a key next to the password: %v", got)
	}
	got := admin.want(200, "", "POST", "/backup-targets", add("key", variable("SFTP_HOST_KEY", known)))
	if key, _ := got["public_key"].(string); !strings.HasPrefix(key, "ssh-ed25519 ") {
		t.Fatalf("no public key: %v", got)
	}
	target, err := a.Store.GetBackupTarget(t.Context(), int64(got["id"].(float64)))
	if err != nil {
		t.Fatal(err)
	}
	place, err := jobs.OpenTarget(a.Box, target)
	if err != nil || len(place.Env) != 2 || place.Env[1].Name != sftplink.KeyVar {
		t.Errorf("stored: %v, %v", place, err)
	}
}
