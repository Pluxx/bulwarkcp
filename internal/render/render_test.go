package render

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var ubuntu = Server{User: "www-data", Group: "www-data", IPv6: true}
var nginxOrg = Server{User: "nginx", Group: "nginx", IPv6: true, HTTP2Directive: true, HTTP3: true}

func site(kind string, change func(*SiteInput)) SiteInput {
	s := SiteInput{Server: ubuntu, Path: "/usr/local/bin:/usr/bin:/bin",
		Name: "demo", Kind: kind, Domains: []string{"example.com", "www.example.com"}, Docroot: "public",
		PHP:    ops.PHPSettings{MemoryMB: 256, UploadMB: 64, MaxExecutionS: 60, MaxChildren: 5},
		Limits: ops.Limits{MemoryMB: 512, CPUPercent: 100, Tasks: 128}}
	if change != nil {
		change(&s)
	}
	return s
}

func golden(t *testing.T, name string, files []File) {
	t.Helper()
	var b strings.Builder
	for _, f := range files {
		b.WriteString("===== " + f.Path + " " + f.Mode.String() + "\n" + f.Content)
	}
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != b.String() {
		t.Errorf("%s differs; run go test ./internal/render -update and read the diff\n%s", path, b.String())
	}
}

func TestSiteFiles(t *testing.T) {
	cases := map[string]SiteInput{
		"static": site("static", nil),
		"php": site("php", func(s *SiteInput) {
			s.PHPVersion, s.FrontController, s.Server = "8.3", true, nginxOrg
			s.Certificate, s.HTTPSRedirect, s.HSTS = "example.com", true, true
			s.RedirectDomains = []string{"example.net"}
			s.MemcachedMB, s.RedisMB = 64, 128
			s.LockCode, s.WritablePaths = true, []string{"var", "public/up loads"}
			s.Env = []ops.Env{{Name: "APP_ENV", Value: "prod"}}
		}),
		"app": site("app", func(s *SiteInput) {
			s.Docroot, s.Port = ".", 3000
			s.Exec = []string{"/usr/bin/node", "server.js", "100% $HOME", ";", `a"b\`}
			s.Env = []ops.Env{{Name: "KEY", Value: "a $b `c` \"d\" \\ %h #"}, {Name: "PORT", Value: "1"}}
		}),
		"proxy": site("proxy", func(s *SiteInput) {
			s.Port, s.Certificate, s.Snippet = 9000, "example.com", "rewrite ^/old/(.*)$ /new/$1 last;"
		}),
		"proxy-streaming": site("proxy", func(s *SiteInput) {
			s.Port, s.UploadMB, s.Streaming = 9000, 2048, true
		}),
		"access": site("static", func(s *SiteInput) {
			s.BasicAuth = []ops.BasicAuth{{User: "me", Hash: "$2y$10$abc"}}
			s.AllowIPs, s.DenyIPs = []string{"10.0.0.0/8"}, []string{"10.1.0.0/16"}
			s.RateLimitRPS, s.HotlinkProtection = 10, true
			s.Redirects = []ops.Redirect{{From: "/old%20page", To: "/new", Code: 301}, {From: "/x", To: "https://example.org/?a=1", Code: 302}}
			s.Snippet = "client_max_body_size 5m;\nlocation /api { return 200 ok; }"
		}),
		"frankenphp": site("php", func(s *SiteInput) {
			s.PHPVersion, s.PHP.Runtime, s.LockCode = "8.5", "frankenphp", true
		}),
		"frankenphp-worker": site("php", func(s *SiteInput) {
			s.PHPVersion, s.PHP.Runtime, s.Docroot = "8.5", "frankenphp", "current/public"
			s.PHP.WorkerScript, s.PHP.Workers, s.PHP.MaxChildren = "my worker.php", 2, 2
			s.Env = []ops.Env{{Name: "APP_ENV", Value: "prod"}}
		}),
		"php-settings": site("php", func(s *SiteInput) {
			s.PHPVersion = "8.4"
			s.PHP.Timezone, s.PHP.MaxInputVars, s.PHP.SessionMinutes, s.PHP.Opcache = "America/Argentina/Buenos_Aires", 5000, 90, "off"
		}),
		"php-settings-frankenphp": site("php", func(s *SiteInput) {
			s.PHPVersion, s.PHP.Runtime = "8.5", "frankenphp"
			s.PHP.Timezone, s.PHP.MaxInputVars, s.PHP.SessionMinutes, s.PHP.Opcache = "Europe/Berlin", 5000, 90, "off"
		}),
		"performance": site("php", func(s *SiteInput) {
			s.PHPVersion, s.FrontController, s.Performance, s.LockCode = "8.3", true, "fast", true
			s.PageCacheSeconds, s.PageCacheMB, s.PageCacheExclude = 30, 200, []string{"/shop/", "/", "/a%20b.c"}
		}),
		"performance-frankenphp": site("php", func(s *SiteInput) {
			s.PHPVersion, s.PHP.Runtime, s.Performance = "8.5", "frankenphp", "fast"
			s.PageCacheSeconds, s.PageCacheMB = 600, 10
		}),
		"page-cache-app": site("app", func(s *SiteInput) {
			s.Docroot, s.Port, s.Exec, s.PageCacheSeconds, s.PageCacheMB = ".", 3000, []string{"/usr/bin/node"}, 600, 50
		}),
		"logins": site("php", func(s *SiteInput) {
			s.PHPVersion, s.PHP.MaxChildren, s.PHPPerVisitor = "8.4", 80, 0
			s.LoginLimit, s.LoginPaths = 10, []string{"/wp-login.php", "/a%22%20$b/", "/"}
		}),
		"logins-frankenphp": site("php", func(s *SiteInput) {
			s.PHPVersion, s.PHP.Runtime, s.LoginLimit, s.LoginPaths = "8.5", "frankenphp", 10, []string{"/login"}
		}),
		"mail": site("php", func(s *SiteInput) {
			s.PHPVersion, s.Mail, s.MailRelay, s.UID, s.RedirectDomains = "8.3", true, true, 1001, []string{"example.net"}
			s.MailDomains = []string{"example.com", "example.net", "bank.example"} // the last isn't the site's
		}),
		"mail-frankenphp": site("php", func(s *SiteInput) {
			s.PHPVersion, s.PHP.Runtime, s.Mail = "8.5", "frankenphp", true // without a provider
		}),
		"folders": site("php", func(s *SiteInput) {
			s.PHPVersion, s.FrontController = "8.4", true
			s.BasicAuth, s.ProtectedPaths = []ops.BasicAuth{{User: "me", Hash: "$2y$10$abc"}}, []string{"/admin/", "/index.php/a%22%20$b.c/d"}
			s.PageCacheSeconds, s.PageCacheMB = 30, 200
			s.ErrorPages = []ops.ErrorPage{{Code: 404, Path: "/errors/404.html"}, {Code: 503, Path: "/503.html"}}
		}),
		"folders-frankenphp": site("php", func(s *SiteInput) {
			s.PHPVersion, s.PHP.Runtime, s.Snippet = "8.5", "frankenphp", "error_page 401 /index.php;"
			s.BasicAuth, s.ProtectedPaths = []ops.BasicAuth{{User: "me", Hash: "$2y$10$abc"}}, []string{"/admin"}
			s.ErrorPages = []ops.ErrorPage{{Code: 500, Path: "/500.html"}}
		}),
		"workers": site("static", func(s *SiteInput) {
			s.ErrorPages = []ops.ErrorPage{{Code: 403, Path: "/403.html"}, {Code: 404, Path: "/404.html"}}
			queue := ops.Worker{Name: "queue", Count: 2, MemoryMB: 128, MaxHours: 12}
			s.WorkerUnits = []WorkerUnit{{Worker: queue, Site: s.Name, Exec: []string{"/usr/bin/php8.4", "bin/console", "100% $HOME", ";", `a"b\`}, Path: s.Path,
				Home: siteops.HomeDir(s.Name), Sandbox: siteops.JobSandbox(s.Name), EnvFile: siteops.EnvironmentFile(s.Name)}}
		}),
		"maintenance": site("php", func(s *SiteInput) { s.PHPVersion, s.Maintenance = "8.3", true }),
		"suspended":   site("static", func(s *SiteInput) { s.Suspended, s.Maintenance = true, true }),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			files, err := SiteFiles(in)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, name, files)
		})
	}
}

// Without the options every config is the one of before, and a paused cache leaves nothing behind.
func TestPausedPageCache(t *testing.T) {
	plain := func(s *SiteInput) { s.PHPVersion, s.Maintenance = "8.3", true }
	want, err := SiteFiles(site("php", plain))
	if err != nil {
		t.Fatal(err)
	}
	got, err := SiteFiles(site("php", func(s *SiteInput) {
		plain(s)
		s.PageCacheSeconds, s.PageCacheMB = 60, 100
	}))
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("a paused cache changes the config: %v\n%v", err, got)
	}
}

func TestWritableHasOneMountEach(t *testing.T) {
	for want, paths := range map[string][]string{
		"var uploads": {"var", "var/cache", "uploads", "var"}, "vari var": {"vari", "var"}, ".": {"a", ".", "a/b"},
	} {
		if got := strings.Join(outermost(paths), " "); got != want {
			t.Errorf("%v: got %q, want %q", paths, got, want)
		}
	}
}

func TestSharedFiles(t *testing.T) {
	for name, server := range map[string]Server{"setup-ubuntu": ubuntu, "setup-nginx-org": nginxOrg} {
		files, err := SetupFiles(server)
		if err != nil {
			t.Fatal(err)
		}
		ldb, err := LDBFiles(server, "8.3")
		if err != nil {
			t.Fatal(err)
		}
		sshd, err := SSHD(true)
		if err != nil {
			t.Fatal(err)
		}
		panel, err := Panel(ops.PanelExposeIn{Hostname: "panel.example.com", Certificate: "panel", AllowIPs: []string{"10.8.0.0/24"}}, PanelVPN{}, server, true)
		if err != nil {
			t.Fatal(err)
		}
		golden(t, name, append(append(files, ldb...), sshd, panel))
	}
	if sshd, err := SSHD(false); err != nil || strings.Contains(sshd.Content, "webspace") || !strings.HasSuffix(sshd.Content, "\nMatch all\n") {
		t.Errorf("without shells: %v\n%s", err, sshd.Content)
	}
	panel, _ := Panel(ops.PanelExposeIn{Hostname: "panel.example.com"}, PanelVPN{}, ubuntu, false)
	if strings.Contains(panel.Content, "844 ssl") {
		t.Error("LDB is exposed although it is not set up")
	}
}

// Every other path is cut off after a minute without output.
func TestPanelLeavesTerminalsOpen(t *testing.T) {
	panel, err := Panel(ops.PanelExposeIn{Hostname: "panel.example.com"}, PanelVPN{}, ubuntu, false)
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`location ~ "([^"]+)" \{\s+proxy_buffering off;\s+proxy_read_timeout 24h;`).FindStringSubmatch(panel.Content)
	if found == nil {
		t.Fatal(panel.Content)
	}
	open := regexp.MustCompile(found[1])
	for path, want := range map[string]bool{"/api/events": true, "/api/sites/3/terminal/AB": true, "/api/coding/consoles/12/terminal/AB": true, "/api/coding/consoles/12/sleep": false, "/api/sites": false} {
		if open.MatchString(path) != want {
			t.Errorf("%s: %v", path, !want)
		}
	}
}

func TestPanelAtAddress(t *testing.T) {
	for address, name := range map[string]string{"203.0.113.5": `server_name "203.0.113.5";`, "2001:db8::5": `server_name "[2001:db8::5]";`} {
		in := ops.PanelExposeIn{Hostname: address, Certificate: "address", AllowIPs: []string{"10.8.0.0/24"}}
		panel, err := Panel(in, PanelVPN{}, ubuntu, true)
		if err != nil || strings.Count(panel.Content, name) != 2 {
			t.Errorf("%s: %v\n%s", address, err, panel.Content)
		}
		if unnamed, err := DefaultTLS(in); err != nil || !strings.Contains(unnamed.Content, `"/etc/bulwarkcp/certs/address/fullchain.pem"`) {
			t.Errorf("%s: %v\n%s", address, err, unnamed.Content)
		}
	}
	for _, in := range []ops.PanelExposeIn{{}, {Hostname: "panel.example.com", Certificate: "panel"}} {
		if unnamed, err := DefaultTLS(in); err != nil || !strings.Contains(unnamed.Content, `"/etc/bulwarkcp/nginx/placeholder/key.pem"`) {
			t.Errorf("visitors without a name see the certificate of %q: %v\n%s", in.Hostname, err, unnamed.Content)
		}
	}
}

func TestEscaping(t *testing.T) {
	const fails = "\x00error"
	helpers := map[string]func(string) (string, error){
		"nginxLiteral": nginxLiteral, "nginxValue": nginxValue, "arg": unitArg, "raw": unitRaw, "env": envFileValue, "ini": iniValue, "caddy": caddyValue,
		"redirectFrom": redirectFrom, "redirectTo": redirectTo,
	}
	cases := []struct{ helper, in, want string }{
		{"nginxLiteral", `a"; return 200; #`, `"a\"; return 200; #"`},
		{"nginxLiteral", `a\`, `"a\\"`},
		{"nginxLiteral", "$uri", `"$uri"`},
		{"nginxLiteral", "a\nb", fails},
		{"nginxValue", "/a b;{}", `"/a b;{}"`},
		{"nginxValue", "/$uri", fails},
		{"arg", "", `""`},
		{"arg", ";", `";"`},
		{"arg", "%h $HOME ${X}", `"%%h $HOME ${X}"`},
		{"arg", `\" \x41\`, `"\\\" \\x41\\"`},
		{"arg", "a\nExecStart=/bin/sh", fails},
		{"arg", "\xff", fails},
		{"raw", "/a b%n", "/a b%%n"},
		{"raw", "/a ", fails},
		{"raw", `/a\`, fails},
		{"raw", "/a\nUser=root", fails},
		{"env", "a\"b\\c$d`e%f'g", "\"a\\\"b\\\\c\\$d\\`e%f'g\""},
		{"env", "a\nLD_PRELOAD=x", fails},
		{"env", "a\x00b", fails},
		{"ini", "/srv/a b;c", `"/srv/a b;c"`},
		{"ini", "${HOME}", fails},
		{"ini", `a"b`, fails},
		{"ini", "a\nuser=root", fails},
		{"caddy", "/srv/ä b;#c", `"/srv/ä b;#c"`},
		{"caddy", "{env.SECRET}", fails},
		{"caddy", "{$SECRET}", fails},
		{"caddy", `a"b`, fails},
		{"caddy", `a\`, fails},
		{"caddy", "a`b", fails},
		{"caddy", "a\nadmin on", fails},
		{"redirectFrom", "/a%22%20b", `"/a\" b"`},
		{"redirectFrom", "/a%0ab", fails},
		{"redirectFrom", "/a%00", fails},
		{"redirectFrom", "/a%zz", fails},
		{"redirectTo", "/new", `"/new$is_args$args"`},
		{"redirectTo", "/new?a=1", `"/new?a=1"`},
		{"redirectTo", "/$host", fails},
	}
	for _, c := range cases {
		got, err := helpers[c.helper](c.in)
		if err != nil {
			got = fails
		}
		if got != c.want {
			t.Errorf("%s(%q) = %q, want %q", c.helper, c.in, got, c.want)
		}
	}
}

func TestTopLevelDirectives(t *testing.T) {
	got := validate.TopLevelDirectives("# index x;\nindex a.html; location ~ \"a{2}\" { client_max_body_size 1m; }\nif ($a = ${b}) {\n return 200 'index ;';}\n gzip on;")
	want := []string{"index", "location", "if", "gzip"}
	for _, w := range want {
		if !got[w] {
			t.Errorf("%s is missing in %v", w, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestReservedEnv(t *testing.T) {
	fpm, franken := ops.Site{Kind: "php"}, ops.Site{Kind: "php", PHP: ops.PHPSettings{Runtime: "frankenphp"}}
	for name, want := range map[string][2]bool{ // with PHP-FPM, with FrankenPHP
		"LISTEN_FDS": {true, true}, "NOTIFY_SOCKET": {true, true}, "PHP_INI_SCAN_DIR": {false, true}, "PHPRC": {false, true}, "CADDY_ADMIN": {false, true},
		"XDG_DATA_HOME": {false, true}, "XDG_CONFIG_HOME": {false, true}, "GODEBUG": {false, true}, "APP_ENV": {false, false},
	} {
		if got := [2]bool{ReservedEnv(fpm, name), ReservedEnv(franken, name)}; got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func TestRedact(t *testing.T) {
	got := Redact(File{Secret: true, Content: "# note: x\nKEY=\"a=b\"\nme:$2y$10$x\n"})
	if want := "# note: x\nKEY=•••\nme:•••\n"; got != want {
		t.Errorf("got %q", got)
	}
}

func TestRedirectDomainsNeedAName(t *testing.T) {
	_, err := SiteFiles(site("static", func(s *SiteInput) {
		s.Domains, s.RedirectDomains = []string{"*.example.com"}, []string{"example.net"}
	}))
	if err == nil {
		t.Error("a redirect to a wildcard was rendered")
	}
}

// The folders of the settings tell the names of all sites. PHP needs its own file from one of them.
func TestSitesCantListTheOthers(t *testing.T) {
	for name, c := range map[string]struct {
		in   SiteInput
		want string
	}{
		"php":        {site("php", func(s *SiteInput) { s.PHPVersion = "8.3" }), "TemporaryFileSystem=/etc/bulwarkcp:ro\nBindReadOnlyPaths=/etc/bulwarkcp/php\nInaccessiblePaths=-/etc/tmpfiles.d\n"},
		"frankenphp": {site("php", func(s *SiteInput) { s.PHPVersion, s.PHP.Runtime = "8.5", "frankenphp" }), "TemporaryFileSystem=/etc/bulwarkcp:ro\nBindReadOnlyPaths=/etc/bulwarkcp/frankenphp\nInaccessiblePaths=-/etc/tmpfiles.d\n"},
		"app":        {site("app", func(s *SiteInput) { s.Port, s.Exec = 3000, []string{"/usr/bin/node"} }), "\nInaccessiblePaths=-/etc/bulwarkcp -/etc/tmpfiles.d\n"},
	} {
		files, err := SiteFiles(c.in)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, f := range files {
			found = found || strings.HasPrefix(f.Path, UnitDir) && strings.Contains(f.Content, c.want)
		}
		if !found {
			t.Errorf("%s: no unit with %q", name, c.want)
		}
	}
}

// A second copy in the package would win or lose against the one in /etc without anybody noticing a difference.
func TestFirewallUnitsHaveOneSource(t *testing.T) {
	files, err := FirewallUnits()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if _, err := os.Stat("../../packaging/systemd/" + filepath.Base(f.Path)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is also in the package", filepath.Base(f.Path))
		}
	}
}

func TestSSHLogin(t *testing.T) {
	keys, err := SSHLogin(2222, "keys", false)
	if err != nil || !strings.HasSuffix(keys.Content, "\nPort 2222\nPermitRootLogin prohibit-password\nPasswordAuthentication no\n# With PAM this asks for the password, too.\nKbdInteractiveAuthentication no\n") {
		t.Errorf("%v\n%s", err, keys.Content)
	}
	open, err := SSHLogin(0, "yes", true)
	if err != nil || !strings.HasSuffix(open.Content, "others.\nPermitRootLogin yes\nPasswordAuthentication yes\n") {
		t.Errorf("%v\n%s", err, open.Content)
	}
	if _, err := SSHLogin(22, "yes\nPermitEmptyPasswords yes", true); err == nil {
		t.Error("took a line that isn't its own")
	}
}
