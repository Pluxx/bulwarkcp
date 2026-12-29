package siteops

import (
	"archive/zip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

// trashSite is a site folder with its app root and an empty trash next to it.
func trashSite(t *testing.T) (*os.Root, string, string) {
	t.Helper()
	root, dir := app(t)
	trash := filepath.Join(filepath.Dir(dir), TrashName)
	if err := os.Mkdir(trash, 0o700); err != nil {
		t.Fatal(err)
	}
	return root, dir, trash
}

func failed(results []ops.FileResult) (names []string) {
	for _, r := range results {
		if r.Error != "" {
			names = append(names, r.Name)
		}
	}
	return names
}

func TestMoveManyNeverReplaces(t *testing.T) {
	root, dir := app(t)
	put(t, filepath.Join(dir, "a"), "new")
	put(t, filepath.Join(dir, "b"), "b")
	put(t, filepath.Join(dir, "sub", "a"), "old")
	out, err := MoveMany(ctx, root, ops.FileMoveManyIn{Folder: ".", Names: []string{"a", "b", "missing", "sub"}, To: "sub"})
	if err != nil {
		t.Fatal(err)
	}
	if got := failed(out.Results); !slices.Equal(got, []string{"a", "missing", "sub"}) {
		t.Fatalf("failed %v", got)
	}
	if content(t, filepath.Join(dir, "sub", "a")) != "old" || content(t, filepath.Join(dir, "a")) != "new" || content(t, filepath.Join(dir, "sub", "b")) != "b" {
		t.Fatal("wrong content")
	}
	if _, err := MoveMany(ctx, root, ops.FileMoveManyIn{Folder: ".", Names: []string{"a"}, To: "nowhere"}); err == nil {
		t.Fatal("moved into a missing folder")
	}
}

func TestTrashKeepsThePathAndRestores(t *testing.T) {
	root, dir, trash := trashSite(t)
	put(t, filepath.Join(dir, "public", "css", "a.css"), "a")
	link(t, "../../secret", filepath.Join(dir, "public", "out"))
	out, err := RemoveMany(ctx, root, ops.FileRemoveManyIn{Folder: "public", Names: []string{"css", "out", "none"}})
	if err != nil || !slices.Equal(failed(out.Results), []string{"none"}) {
		t.Fatal(out, err)
	}
	list, err := TrashList(ctx, root, ops.FileTrashListIn{})
	if err != nil || len(list.Entries) != 2 {
		t.Fatal(list, err)
	}
	ids := map[string]string{}
	for _, e := range list.Entries {
		ids[e.Path] = e.ID
	}
	if content(t, filepath.Join(trash, ids["public/css"], "public", "css", "a.css")) != "a" || content(t, filepath.Join(filepath.Dir(dir), "secret")) == "" {
		t.Fatal("not where it belongs")
	}
	// The folder above is gone meanwhile: it is made again.
	if err := os.RemoveAll(filepath.Join(dir, "public")); err != nil {
		t.Fatal(err)
	}
	restored, err := TrashRestore(ctx, root, ops.FileTrashRestoreIn{Ids: []string{ids["public/css"], ids["public/out"]}})
	if err != nil || len(failed(restored.Results)) != 0 {
		t.Fatal(restored, err)
	}
	if content(t, filepath.Join(dir, "public", "css", "a.css")) != "a" {
		t.Fatal("not restored")
	}
	if left, _ := os.ReadDir(trash); len(left) != 0 {
		t.Fatal("left in the trash", left)
	}
}

func TestRestoreNeverReplacesAndStaysInside(t *testing.T) {
	root, dir, _ := trashSite(t)
	put(t, filepath.Join(dir, "d", "a"), "old")
	if _, err := RemoveMany(ctx, root, ops.FileRemoveManyIn{Folder: "d", Names: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	list, _ := TrashList(ctx, root, ops.FileTrashListIn{})
	id := list.Entries[0].ID
	put(t, filepath.Join(dir, "d", "a"), "new")
	out, err := TrashRestore(ctx, root, ops.FileTrashRestoreIn{Ids: []string{id}})
	if err != nil || len(failed(out.Results)) != 1 || content(t, filepath.Join(dir, "d", "a")) != "new" {
		t.Fatal(out, err)
	}
	// A link put where the folder was must not lead the file outside.
	outside := t.TempDir()
	if err := os.RemoveAll(filepath.Join(dir, "d")); err != nil {
		t.Fatal(err)
	}
	link(t, outside, filepath.Join(dir, "d"))
	out, err = TrashRestore(ctx, root, ops.FileTrashRestoreIn{Ids: []string{id}})
	if err != nil || len(failed(out.Results)) != 1 {
		t.Fatal(out, err)
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 {
		t.Fatal("written outside", left)
	}
}

func TestPermanentDeleteAndDropping(t *testing.T) {
	root, dir, trash := trashSite(t)
	put(t, filepath.Join(dir, "gone"), "x")
	if _, err := RemoveMany(ctx, root, ops.FileRemoveManyIn{Folder: ".", Names: []string{"gone"}, Permanent: true}); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(trash); len(left) != 0 {
		t.Fatal("a permanent delete used the trash")
	}
	put(t, filepath.Join(trash, "1000000000-1-AAAAAAAAAAAA", "old"), "x")
	put(t, filepath.Join(trash, "2000000000-1-BBBBBBBBBBBB", "new"), "x")
	closed := filepath.Join(trash, "1000000000-1-CCCCCCCCCCCC", "shut")
	put(t, filepath.Join(closed, "f"), "x")
	if err := os.Chmod(closed, 0o500); err != nil {
		t.Fatal(err)
	}
	out, err := TrashDrop(ctx, root, ops.FileTrashDropIn{Before: 1500000000})
	if err != nil || out.Removed != 2 {
		t.Fatal(out, err)
	}
	out, err = TrashDrop(ctx, root, ops.FileTrashDropIn{Ids: []string{"2000000000-1-BBBBBBBBBBBB", "2000000000-1-ZZZZZZZZZZZZ"}})
	if err != nil || out.Removed != 1 {
		t.Fatal(out, err)
	}
}

func TestNoTrashIsAnEmptyOne(t *testing.T) {
	root, _ := app(t)
	list, err := TrashList(ctx, root, ops.FileTrashListIn{})
	if err != nil || len(list.Entries) != 0 {
		t.Fatal(list, err)
	}
	out, err := TrashDrop(ctx, root, ops.FileTrashDropIn{All: true})
	if err != nil || out.Removed != 0 {
		t.Fatal(out, err)
	}
}

func TestSelectionIsPackedIntoOneZip(t *testing.T) {
	root, dir := app(t)
	put(t, filepath.Join(dir, "d", "a"), "a")
	put(t, filepath.Join(dir, "d", "sub", "b"), "b")
	put(t, filepath.Join(dir, "d", "other"), "no")
	link(t, "../../secret", filepath.Join(dir, "d", "out"))
	if _, err := Archive(ctx, root, ops.FileArchiveIn{Path: "d", Names: []string{"a", "sub", "out"}}); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(filepath.Join(dir, "d", "files.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"a", "sub/", "sub/b"}) {
		t.Fatal(names)
	}
}
