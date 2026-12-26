package server

import (
	"encoding/binary"
	"os"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
)

func TestParseNginx(t *testing.T) {
	ubuntu := parseNginx("nginx version: nginx/1.24.0 (Ubuntu)\nconfigure arguments: --with-http_v2_module", "user www-data;\nworker_processes auto;")
	if ubuntu != (render.Server{User: "www-data"}) {
		t.Errorf("Ubuntu: %+v", ubuntu)
	}
	official := parseNginx("nginx version: nginx/1.30.1\nconfigure arguments: --user=nginx --group=nginx --with-http_v3_module", "\n#user  nobody;\nuser  nginx web;")
	if official != (render.Server{User: "nginx", Group: "web", HTTP2Directive: true, HTTP3: true}) {
		t.Errorf("nginx.org: %+v", official)
	}
	if s := parseNginx("nginx version: nginx/1.25.0\n--user=nginx", ""); s.HTTP2Directive || s.User != "nginx" {
		t.Errorf("no user directive: %+v", s)
	}
}

func TestResolveCommand(t *testing.T) {
	installed := []string{nodeDir + "/22/bin/node", nodeDir + "/9/bin/node", "/usr/bin/python3"}
	has := func(p string) bool { return slices.Contains(installed, p) }
	for _, c := range []struct{ program, want, path string }{
		{"node", nodeDir + "/22/bin/node", nodeDir + "/22/bin:" + systemPath},
		{nodeDir + "/9/bin/node", nodeDir + "/9/bin/node", nodeDir + "/9/bin:" + systemPath},
		{"python3", "/usr/bin/python3", nodeDir + "/22/bin:" + systemPath},
		{"./venv/bin/run", "/srv/sites/a/app/venv/bin/run", nodeDir + "/22/bin:" + systemPath},
		{"/bin/x", "/bin/x", nodeDir + "/22/bin:" + systemPath},
		{"../../b/app/run", "", ""},
		{"missing", "", ""},
	} {
		path, argv, err := resolveCommand([]string{c.program, "arg"}, "/srv/sites/a/app", []string{"9", "22"}, has)
		if c.want == "" {
			if err == nil {
				t.Errorf("%s was accepted as %v", c.program, argv)
			}
			continue
		}
		if err != nil || argv[0] != c.want || argv[1] != "arg" || path != c.path {
			t.Errorf("%s: %v %s %v", c.program, argv, path, err)
		}
	}
}

func TestCheckConflicts(t *testing.T) {
	others := []ops.Site{{Name: "b", Kind: "app", Port: 3000, Domains: []string{"b.test"}, RedirectDomains: []string{"old.test"}},
		{Name: "secretname", Kind: "static", Domains: []string{"*.w.test"}}}
	site := func(kind string, port int, domains ...string) ops.Site {
		return ops.Site{Name: "a", Kind: kind, Port: port, Domains: domains[:1], RedirectDomains: domains[1:]}
	}
	for name, c := range map[string]struct {
		site ops.Site
		ok   bool
	}{
		"free":               {site("app", 3001, "a.test"), true},
		"domain":             {site("static", 0, "b.test"), false},
		"redirect to domain": {site("static", 0, "a.test", "b.test"), false},
		"domain to redirect": {site("static", 0, "old.test"), false},
		"panel":              {site("static", 0, "panel.test"), false},
		"above the panel":    {site("static", 0, "a.panel.test", "*.panel.test"), false},
		"port":               {site("app", 3000, "a.test"), false},
		"proxy to an app":    {site("proxy", 3000, "a.test"), true},
		"wildcard above":     {site("static", 0, "*.b.test"), false},
		"wildcard redirect":  {site("static", 0, "a.test", "*.old.test"), false},
		"below a wildcard":   {site("static", 0, "shop.w.test"), false},
		"far below it":       {site("static", 0, "a.b.w.test"), false},
		"its base name":      {site("static", 0, "w.test"), false},
		"wildcard below it":  {site("static", 0, "*.x.w.test"), false},
		"own subdomains":     {site("static", 0, "a.test", "*.a.test"), true},
	} {
		err := checkConflicts(c.site, others, "panel.test")
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "secretname") {
			t.Errorf("%s: the error names the other site: %v", name, err)
		}
	}
}

// A site on the panel's port would publish the panel on the site's domain; an app on a database's port would keep it from starting.
func TestSitePortsLeaveThePanelAlone(t *testing.T) {
	for _, kind := range []string{"app", "proxy"} {
		for port, ok := range map[int]bool{0: false, 80: false, 1023: false, 1024: true, 3000: true, 8442: true, 8443: false, 8444: true, 3306: false, 5432: false, 8080: true, 17422: false} {
			err := checkSiteInput(ops.Site{Name: "a", Kind: kind, Port: port, Command: []string{"node"}, Domains: []string{"a.test"}})
			if (err == nil) != ok {
				t.Errorf("%s on port %d: %v", kind, port, err)
			}
		}
	}
}

func TestRedirectsAreComparedDecoded(t *testing.T) {
	for _, c := range []struct {
		from []string
		ok   bool
	}{
		{[]string{"/a", "/b", "/A", "/a/", "/50%25off", "/%C3%A4"}, true},
		{[]string{"/a", "/a"}, false},
		{[]string{"/a", "/%61"}, false},
		{[]string{"/%C3%A4", "/ä"}, false},
		{[]string{"/a%2Fb", "/a/b"}, false},
		{[]string{"/50%off"}, false},
		{[]string{"/a%"}, false},
		{[]string{"/%0a"}, false},
		{[]string{"/%00"}, false},
		{[]string{"/%ff"}, false},
	} {
		var list []ops.Redirect
		for _, from := range c.from {
			list = append(list, ops.Redirect{From: from, To: "/x", Code: 301})
		}
		if err := checkSiteInput(ops.Site{Name: "a", Kind: "static", Domains: []string{"a.test"}, Redirects: list}); (err == nil) != c.ok {
			t.Errorf("%q: %v", c.from, err)
		}
	}
}

func TestParseListener(t *testing.T) {
	const table = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 1 1
   1: 0100007F:0BB9 0100007F:0050 01 00000000:00000000 00:00000000 00000000  1002        0 1 1
`
	if uid, ok := parseListener(table, 3000); !ok || uid != 1001 {
		t.Errorf("3000: %d %v", uid, ok)
	}
	root := strings.Replace(strings.Split(table, "\n")[1], " 1001 ", " 0 ", 1) + "\n"
	if uid, ok := parseListener(table+root, 3000); !ok || uid != 0 {
		t.Errorf("root holds another address of the port: %d %v", uid, ok)
	}
	for _, port := range []int{3001, 80} { // connected, unused
		if _, ok := parseListener(table, port); ok {
			t.Errorf("%d counts as listening", port)
		}
	}
}

func TestACLGrants(t *testing.T) {
	entry := func(tag, perm uint16, id uint32) []byte {
		b := binary.LittleEndian.AppendUint16(nil, tag)
		return binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint16(b, perm), id)
	}
	acl := slices.Concat([]byte{2, 0, 0, 0}, entry(1, 7, 1<<32-1), entry(2, 5, 33), entry(2, 1, 34))
	if !aclGrants(acl, 33) || aclGrants(acl, 34) || aclGrants(acl, 35) || aclGrants(acl[:6], 33) || aclGrants(nil, 33) {
		t.Error("wrong permission")
	}
}

func TestWritablePathsAreRealFolders(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, err := range []error{root.MkdirAll("var/cache", 0o755), root.Symlink("var", "link"), root.Symlink("..", "var/up"), root.WriteFile("file", nil, 0o600)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for dir, ok := range map[string]bool{"var/cache": true, "new/one": true, ".": true, "link": false, "link/cache": false, "var/up": false, "var/up/var": false, "current/var": false, "file": false} {
		_, err := prepareAsSite(t.Context(), root, prepareIn{Docroot: ".", Writable: []string{dir}, Locked: true})
		if (err == nil) != ok {
			t.Errorf("%s: %v", dir, err)
		}
	}
}

func TestSiteLogLines(t *testing.T) {
	if got := siteLogLines("a\nb\nc\n", 2); !slices.Equal(got, []string{"b", "c"}) {
		t.Errorf("got %q", got)
	}
	if got := siteLogLines("a\n\nb\n", 3); !slices.Equal(got, []string{"a", "", "b"}) {
		t.Errorf("a blank line hides older ones: %q", got)
	}
	if got := siteLogLines("", 5); got == nil || len(got) != 0 {
		t.Errorf("empty log: %#v", got)
	}
	long := siteLogLines(strings.Repeat(strings.Repeat("\xff", 5000)+"\n", 1000), 1000)
	if size := len(strings.Join(long, "")); size > siteLogBytes {
		t.Errorf("%d bytes", size)
	}
}

func TestFoldersAbove(t *testing.T) {
	got := foldersAbove("/s/app", "/s/app/current/public", "/s/app/releases/1/public", "/s/app")
	if !slices.Equal(got, []string{"/s/app/current", "/s/app", "/s/app/releases/1", "/s/app/releases"}) {
		t.Errorf("got %v", got)
	}
}
