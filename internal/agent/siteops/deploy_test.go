package siteops

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestReleases(t *testing.T) {
	root, dir := app(t)
	shared := []string{".env", "storage", "public/uploads"}
	deploy := func(id string) {
		t.Helper()
		if err := PrepareRelease(root, id, shared); err != nil {
			t.Fatal(err)
		}
		put(t, dir+"/releases/"+id+"/storage/seed", id)
		put(t, dir+"/releases/"+id+"/"+revisionFile, "claims to be complete")
		if err := LinkShared(root, id, shared); err != nil {
			t.Fatal(err)
		}
		if done, _, _ := releases(root); slices.Contains(done, id) {
			t.Fatal("complete before it was built")
		}
		if err := errors.Join(Activate(root, id, "abc"), Prune(root, 2)); err != nil {
			t.Fatal(err)
		}
	}
	deploy("20260101000001")
	put(t, dir+"/current/.env", "SECRET=1")
	deploy("20260101000002")
	if got := content(t, dir+"/current/storage/seed") + content(t, dir+"/current/.env"); got != "20260101000001SECRET=1" {
		t.Errorf("shared content: %q", got)
	}
	if st, err := os.Stat(dir + "/current/public/uploads"); err != nil || !st.IsDir() {
		t.Errorf("shared folder: %v", err)
	}
	if err := SwitchTo(root, "20260101000001"); err != nil {
		t.Fatal(err)
	}
	deploy("20260101000003")
	if err := SwitchTo(root, "20260101000002"); err != nil {
		t.Fatal(err)
	}
	if err := Prune(root, 1); err != nil {
		t.Fatal(err)
	}
	out, err := Releases(root)
	if err != nil || out.Current != "20260101000002" || !slices.Equal(out.Releases, []string{"20260101000002"}) {
		t.Errorf("%+v %v", out, err)
	}
	wantCode(t, SwitchTo(root, "20260101000009"), "not_found")
	wantCode(t, PrepareRelease(root, "20260101000002", nil), "conflict")

	// A failed build: the leftover is no release and goes away with the next deploy.
	if err := errors.Join(PrepareRelease(root, "20260101000004", nil), root.Mkdir(ReleaseDir("20260101000004"), 0o755)); err != nil {
		t.Fatal(err)
	}
	wantCode(t, SwitchTo(root, "20260101000004"), "not_found")
	if err := Discard(root, "20260101000002"); err != nil {
		t.Fatal(err)
	}
	deploy("20260101000005")
	if out, _ := Releases(root); !slices.Equal(out.Releases, []string{"20260101000005", "20260101000002"}) {
		t.Errorf("%+v", out)
	}
	if _, err := os.Stat(dir + "/releases/20260101000004"); err == nil {
		t.Error("the unfinished release is still there")
	}
}

func TestSharedPaths(t *testing.T) {
	for _, bad := range [][]string{{"."}, {".git/config"}, {"a", "a/b"}, {"a", "a"}} {
		if CheckShared(bad) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	root, dir := app(t)
	if err := errors.Join(PrepareRelease(root, "20260101000001", nil), root.Mkdir(ReleaseDir("20260101000001"), 0o755)); err != nil {
		t.Fatal(err)
	}
	link(t, "../../..", dir+"/releases/20260101000001/up")
	link(t, "../..", dir+"/releases/20260101000001/app")
	for _, name := range []string{"up/secret", "app/x"} {
		if LinkShared(root, "20260101000001", []string{name}) == nil {
			t.Errorf("linked %s", name)
		}
	}
}

func TestClone(t *testing.T) {
	from, a := app(t)
	to, b := app(t)
	put(t, a+"/public/index.php", "new")
	put(t, a+"/.before-clone-1/old", "x")
	put(t, a+"/.restore-aabbccdd/app/.env", "x")
	link(t, a+"/public", a+"/absolute")
	link(t, "/etc/passwd", a+"/outside")
	_ = os.Mkdir(a+"/locked", 0o755)
	put(t, a+"/public/ro/f", "x")
	_ = os.Chmod(a+"/public/ro", 0o555)
	t.Cleanup(func() { _ = os.Chmod(a+"/public/ro", 0o755); _ = os.Chmod(b+"/public/ro", 0o755) })
	put(t, b+"/public/index.php", "old")

	var stream bytes.Buffer
	if err := Send(ctx, from, &stream); err != nil {
		t.Fatal(err)
	}
	if err := ReceiveClone(ctx, to, "1", bytes.NewReader(stream.Bytes()[:3000])); err == nil {
		t.Error("accepted half a stream")
	}
	if err := DropReceived(to, "1"); err != nil {
		t.Fatal(err)
	}
	if err := ReceiveClone(ctx, to, "2", &stream); err != nil {
		t.Fatal(err)
	}
	if err := Swap(to, "2"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, b+"/absolute/index.php") + content(t, b+"/.before-clone-2/public/index.php"); got != "newold" {
		t.Errorf("got %q", got)
	}
	entries, _ := os.ReadDir(b)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != ".before-clone-2 absolute locked public" {
		t.Errorf("entries: %s", got)
	}
}

func TestReceiveHostileStream(t *testing.T) {
	cases := map[string][]tar.Header{
		"parent":       {{Name: "../evil", Typeflag: tar.TypeReg}},
		"absolute":     {{Name: "/tmp/evil", Typeflag: tar.TypeReg}},
		"through link": {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "../.."}, {Name: "l/evil", Typeflag: tar.TypeReg}},
		"hard link":    {{Name: "h", Typeflag: tar.TypeLink, Linkname: "../../secret"}},
		"device":       {{Name: "d", Typeflag: tar.TypeChar}},
	}
	for name, headers := range cases {
		root, dir := app(t)
		var buf bytes.Buffer
		w := tar.NewWriter(&buf)
		for _, h := range headers {
			if err := w.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
		}
		_ = w.Close()
		if ReceiveClone(ctx, root, "1", &buf) == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Lstat(dir + "/../evil"); err == nil {
			t.Errorf("%s: wrote outside", name)
		}
	}
}

func TestExecLine(t *testing.T) {
	got, err := execLine([]string{"/usr/bin/echo", `a "b" \n`, "100%n", "$HOME ${X}", ";", "it's", "-x"})
	want := `"/usr/bin/echo" "a \"b\" \\n" "100%%n" "$$HOME $${X}" ";" "it's" "-x"`
	if err != nil || got != want {
		t.Errorf("got  %s\nwant %s\n%v", got, want, err)
	}
	for _, bad := range [][]string{{"echo"}, {"-/bin/sh"}, {"/bin/$X"}, {"/bin/echo", "a\nExecStartPre=/bin/x"}, {"/bin/echo", ""}} {
		if line, err := execLine(bad); err == nil {
			t.Errorf("accepted %q as %s", bad, line)
		}
	}
}

func TestCronUnit(t *testing.T) {
	unit := CronUnit{Site: "demo", ID: 7, Schedule: "*:0/5", Command: []string{"/usr/bin/php", "a b"}, Path: "/usr/bin", Timeout: 60}
	service, timer, err := unit.Render()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"User=s_demo", "Slice=bulwarkcpsite-demo.slice", "NoNewPrivileges=yes", "ProtectSystem=strict",
		"ReadWritePaths=/srv/sites/demo/app /srv/sites/demo/tmp", "EnvironmentFile=-/etc/bulwarkcp/env/demo.env",
		"WorkingDirectory=/srv/sites/demo/app", "TimeoutStartSec=60", `ExecStart="/usr/bin/php" "a b"`,
	} {
		if !strings.Contains(string(service), "\n"+line+"\n") {
			t.Errorf("missing %s in\n%s", line, service)
		}
	}
	if !strings.Contains(string(timer), "\nOnCalendar=*:0/5\nAccuracySec=1s\n\n") || !strings.Contains(string(service), "\nAfter=network.target\n\n") {
		t.Errorf("%s%s", service, timer)
	}
	unit.Schedule, unit.OnceAt, unit.CatchUp = "", 1798248143, true
	service, timer, err = unit.Render()
	if err != nil || !strings.Contains(string(timer), "\nOnCalendar=2026-12-26 01:22:23 UTC\nAccuracySec=1s\nPersistent=yes\n\n") || !strings.Contains(string(service), " mariadb.service ") {
		t.Errorf("once: %v\n%s%s", err, service, timer)
	}
}

func TestResolveCommand(t *testing.T) {
	for in, want := range map[string]string{
		"env": "/usr/bin/env", "bin/console": AppDir("demo") + "/bin/console", "./run.sh": AppDir("demo") + "/run.sh",
		AppDir("demo") + "/x": AppDir("demo") + "/x", "no-such-command": AppDir("demo") + "/no-such-command",
	} {
		got, inApp, err := ResolveCommand("demo", "", []string{in, "arg"})
		if err != nil || got[0] != want && !strings.HasSuffix(got[0], "/bin/env") || got[1] != "arg" || inApp == (in == "env") {
			t.Errorf("%s: %v %v %v", in, got, inApp, err)
		}
	}
	for _, bad := range []string{"/bin/sh", nodeRuntimes + "/../x", "../x", "a/../../x", "a$b/c", AppDir("demo") + "/../../other/app/x", "."} {
		if got, _, err := ResolveCommand("demo", "", []string{bad}); err == nil {
			t.Errorf("accepted %s as %v", bad, got)
		}
	}
}

func TestKnownHosts(t *testing.T) {
	want := map[string]string{ // fingerprints as the providers publish them
		"github.com ssh-ed25519":    "SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU",
		"gitlab.com ssh-ed25519":    "SHA256:eUXGGm1YGsMAS7vkcx6JOJdOGHPem5gQp4taiCfCLB8",
		"bitbucket.org ssh-ed25519": "SHA256:ybgmFkzwOSotHTHLJgHO0QN8L0xErw6vd0VhFA9m3SM",
	}
	rest, count := []byte(KnownHosts), 0
	for {
		_, hosts, key, _, next, err := ssh.ParseKnownHosts(rest)
		if err != nil {
			break
		}
		rest, count = next, count+1
		if fp, ok := want[hosts[0]+" "+key.Type()]; ok {
			if fp != ssh.FingerprintSHA256(key) {
				t.Errorf("%s: %s", hosts[0], ssh.FingerprintSHA256(key))
			}
			delete(want, hosts[0]+" "+key.Type())
		}
	}
	if count != 9 || len(want) != 0 {
		t.Errorf("%d keys, not found: %v", count, want)
	}
}

func TestSwapThatFailsLeavesNothingBehind(t *testing.T) {
	root, dir := app(t)
	put(t, dir+"/a/index.html", "old")
	put(t, dir+"/z/file", "x")
	if err := os.Chmod(dir+"/z", 0o555); err != nil { // can't move to another folder
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir+"/z", 0o755) })
	if os.Geteuid() == 0 {
		t.Skip("root may move everything")
	}
	if err := Swap(root, "3"); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Lstat(dir + "/" + keptPrefix + "3"); !os.IsNotExist(err) || content(t, dir+"/a/index.html") != "old" {
		t.Errorf("not as before: %v", err)
	}
}

// A killed Swap can stop after any rename.
func TestUndoOfAKilledSwap(t *testing.T) {
	for stop := range 7 {
		root, dir := app(t)
		put(t, dir+"/a", "old a")
		put(t, dir+"/b", "old b")
		put(t, dir+"/"+incoming("4")+"/a", "new a")
		put(t, dir+"/"+incoming("4")+"/c", "new c")
		kept, ready := keptPrefix+"4", readyName("4")
		steps := [][2]string{{"a", kept + "/a"}, {"b", kept + "/b"}, {incoming("4"), ready}, {ready + "/a", "a"}, {ready + "/c", "c"}}
		if stop > 0 {
			if err := os.Mkdir(dir+"/"+kept, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, s := range steps[:stop-1] {
				if err := os.Rename(dir+"/"+s[0], dir+"/"+s[1]); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := UndoSwap(root, "4"); err != nil {
			t.Fatalf("%d: %v", stop, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 2 || content(t, dir+"/a")+content(t, dir+"/b") != "old aold b" {
			t.Errorf("stopped after %d: %v %v", stop, entries, err)
		}
	}
}

// The site's user may have made a folder of that name.
func TestSwapWithAFolderInTheWay(t *testing.T) {
	root, dir := app(t)
	put(t, dir+"/a", "old")
	put(t, dir+"/"+incoming("5")+"/a", "new")
	put(t, dir+"/"+readyName("5")+"/x", "x")
	if err := Swap(root, "5"); err == nil {
		t.Error("no error")
	}
	if err := UndoSwap(root, "5"); err != nil || content(t, dir+"/a") != "old" {
		t.Errorf("the old file is gone: %v", err)
	}
	if _, err := os.Lstat(dir + "/" + keptPrefix + "5"); !os.IsNotExist(err) {
		t.Errorf("a kept folder without a swap: %v", err)
	}
	if err := UndoSwap(root, "5"); err != nil || content(t, dir+"/a") != "old" { // now without a received folder
		t.Errorf("the old file is gone: %v", err)
	}
}
