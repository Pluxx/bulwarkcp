package server

import (
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func cachedPage(t *testing.T, dir string) string {
	t.Helper()
	page := filepath.Join(dir, "a", "bc", "page")
	if err := os.MkdirAll(filepath.Dir(page), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(page, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestDeletePagesStaysInside(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	page, secret := cachedPage(t, dir), cachedPage(t, outside)
	if err := os.Symlink(outside, filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	if err := deletePages(dir); err != nil {
		t.Fatal(err)
	}
	if exists(page) || !exists(filepath.Dir(page)) {
		t.Error("the page must go and its folder must stay")
	}
	if !exists(secret) {
		t.Error("a link led outside the cache")
	}
	if err := deletePages(filepath.Join(dir, "missing")); err != nil {
		t.Errorf("a cache that nginx has not made yet: %v", err)
	}
}

func TestClearWhileAsked(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(t.TempDir(), "s")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for range 3 { // many requests need one run
		conn, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
	}
	page := cachedPage(t, dir)
	if err := clearWhileAsked(l, dir, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if exists(page) {
		t.Error("the page is still there")
	}
	if left, err := takeRequests(l); err != nil || left {
		t.Errorf("requests left: %v %v", left, err)
	}
}

func TestLaterWorkRunsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l laterWork
		var runs atomic.Int64
		start := time.Now()
		for range 5 {
			l.do("a", time.Second, func() { runs.Add(1) })
			time.Sleep(500 * time.Millisecond)
		}
		if runs.Load() != 0 {
			t.Error("ran while changes kept coming in")
		}
		time.Sleep(time.Second)
		if runs.Load() != 1 || len(l.jobs) != 0 {
			t.Errorf("%d runs, %d jobs left", runs.Load(), len(l.jobs))
		}
		for runs.Load() == 1 && time.Since(start) < time.Minute { // endless changes don't put it off for ever
			l.do("a", time.Second, func() { runs.Add(1) })
			time.Sleep(500 * time.Millisecond)
		}
		if runs.Load() != 2 {
			t.Errorf("%d runs", runs.Load())
		}
		var last laterWork
		last.do("a", time.Hour, func() { runs.Add(1) })
		last.do("b", time.Hour, func() { runs.Add(1) })
		if last.flush(); runs.Load() != 4 || len(last.jobs) != 0 {
			t.Errorf("flush: %d runs", runs.Load())
		}
	})
}

func TestPostgresMemory(t *testing.T) {
	dir := t.TempDir()
	for _, step := range []struct{ mb, before int }{{256, 0}, {640, 256}, {640, 640}, {0, 640}, {0, 0}} {
		if before, err := replacePostgresMemory(dir, step.mb); err != nil || before != step.before {
			t.Errorf("%d MB: had %d, want %d: %v", step.mb, before, step.before, err)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left: %v", left)
	}

	clusters := t.TempDir()
	add := func(name string) {
		if err := os.MkdirAll(filepath.Join(clusters, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(clusters, name, "postgresql.conf"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := postgresCluster(clusters); err == nil {
		t.Error("found a cluster in an empty folder")
	}
	add("16/main")
	if c, err := postgresCluster(clusters); err != nil || c != (cluster{"16", "main"}) {
		t.Errorf("%v %v", c, err)
	}
	add("17/main")
	if _, err := postgresCluster(clusters); err == nil {
		t.Error("chose one of two clusters")
	}
	for _, version := range []string{"16/../../../../etc", "../../tmp/16", ""} {
		if isCluster(version, "main") {
			t.Errorf("version %q left the folder", version)
		}
	}
	if !isCluster("16", "main") {
		t.Error("the usual cluster is refused")
	}
}

func TestDropStalePages(t *testing.T) {
	dir, now := t.TempDir(), time.Unix(2_000_000_000, 0)
	page := func(name string, version, validUntil int64, written time.Time) string {
		t.Helper()
		path := filepath.Join(dir, "a", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		content := binary.NativeEndian.AppendUint64(nil, uint64(version))
		content = binary.NativeEndian.AppendUint64(content, uint64(validUntil))
		if err := errors.Join(os.WriteFile(path, content, 0o600), os.Chtimes(path, written, written)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	old := now.Add(-time.Hour)
	stay := []string{page("fresh", 5, now.Unix()-1, now.Add(-time.Minute)), page("long", 5, now.Unix()+9, old), page("just over", 5, now.Unix()-60, old)}
	gone := []string{page("over", 5, now.Unix()-600, old), page("over early", 5, now.Unix()-130, now.Add(-150*time.Second)), page("other version", 6, now.Unix()+9, old), page("unfinished", 0, 0, old)}
	outside := filepath.Join(t.TempDir(), "secret")
	if err := errors.Join(os.WriteFile(outside, nil, 0o600), os.Symlink(outside, filepath.Join(dir, "link")), syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600)); err != nil {
		t.Fatal(err)
	}
	size, err := dropStalePages(dir, now, time.Minute)
	if err != nil || size != 48 {
		t.Errorf("%d bytes left: %v", size, err)
	}
	for _, path := range append(stay, outside) {
		if !exists(path) {
			t.Errorf("%s is gone", path)
		}
	}
	for _, path := range gone {
		if exists(path) {
			t.Errorf("%s is still there", path)
		}
	}
}
