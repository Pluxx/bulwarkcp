package siteops

import (
	"os"
	"slices"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestListRepositories(t *testing.T) {
	dir := t.TempDir()
	for _, folder := range []string{"shop/.git", "shop/vendor/x/.git", "clients/a/.git", "a/b/c/.git", "a/b/c2/d/.git", ".hidden/.git", "bad$name/.git", "plain"} {
		if err := os.MkdirAll(dir+"/"+folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/", dir+"/out"); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	out, err := ListRepositories(t.Context(), root, ops.CodingGitListIn{})
	if err != nil || !slices.Equal(out.Folders, []string{"a/b/c", "clients/a", "shop"}) {
		t.Error(out.Folders, err)
	}
}

func TestWriteTask(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, task := range []string{"first", "second"} {
		if _, err := WriteTask(t.Context(), root, ops.CodingConsoleStartIn{ID: 7, Task: task}); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(dir + "/.consoles/7.task"); err != nil || string(data) != task {
			t.Error(string(data), err)
		}
	}
}
