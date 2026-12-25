package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCleanBelow(t *testing.T) {
	outside, dir := t.TempDir(), t.TempDir()
	for _, f := range []string{filepath.Join(outside, "keep"), filepath.Join(dir, "a.sql"), filepath.Join(dir, "b.sql")} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for name, ok := range map[string]bool{"a.sql": true, "missing": true, ".": false, "link/keep": false} {
		if err := cleanBelow(root, name); (err == nil) != ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := cleanBelow(root, "link"); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Error("deleted through a link")
	}
	if _, err := os.Stat(filepath.Join(dir, "b.sql")); err != nil {
		t.Error("deleted too much")
	}
}
