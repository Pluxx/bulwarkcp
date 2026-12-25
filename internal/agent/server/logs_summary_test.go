package server

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/packs/protocol"
)

func logFolder(t *testing.T) (*os.Root, string) {
	t.Helper()
	path := t.TempDir()
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, path
}

func put(t *testing.T, path string, data []byte, at time.Time) {
	t.Helper()
	if strings.HasSuffix(path, ".gz") {
		var packed bytes.Buffer
		w := gzip.NewWriter(&packed)
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		data = packed.Bytes()
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func readAll(t *testing.T, root *os.Root, since time.Time, limit int64) (lines []string, spent bool, err error) {
	t.Helper()
	b := &logcount.Budget{Bytes: limit, Until: time.Now().Add(time.Minute)}
	err = readLogs(root, "access.log", since, b, func(l []byte) { lines = append(lines, string(l)) })
	return lines, b.Spent, err
}

func TestReadLogsStopsAtTheWindow(t *testing.T) {
	root, path := logFolder(t)
	now := time.Now()
	day := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	put(t, path+"/access.log", []byte("a\n"), now)
	put(t, path+"/access.log.1", []byte("b\n"), day(1))
	put(t, path+"/access.log.2.gz", []byte("c\n"), day(2))
	put(t, path+"/access.log.3.gz", []byte("d\n"), day(3))
	put(t, path+"/access.log.4.gz", []byte("e\n"), now) // behind the end, so nobody looks at it
	lines, spent, err := readAll(t, root, day(2).Add(-time.Hour), 1000)
	if err != nil || spent || !slices.Equal(lines, []string{"a", "b", "c"}) {
		t.Errorf("%q, spent %t, %v", lines, spent, err)
	}
	if err := os.Remove(path + "/access.log"); err != nil { // right after a rotation
		t.Fatal(err)
	}
	if lines, _, err := readAll(t, root, day(1).Add(-time.Hour), 1000); err != nil || !slices.Equal(lines, []string{"b"}) {
		t.Errorf("%q, %v", lines, err)
	}
}

func TestReadLogsPrefersTheNewest(t *testing.T) {
	root, path := logFolder(t)
	var text bytes.Buffer
	for i := range 1000 {
		fmt.Fprintf(&text, "%07d\n", i)
	}
	put(t, path+"/access.log", text.Bytes(), time.Now())
	put(t, path+"/access.log.1", []byte("old\n"), time.Now())
	lines, spent, err := readAll(t, root, time.Now().Add(-time.Hour), 80)
	if err != nil || !spent || len(lines) != 10 || lines[9] != "0000999" {
		t.Errorf("%q, spent %t, %v", lines, spent, err)
	}
	put(t, path+"/access.log.1.gz", nil, time.Now())
	if err := errorsOf(os.Remove(path+"/access.log"), os.Remove(path+"/access.log.1")); err != nil {
		t.Fatal(err)
	}
	put(t, path+"/access.log.2.gz", bytes.Repeat([]byte("0"), 50<<20), time.Now()) // small on the disk
	if lines, spent, err := readAll(t, root, time.Now().Add(-time.Hour), 1<<20); err != nil || !spent || len(lines) != 1 {
		t.Errorf("%d lines, spent %t, %v", len(lines), spent, err)
	}
}

func errorsOf(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// Whatever a site might manage to put there: nothing but a file is opened, and nothing waits.
func TestReadLogsRefusesOtherThanFiles(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, make := range map[string]func(string) error{
		"pipe":        func(p string) error { return syscall.Mkfifo(p, 0o600) },
		"link":        func(p string) error { return os.Symlink(secret, p) },
		"link inside": func(p string) error { return os.Symlink("other.log", p) },
		"folder":      func(p string) error { return os.Mkdir(p, 0o700) },
		"broken gzip": func(p string) error {
			return os.WriteFile(strings.TrimSuffix(p, "access.log")+"access.log.1.gz", []byte("x"), 0o600)
		},
		"link to a log": func(p string) error { return os.Symlink("/dev/zero", p) },
	} {
		root, path := logFolder(t)
		put(t, path+"/other.log", []byte("other\n"), time.Now())
		if err := make(path + "/access.log"); err != nil {
			t.Fatal(err)
		}
		if lines, _, err := readAll(t, root, time.Now().Add(-time.Hour), 1000); err == nil || len(lines) > 0 {
			t.Errorf("%s: %q, %v", name, lines, err)
		}
	}
}

func TestChangedTimers(t *testing.T) {
	root := t.TempDir() + "/"
	for _, name := range []string{
		"etc/systemd/system/a.timer", "etc/systemd/system/a.service", "etc/systemd/system/bulwarkcp-cron-shop-1.timer", "etc/systemd/system/a.timer.d/x.conf",
		"etc/crontab", "etc/cron.d/x", "var/spool/cron/crontabs/tran", "usr/lib/systemd/system/b.timer",
	} {
		if err := errorsOf(os.MkdirAll(filepath.Dir(root+name), 0o755), os.WriteFile(root+name, nil, 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := changedTimers(root, time.Now().Add(-time.Hour)); n != 5 || err != nil {
		t.Errorf("%d, %v", n, err)
	}
	if n, err := changedTimers(root, time.Now().Add(time.Hour)); n != 0 || err != nil {
		t.Errorf("%d, %v", n, err)
	}
}

// The agent refuses an answer with other words, so each of its own must be in the list.
func TestSummaryUsesTheListOfWords(t *testing.T) {
	s := &logSummary{}
	s.access(3, &logcount.Access{})
	out := s.out.Counts
	if len(out) != 14 {
		t.Errorf("%d rows for the requests of a site", len(out))
	}
	source, err := os.ReadFile("logs_summary.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range protocol.LogWords {
		if !strings.Contains(string(source), `"`+strings.TrimSuffix(word, "_ok")+`"`) {
			t.Errorf("nobody counts %s", word)
		}
	}
	for _, c := range out {
		if !slices.Contains(protocol.LogWords, c.ID) || c.Site != 3 {
			t.Errorf("%+v", c)
		}
	}
}

// Whoever takes over the process that reads the logs finds only what is bound here.
func TestLogSandboxHoldsNoSecrets(t *testing.T) {
	props := logSandboxOf([]ops.LogSite{{ID: 1, Name: "shop"}})
	if !slices.Contains(props, "TemporaryFileSystem=/:ro") || !slices.Contains(props, "BindReadOnlyPaths=-/srv/sites/shop/logs") {
		t.Error(props)
	}
	allowed := []string{"/usr", "/lib", "/lib64", "/etc/localtime", "/etc/machine-id", "/var/log/journal", "/run/log/journal", "/etc/systemd/system",
		"/etc/crontab", "/etc/anacrontab", "/etc/cron.d", "/etc/cron.hourly", "/etc/cron.daily", "/etc/cron.weekly", "/etc/cron.monthly", "/var/spool/cron/crontabs", "/srv/sites/shop/logs"}
	for _, p := range props {
		_, paths, _ := strings.Cut(p, "Paths=")
		for _, path := range strings.Fields(paths) {
			if !slices.Contains(allowed, strings.TrimPrefix(path, "-")) {
				t.Errorf("%s is reachable", path)
			}
		}
	}
}
