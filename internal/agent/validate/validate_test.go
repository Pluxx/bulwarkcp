package validate

import (
	"strings"
	"testing"
)

func TestRules(t *testing.T) {
	cases := []struct {
		name string
		rule func(string) error
		ok   []string
		bad  []string
	}{
		{"WorkerName", WorkerName, []string{"a", "queue1"}, []string{"", "1a", "a-b", "a@b", "a.service", "a\n", "../a"}},
		{"HelperName", HelperName, []string{"a", "second-opinion", strings.Repeat("a", 30)}, []string{"", "1a", "-a", "--help", "A", "a b", "a/b", "../a", "a\n", "a`id`", "ä", strings.Repeat("a", 31)}},
		{"HelperNote", HelperNote, []string{"Before a merge: --- \"$(id)\"", "für Überblick", strings.Repeat("ü", 300)}, []string{"", "a\nb", "a\rb", "a\x1b[31m", "a\u2028b", "a\u202eb", "a\x00", strings.Repeat("a", 301)}},
		{"WordPressSlug", WordPressSlug, []string{"akismet", "a.b_c-d"}, []string{"", ".", "..", ".git", "-rf", "a/b", "a\n", "a b"}},
		{"SiteName", SiteName, []string{"a", "shop1"}, []string{"", "1a", "A", "a-b", "a\n", "root ", "aaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{"Domain", Domain, []string{"example.com", "*.example.com", "xn--mller-kva.de"}, []string{"", "localhost", "a..b", "1.2.3.4", "a.com;", "-a.com", "a.com\n", "*.*.com", "exa mple.com"}},
		{"RelPath", RelPath, []string{".", "public", "a/b c.txt", "..foo"}, []string{"", "/", "..", "../a", "a/../b", "a//b", "a/", "a\nb", "a;b", "a$b", "a%n", "a\x00"}},
		{"CIDR", CIDR, []string{"1.2.3.4", "10.0.0.0/8", "::1", "2001:db8::/32"}, []string{"", "10.0.0.1/8", "fe80::1%eth0", "all", "1.2.3.4;"}},
		{"EnvValue", EnvValue, []string{"", "a $b %c \"d\""}, []string{"a\nb", "\x00", "\xff"}},
		{"RedirectTarget", RedirectTarget, []string{"/new", "https://example.com/a?b=c"}, []string{"", "//evil.com", "javascript:alert(1)", "https://a.com/;x", "https://a.com/$host"}},
		{"GitURL", GitURL, []string{"https://github.com/a/b.git", "git@github.com:a/b.git"}, []string{"", "file:///etc", "ext::sh", "http://a.com/b", "https://u:p@a.com/b", "git@-o:a", "git@a.com:-x", "--upload-pack=x"}},
		{"BackupRepository", BackupRepository, []string{"s3:https://s3.example.com/b", "rest:https://192.168.1.5:8000/", "s3:https://[fd00::5]:9000/b", "s3:https://nas.lan/b", "b2:bucket:path", "local:main", "gdrive:My Backups", "onedrive:a",
			"sftp://me@nas.lan/a", "sftp://u1-sub2@u1.your-storagebox.de:23/bulwark/web1", "sftp://me@[fd00::5]:22//srv/a/"}, []string{
			"sftp://nas.lan/a", "sftp://me:pw@nas.lan/a", "sftp://me@nas.lan", "sftp://me@nas.lan/", "sftp://me@nas.lan/../a", "sftp://me@nas.lan/a/../b", "sftp://me@nas.lan///a", "sftp://me@nas.lan/a?x=1",
			"sftp://me@nas.lan:0/a", "sftp://me@nas.lan:70000/a", "sftp://-o@nas.lan/a", "sftp://me@localhost/a", "sftp://me@127.0.0.1/a", "sftp://me@nas.lan/a b", "sftp:me@nas.lan:/a",
			"rest:https://user:pass@backup.example.com/", "s3:https://key@s3.example.com/b",
			"s3:https://127.0.0.1:9000/b", "rest:https://localhost/", "rest:https://LOCALHOST./", "rest:https://a.localhost/", "rest:https://[::1]/", "rest:https://[::ffff:127.0.0.1]/",
			"rest:https://0.0.0.0/", "s3:https://169.254.169.254/b", "s3:https://[fe80::1%25eth0]/b", "s3:https://100.100.100.200/b", "s3:https://[fd00:a9fe:a9fe::1]/b", "s3:https://[fd00:42::42]/b",
			"gdrive:", "gdrive:../x", "gdrive:a/b", "gdrive: a", "gdrive:a ", "gdrive:a.", "gdrive:-a", "onedrive:a\nb", "onedrive:a\x00", "gdrive:a:b", "onedrive:ä", "gdrive:%n", "gdrive:$a", "rclone:x:y", "", "/etc", "sftp:a:/b", "s3:http://a.com/b", "local:../x"}},
		{"ZipName", ZipName, []string{"shop-20261225T020000Z.zip"}, []string{"", "shop.zip", "../shop-20261225T020000Z.zip", "-20261225T020000Z.zip", "shop-20261225T020000Z.zip\n", "shop-20261225T020000Z.zip/x", "Shop-20261225T020000Z.zip", "shop-20261225T020000Z.zip.zip"}},
		{"ZipPassword", ZipPassword, []string{"correct horse", `a"b'c\d$e%f;g`, strings.Repeat("a", 64)}, []string{"", "elevenchars", "correct horse\n", "correct\x00horse!", " correct horse", "correct horse ", "pässwörter-lang", strings.Repeat("a", 65)}},
		{"CloudCredential", CloudCredential, []string{"1234-abc.apps.googleusercontent.com", "GOCSPX-a_b", "xYz8Q~a.b-c_d"}, []string{"", "a b", "a\nb", "a%(b)s", "`a`", `"a"`, "a;b", "a#b", `a\b`, "ä", strings.Repeat("a", 513)}},
		{"TenantID", TenantID, []string{"12345678-90ab-cdef-1234-567890abcdef"}, []string{"", "common", "contoso.com", "../x", "12345678-90ab-cdef-1234-567890abcdef\n"}},
		{"DriveID", DriveID, []string{"b!Eqwerty_-7", "1234567890"}, []string{"", "a/b", "a\n", "..", "a b"}},
		{"CloudToken", CloudToken, []string{`{"access_token":"ya29.a","token_type":"Bearer","refresh_token":"1//0a!*$","expiry":"2026-12-25T02:00:00Z"}`}, []string{
			"", "{}", `"a"`, `{"access_token":"a","token_type":"Bearer","refresh_token":"","expiry":"2026-12-25T02:00:00Z"}`,
			`{"access_token":"a\nb","token_type":"Bearer","refresh_token":"b","expiry":"2026-12-25T02:00:00Z"}`, `{"access_token":"a%(b)s","token_type":"Bearer","refresh_token":"b","expiry":"2026-12-25T02:00:00Z"}`,
			`{"access_token":"a","token_type":"Bearer","refresh_token":"b","expiry":"2026-12-25T02:00:00Z"} {}`, `{"access_token":"a","token_type":"Bearer","refresh_token":"b","expiry":"2026-12-25T02:00:00Z","type":"x"}`,
			"{\"access_token\":\"a\",\n\"token_type\":\"Bearer\",\"refresh_token\":\"b\"}",
		}},
		{"NginxSnippet", NginxSnippet, []string{
			"", "add_header X-A \"b; }\" always;", "location ~ \\.pdf$ { expires 7d; }", "rewrite \"^/a/([0-9]{2})$\" /b/$1 last;", "# note\nreturn 301 https://a.com${request_uri};",
		}, []string{
			"root /etc;", "rewrite ^/a{2}$ /b;", "alias /;", "}", "location / {", "} server { listen 80;", "proxy_pass http://169.254.169.254;", "include /etc/passwd;",
			"return 200 'a", "add_header a b", "location / { root /; }", "access_log /x;", "error_page 404 /../x;", "; ;", "lua_code x;", "add_header a \"b\"root /;",
		}},
		{"SSHPublicKey", SSHPublicKey, []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl a@b"}, []string{"", "command=\"x\" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl", "ssh-ed25519 AAAA"}},
		{"CalendarSpec", CalendarSpec, []string{"*:0/5", "Mon..Fri 08:00"}, []string{"", "a\nb", "-x", "a;b", "%n"}},
		{"PanelVersion", PanelVersion, []string{"0.1.0", "1.20.3~beta1"}, []string{"", "v1", "-1", "1:2", "1/../2", "1 2", "1\n", "1\x00", "1=2", "1;2", "1$2", "1%s", "1-2", "１"}},
		{"SiteTitle", SiteTitle, []string{"Dana's \"Shop\" & <Café>", "a"}, []string{"", " ", "a\nb", "a\x00", "\xff", strings.Repeat("ä", 101)}},
		{"WordPressUser", WordPressUser, []string{"dana", "dana@example.com"}, []string{"", "a b", "a\n", "a'b", "ä", "<b>", strings.Repeat("a", 61)}},
		{"WordPressPassword", WordPressPassword, []string{"correct horse", `$x 'y' "z" \\ %n;`, strings.Repeat("ä", 12)}, []string{"", "elevenchars", " correct horse", "correct horse ", "correct\nhorse", "correct horse\x00", strings.Repeat("a", 513)}},
		{"Email", Email, []string{"dana@example.com", "o'neil+wp@Example.co.uk"}, []string{"", "dana", "@example.com", "dana@", "dana@localhost", "a@b@example.com", "Dana <dana@example.com>", "dana@example.com\n", "dana@*.example.com", "dana@1.2.3.4", "dänä@example.com", strings.Repeat("a", 90) + "@example.com"}},
		{"TimeZone", TimeZone, []string{"Europe/Berlin", "Etc/UTC", "UTC", "America/Argentina/Buenos_Aires", "Etc/GMT+5"}, []string{
			"", "Local", "localtime", "posixrules", "right/UTC", "posix/Europe/Berlin", "Europe/Atlantis", "../etc/shadow", "Europe/../Etc/UTC", "/etc/localtime", "-h", "Europe/Berlin\n", "UTC\x00", "UTC;id", "$TZ", "%n", "Europe/Bérlin",
		}},
		{"PackageName", PackageName, []string{"nginx", "libstdc++6", "libc6:i386", "php8.4-cli"}, []string{"", "a", "-y", "nginx=1.0", "nginx/noble", "nginx*", "NGINX", "nginx curl", "nginx\n", "nginx\x00", "a%n", "$a", "a;b", "ngınx", "nginx:"}},
		{"DiskName", DiskName, []string{"sda", "sdab", "nvme0n1"}, []string{"", "sda1", "nvme0", "nvme0n1p1", "../sda", "/dev/sda", "sda\n", "sda\x00", "-a", "sd$", "dm-0", "ｓda"}},
		{"Component", Component, []string{"mariadb", "node24", "frankenphp8.5", "rclone", "smartmontools"}, []string{"", "nodex", "mariadb2", "xmariadb", "frankenphp", "frankenphp8.6"}},
		{"WorkerScript", WorkerScript, []string{"index.php", "api/my worker.php", "wörker.php"}, []string{
			"", ".", "index", "index.PHP", "/index.php", "../index.php", "a/../index.php", "index.php\n", "index.php\x00", "-x.php/../a.php", "a.php/b.php", ".hidden.php", "a/.b/c.php",
			"{env.SECRET}.php", "a$b.php", "a%2e.php", "a;b.php", "a\"b.php", "a'b.php", "a`b.php", "a?b.php", "a#b.php", "a\\b.php", "a\xff.php",
		}},
	}
	for _, c := range cases {
		for _, s := range c.ok {
			if err := c.rule(s); err != nil {
				t.Errorf("%s refused %q: %v", c.name, s, err)
			}
		}
		for _, s := range c.bad {
			if c.rule(s) == nil {
				t.Errorf("%s accepted %q", c.name, s)
			}
		}
	}
}

func TestPHPWorkers(t *testing.T) {
	for _, c := range []struct {
		runtime, script   string
		workers, children int
		field             string
	}{
		{"", "", 0, 5, ""},
		{"fpm", "", 0, 5, ""},
		{"frankenphp", "", 0, 5, ""},
		{"frankenphp", "index.php", 1, 5, ""},
		{"frankenphp", "index.php", 5, 5, ""},
		{"", "index.php", 0, 5, "runtime"},
		{"fpm", "", 1, 5, "runtime"},
		{"frankenphp", "", 1, 5, "worker_script"},
		{"frankenphp", "index.php", 0, 5, "workers"},
		{"frankenphp", "index.php", -1, 5, "workers"},
		{"frankenphp", "index.php", 6, 5, "workers"},
	} {
		err := PHPWorkers(c.runtime, c.script, c.workers, c.children)
		if (err == nil) != (c.field == "") || err != nil && !strings.HasPrefix(err.Error(), c.field+": ") {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func FuzzNginxSnippet(f *testing.F) {
	f.Add("location / { return 301 /a; }")
	f.Add("add_header a \"b\\\"\";")
	f.Fuzz(func(_ *testing.T, s string) { _ = NginxSnippet(s) })
}

func TestFilePath(t *testing.T) {
	for name, want := range map[string][2]bool{ // FilePath, RelPath
		"a/b.txt":      {true, true},
		".":            {true, true},
		"it's $5.pdf":  {true, false},
		`say "hi".txt`: {true, false},
		"[id].vue":     {true, true},
		"../x":         {false, false},
		"a/../../x":    {false, false},
		"/etc/passwd":  {false, false},
		"a\nb":         {false, false},
		"a\xffb":       {false, false},
		"a/":           {false, false},
	} {
		if got := [2]bool{FilePath(name) == nil, RelPath(name) == nil}; got != want {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
}
