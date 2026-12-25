package server

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/render"
)

func frankenSite(change func(*ops.Site)) ops.Site {
	s := ops.Site{Name: "a", Kind: "php", PHPVersion: "8.5", PHP: ops.PHPSettings{Runtime: "frankenphp", MaxChildren: 5}}
	change(&s)
	return s
}

func TestCheckRuntime(t *testing.T) {
	for name, c := range map[string]struct {
		site      ops.Site
		installed string
		refused   string
	}{
		"classic":           {frankenSite(func(*ops.Site) {}), "8.5", ""},
		"worker":            {frankenSite(func(s *ops.Site) { s.PHP.WorkerScript, s.PHP.Workers = "index.php", 2 }), "8.5", ""},
		"not installed":     {frankenSite(func(*ops.Site) {}), "", "not installed"},
		"other PHP version": {frankenSite(func(s *ops.Site) { s.PHPVersion = "8.3" }), "8.5", "PHP 8.5 only"},
		"too many workers":  {frankenSite(func(s *ops.Site) { s.PHP.WorkerScript, s.PHP.Workers = "index.php", 6 }), "8.5", "workers"},
		"FPM needs nothing": {frankenSite(func(s *ops.Site) { s.PHP.Runtime, s.PHPVersion = "", "8.3" }), "", ""},
		"worker with FPM":   {frankenSite(func(s *ops.Site) { s.PHP.Runtime, s.PHP.WorkerScript = "fpm", "index.php" }), "8.5", "only FrankenPHP"},
	} {
		err := checkRuntime(c.site, c.installed)
		if (err == nil) != (c.refused == "") || err != nil && !strings.Contains(err.Error(), c.refused) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPHPProgram(t *testing.T) {
	if got := siteops.PHPBinary(phpProgram(frankenSite(func(*ops.Site) {}))); got != "/usr/bin/php-zts" {
		t.Error(got)
	}
	if got := siteops.PHPBinary(phpProgram(frankenSite(func(s *ops.Site) { s.PHP.Runtime, s.PHPVersion = "", "8.3" }))); got != "/usr/bin/php8.3" {
		t.Error(got)
	}
}

func TestOtherPHP(t *testing.T) {
	franken := frankenSite(func(*ops.Site) {})
	fpm := frankenSite(func(s *ops.Site) { s.PHP.Runtime = "" })
	for _, c := range []struct{ now, before ops.Site }{{franken, fpm}, {fpm, franken}} {
		units, files := otherPHP(c.now)
		if !slices.Equal(units, []string{render.PHPSocketUnit(c.before), render.ProcessUnit(c.before)}) || len(files) != 3 {
			t.Errorf("%v %v", units, files)
		}
		if slices.Contains(units, render.ProcessUnit(c.now)) {
			t.Error("the active runtime would be stopped")
		}
	}
}

func TestSocketInUse(t *testing.T) {
	const socket = "/run/bulwarkcp-site/a/frankenphp.sock"
	listening := "ffff8a: 00000002 00000000 00010000 0001 01 38422 " + socket + "\n"
	request := "ffff8b: 00000003 00000000 00000000 0001 03 38423 " + socket + "\n"
	other := "ffff8c: 00000003 00000000 00000000 0001 03 38424 /run/bulwarkcp-site/ba/frankenphp.sock\nffff8d: 00000002 0 0 0001 01 1 /x" + socket + "\n"
	header := "Num       RefCount Protocol Flags    Type St Inode Path\n"
	for table, want := range map[string]bool{
		header + listening + other:   false,
		header + listening + request: true,
		header + other:               true, // unreadable or changed format: never stop then
		"":                           true,
	} {
		if got := socketInUse(table, socket); got != want {
			t.Errorf("%q: %v", table, got)
		}
	}
}

func TestUsesReplacedFile(t *testing.T) {
	const at = "7f0000000000-7f0000001000 r-xp 00000000 08:01 1234 "
	for line, want := range map[string]bool{
		at + "/usr/lib/php-zts/lib/libphp-zts-85.so":           false,
		at + "/usr/lib/php-zts/lib/libphp-zts-85.so (deleted)": true,
		at + "/usr/bin/frankenphp (deleted)":                   true,
		at + "/usr/sbin/php-fpm8.4 (deleted)":                  true,
		at + "/usr/lib/x86_64-linux-gnu/libssl.so.3 (deleted)": true,
		at + "/dev/zero (deleted)":                             false, // the memory of OPcache
		at + "/srv/sites/a/app/x (deleted)":                    false,
		"":                                                     false,
	} {
		if got := usesReplacedFile(strings.NewReader(at + "[heap]\n" + line + "\n")); got != want {
			t.Errorf("%q: %v", line, got)
		}
	}
}

func TestAnswersHTTP(t *testing.T) {
	for reply, want := range map[string]bool{"HTTP/1.1 404 Not Found\r\n\r\n": true, "": false, "SSH-2.0": false} {
		socket := filepath.Join(t.TempDir(), "s")
		l, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Read(make([]byte, 256))
			_, _ = conn.Write([]byte(reply))
			_ = conn.Close()
		}()
		if got := answersHTTP(t.Context(), socket); got != want {
			t.Errorf("%q: %v", reply, got)
		}
		_ = l.Close()
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if answersHTTP(ctx, "/nonexistent") {
		t.Error("nobody answered")
	}
}

func TestPrepareFindsTheWorker(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, p := range []string{"empty", "public/folder.php"} {
		if err := os.MkdirAll(filepath.Join(dir, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "public/index.php"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "public/outside.php")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		docroot, worker string
		want            prepareOut
	}{
		{"public", "index.php", prepareOut{}},
		{"public", "", prepareOut{}},
		{"public", "missing.php", prepareOut{NoWorker: true}},
		{"public", "folder.php", prepareOut{NoWorker: true}},
		{"public", "outside.php", prepareOut{NoWorker: true}},
		{"empty", "index.php", prepareOut{Empty: true}},
	} {
		got, err := prepareAsSite(t.Context(), root, prepareIn{Docroot: c.docroot, Worker: c.worker})
		if err != nil || got != c.want {
			t.Errorf("%s %s: %+v %v", c.docroot, c.worker, got, err)
		}
	}
}

func TestFrankenComponent(t *testing.T) {
	c, err := aptComponentFor("frankenphp8.5", map[string]string{"ID": "ubuntu", "VERSION_ID": "24.04", "VERSION_CODENAME": "noble"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(c.mask, "frankenphp.service") || c.prepare == nil || c.finish == nil {
		t.Error("the service of the package or its certificate authority would be left on")
	}
	if c.repo == nil || !strings.Contains(c.repo.Preferences, "Package: *\nPin: origin pkg.henderkes.com\nPin-Priority: -1") {
		t.Error("the repository may supply any package")
	}
}
