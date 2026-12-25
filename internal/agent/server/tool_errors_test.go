package server

import (
	"errors"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/exec"
)

func TestNginxError(t *testing.T) {
	const own, other = "/etc/bulwarkcp/nginx/sites/shop.conf", "/etc/bulwarkcp/nginx/sites/victim.conf"
	emerg := "nginx: [warn] \"ssl_stapling\" ignored\nnginx: [emerg] "
	for _, c := range []struct{ output, own, want string }{
		{emerg + `unknown directive "foo" in ` + own + ":12\nnginx: configuration file /etc/nginx/nginx.conf test failed\n", own, `unknown directive "foo" in line 12 of this site's config`},
		{emerg + `unknown directive "s3cret" in ` + other + ":3", own, `unknown directive "…" in the config of another site`},
		{emerg + `unknown directive "s3cret" in ` + other + ":3", "", `unknown directive "…" in ` + other + ":3"},
		{emerg + `unknown directive "root:x"0:0" in /etc/passwd:1`, own, `unknown directive "…" in /etc/passwd:1`},
		{emerg + "unknown directive \"s3cret\nmore\" in /etc/shadow:1", own, `unknown directive "…"`},
		{emerg + `cannot load certificate "/etc/bulwarkcp/certs/a/fullchain.pem": BIO_new_file() failed`, "", `cannot load certificate "/etc/bulwarkcp/certs/a/fullchain.pem": BIO_new_file() failed`},
		{`2026/12/24 03:09:45 [emerg] 67440#67440: open() "/srv/sites/shop/logs/access.log" failed (2: No such file or directory)`, own, `open() "/srv/sites/shop/logs/access.log" failed (2: No such file or directory)`},
		{`2026/12/24 03:09:45 [emerg] 67440#67440: open() "/srv/sites/victim/logs/access.log" failed (2: No such file or directory)`, own, `open() "…" failed (2: No such file or directory)`},
		{"Failed: s3cret", own, `run "nginx -t" on the server to see why`},
	} {
		if got := nginxError(c.output, c.own); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}

func TestDatabaseError(t *testing.T) {
	for output, want := range map[string]string{
		"ERROR 1062 (23000) at line 3: Duplicate entry 'o's3cret' for key 'users.email'":                                                            `ERROR 1062 (23000) at line 3: Duplicate entry "…"`,
		"ERROR 1064 (42000) at line 1: You have an error in your SQL syntax; check the manual for the right syntax to use near 's3cret' at line 1":  `ERROR 1064 (42000) at line 1: You have an error in your SQL syntax; check the manual for the right syntax to use …`,
		"ERROR 1273 (HY000) at line 9: Unknown collation: 'utf8mb4_0900_ai_ci'":                                                                     `ERROR 1273 (HY000) at line 9: Unknown collation: 'utf8mb4_0900_ai_ci'`,
		"ERROR 1146 (42S02) at line 9: Table 'shop.x' doesn't exist":                                                                                `ERROR 1146 (42S02) at line 9: Table 'shop.x' doesn't exist`,
		"psql:<stdin>:4: NOTICE:  s3cret\npsql:<stdin>:5: ERROR:  relation \"users\" already exists\nLINE 1: s3cret\nDETAIL:  Key (email)=(s3cret)": `psql:<stdin>:5: ERROR:  relation "users" already exists`,
		"ERROR:  syntax error at or near \"s3cret\"\nLINE 1: ALTER ROLE x PASSWORD s3cret":                                                          `ERROR:  syntax error at or …`,
		"mariadb-dump: Couldn't execute 'show fields from `v`': View 'shop.v' references invalid table(s) (1356)":                                   `mariadb-dump: Couldn't execute a query: View 'shop.v' references invalid table(s) (1356)`,
		"s3cret": "it gave no reason that can be shown here",
	} {
		var got *exec.Error
		if !errors.As(databaseError(&exec.Error{Name: "psql", Code: 1, Output: output}), &got) || got.Output != want || strings.Contains(got.Error(), "s3cret") {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	if err := errors.New("x"); !errors.Is(databaseError(err), err) || databaseError(nil) != nil {
		t.Error("another error was changed")
	}
}

func TestSSHDError(t *testing.T) {
	err := sshdError(&exec.Error{Name: "sshd", Code: 255, Output: "/etc/ssh/sshd_config.d/a.conf: line 3: Bad configuration option: s3cret\n/etc/ssh/sshd_config line 9: Directive 's3cret' is not allowed\n"})
	if s := err.Error(); strings.Contains(s, "s3cret") || !strings.Contains(s, "a.conf: line 3: Bad configuration option") {
		t.Error(s)
	}
}
