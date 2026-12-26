package fsx

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAllocate(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "swap")
	for _, size := range []int64{2 << 20, 3 << 20, 1 << 20} {
		if err := Allocate(path, size); err != nil {
			t.Fatal(err)
		}
		st, err := os.Lstat(path)
		if err != nil || st.Size() != size || st.Mode() != 0o600 || st.Sys().(*syscall.Stat_t).Blocks*512 < size {
			t.Fatalf("%d: %v %v", size, st, err)
		}
	}
	if err := Discard(path); err != nil {
		t.Fatal(err)
	}
	if err := Discard(path); err != nil {
		t.Fatal("a missing file is an error:", err)
	}
}

func TestAllocateRefusesForeignFiles(t *testing.T) {
	dir := t.TempDir()
	_ = os.Chmod(dir, 0o755)
	victim, path := filepath.Join(dir, "victim"), filepath.Join(dir, "swap")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, make := range map[string]func() error{
		"symlink": func() error { return os.Symlink(victim, path) }, "second name": func() error { return os.Link(victim, path) },
		"pipe": func() error { return syscall.Mkfifo(path, 0o600) }, "folder": func() error { return os.Mkdir(path, 0o700) },
	} {
		if err := make(); err != nil {
			t.Fatal(err)
		}
		if Allocate(path, 1<<20) == nil {
			t.Errorf("%s: accepted", name)
		}
		if name != "second name" && Discard(path) == nil {
			t.Errorf("%s: discarded", name)
		}
		_ = os.Remove(path)
	}
	if data, _ := os.ReadFile(victim); string(data) != "keep" {
		t.Errorf("the other file is %q", data)
	}
	_ = os.Chmod(dir, 0o777)
	if Allocate(path, 1<<20) == nil {
		t.Error("a folder that others can write to is accepted")
	}
}
