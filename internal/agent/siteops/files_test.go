package siteops

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

var ctx = context.Background()

// app returns a site folder with an app root and a secret next to it.
func app(t *testing.T) (*os.Root, string) {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "app")
	put(t, filepath.Join(base, "secret"), "top secret needle")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, dir
}

func put(t *testing.T, file, content string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(content), 0o644)); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func content(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *proto.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("got %v, want code %s", err, code)
	}
}

func TestLinksCannotLeadOutside(t *testing.T) {
	root, dir := app(t)
	link(t, "../secret", dir+"/relative")
	link(t, filepath.Dir(dir)+"/secret", dir+"/absolute")
	link(t, "..", dir+"/parent")
	link(t, "loop", dir+"/loop")
	for _, name := range []string{"relative", "absolute", "parent/secret", "loop"} {
		if _, err := Read(ctx, root, ops.FileReadIn{Path: name, Length: 10}); err == nil {
			t.Errorf("read through %s", name)
		}
		if _, err := Write(ctx, root, ops.FileWriteIn{Path: name, Final: true, Data: []byte("x")}); err == nil {
			t.Errorf("wrote through %s", name)
		}
		if _, err := Chmod(ctx, root, ops.FileChmodIn{Path: name, Mode: "777"}); err == nil {
			t.Errorf("chmod through %s", name)
		}
	}
	for _, name := range []string{"parent/x", "parent/app2/x"} {
		if _, err := Mkdir(ctx, root, ops.FileMkdirIn{Path: name}); err == nil {
			t.Errorf("mkdir %s", name)
		}
	}
	if _, err := Delete(ctx, root, ops.FileDeleteIn{Path: "parent/secret"}); err == nil {
		t.Error("deleted outside")
	}
	if _, err := Rename(ctx, root, ops.FileRenameIn{From: "parent/secret", To: "mine"}); err == nil {
		t.Error("moved a file in from outside")
	}
	if _, err := Delete(ctx, root, ops.FileDeleteIn{Path: "relative"}); err != nil {
		t.Errorf("the link itself can be deleted: %v", err)
	}
	if got := content(t, filepath.Dir(dir)+"/secret"); got != "top secret needle" {
		t.Errorf("secret is now %q", got)
	}
	found, err := Search(ctx, root, ops.FileSearchIn{Path: ".", Text: "needle"})
	if err != nil || len(found.Matches) != 0 {
		t.Errorf("search left the folder: %v %v", found.Matches, err)
	}
}

func TestLinksInsideWork(t *testing.T) {
	root, dir := app(t)
	put(t, dir+"/shared/.env", "A=1")
	_ = os.MkdirAll(dir+"/releases/1", 0o755)
	link(t, "releases/1", dir+"/current")
	link(t, "../../shared/.env", dir+"/releases/1/.env")
	link(t, dir+"/shared", dir+"/absolute")
	if _, err := Write(ctx, root, ops.FileWriteIn{Path: "current/.env", Final: true, Data: []byte("A=2")}); err != nil {
		t.Fatal(err)
	}
	if got := content(t, dir+"/shared/.env"); got != "A=2" {
		t.Errorf("shared file is %q: the link was replaced", got)
	}
	out, err := Read(ctx, root, ops.FileReadIn{Path: "absolute/.env", Length: 100})
	if out.Path == "" || strings.HasPrefix(out.Path, "absolute") {
		t.Errorf("the path still has a link: %q", out.Path)
	}
	if err != nil || string(out.Data) != "A=2" {
		t.Errorf("%q %v", out.Data, err)
	}
}

func TestWriteInChunks(t *testing.T) {
	root, dir := app(t)
	put(t, dir+"/a.txt", "old")
	_ = os.Chmod(dir+"/a.txt", 0o640)
	before, _ := Read(ctx, root, ops.FileReadIn{Path: "a.txt", Length: 1})
	write := func(offset int64, data string, final bool, etag string) (ops.FileWriteOut, error) {
		return Write(ctx, root, ops.FileWriteIn{Path: "a.txt", Offset: offset, Data: []byte(data), Final: final, ETag: etag})
	}
	_, err := write(3, "x", false, "")
	wantCode(t, err, "conflict") // no upload started
	if _, err := write(0, "one", false, before.ETag); err != nil {
		t.Fatal(err)
	}
	if got := content(t, dir+"/a.txt"); got != "old" {
		t.Fatalf("target changed before the end: %q", got)
	}
	_, err = write(9, "x", false, "")
	wantCode(t, err, "conflict") // a gap
	for range 2 {                // a repeated chunk
		if _, err := write(3, "two", false, ""); err != nil {
			t.Fatal(err)
		}
	}
	out, err := write(6, "three", true, before.ETag)
	if err != nil || out.ETag == before.ETag {
		t.Fatal(out, err)
	}
	if got := content(t, dir+"/a.txt"); got != "onetwothree" {
		t.Errorf("got %q", got)
	}
	if st, _ := os.Stat(dir + "/a.txt"); st.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", st.Mode())
	}
	_, err = write(0, "late", true, before.ETag)
	wantCode(t, err, "conflict")
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
	_, err = Write(ctx, root, ops.FileWriteIn{Path: ".", Final: true})
	wantCode(t, err, "invalid")
}

func TestExclusiveUpload(t *testing.T) {
	root, dir := app(t)
	in := ops.FileWriteIn{Path: "new.txt", Exclusive: true, Data: []byte("one")}
	if _, err := Write(ctx, root, in); err != nil {
		t.Fatal(err)
	}
	put(t, dir+"/new.txt", "made meanwhile")
	in.Offset, in.Final = 3, true
	_, err := Write(ctx, root, in)
	wantCode(t, err, "conflict")
	if got := content(t, dir+"/new.txt"); got != "made meanwhile" {
		t.Errorf("replaced by %q", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
	in.Path, in.Offset = "other.txt", 0
	if _, err := Write(ctx, root, in); err != nil || content(t, dir+"/other.txt") != "one" {
		t.Error("a new file:", err)
	}
}

func TestPipeDoesNotBlock(t *testing.T) {
	root, dir := app(t)
	if err := syscall.Mkfifo(dir+"/pipe", 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := Read(ctx, root, ops.FileReadIn{Path: "pipe", Length: 10})
		done <- err
	}()
	select {
	case err := <-done:
		wantCode(t, err, "invalid")
	case <-time.After(5 * time.Second):
		t.Fatal("blocked")
	}
}

func TestList(t *testing.T) {
	root, dir := app(t)
	put(t, dir+"/b.txt", "1")
	put(t, dir+"/z/f", "1")
	link(t, "z", dir+"/to-folder")
	link(t, "../secret", dir+"/outside")
	out, err := List(ctx, root, ops.FileListIn{Path: "."})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range out.Entries {
		names = append(names, e.Name)
	}
	if got := strings.Join(names, " "); got != "to-folder z b.txt outside" {
		t.Errorf("order: %s", got)
	}
	for i := range maxEntries + 1 {
		put(t, dir+"/many/"+strings.Repeat("n", 200)+string(rune('a'+i%26))+time.Duration(i).String(), "")
	}
	if out, err = List(ctx, root, ops.FileListIn{Path: "many"}); err != nil || !out.Truncated || len(out.Entries) == 0 {
		t.Errorf("%d entries, truncated %v, %v", len(out.Entries), out.Truncated, err)
	}
}

func TestRenameDeleteChmod(t *testing.T) {
	root, dir := app(t)
	put(t, dir+"/a", "a")
	put(t, dir+"/b", "b")
	put(t, dir+"/d/x", "x")
	_, err := Rename(ctx, root, ops.FileRenameIn{From: "a", To: "b"})
	wantCode(t, err, "conflict")
	_, err = Rename(ctx, root, ops.FileRenameIn{From: "d", To: "d/e"})
	wantCode(t, err, "invalid")
	_, err = Rename(ctx, root, ops.FileRenameIn{From: "a", To: "d", Overwrite: true})
	wantCode(t, err, "conflict")
	if _, err := Rename(ctx, root, ops.FileRenameIn{From: "a", To: "b", Overwrite: true}); err != nil {
		t.Error(err)
	}
	put(t, dir+"/a", "a")
	if _, err := Rename(ctx, root, ops.FileRenameIn{From: "a", To: "d/a"}); err != nil {
		t.Error(err)
	}
	_, err = Delete(ctx, root, ops.FileDeleteIn{Path: "."})
	wantCode(t, err, "invalid")
	_, err = Chmod(ctx, root, ops.FileChmodIn{Path: ".", Mode: "777"})
	wantCode(t, err, "invalid")
	if err := os.Chmod(dir+"/b", 0o755|os.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	if _, err := Chmod(ctx, root, ops.FileChmodIn{Path: "b", Mode: "0711"}); err != nil {
		t.Error(err)
	}
	if st, _ := os.Stat(dir + "/b"); st.Mode() != 0o711 {
		t.Errorf("mode %v", st.Mode())
	}
	if _, err := Delete(ctx, root, ops.FileDeleteIn{Path: "d"}); err != nil {
		t.Error(err)
	}
	if _, err := Delete(ctx, root, ops.FileDeleteIn{Path: "d"}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("second delete: %v", err)
	}
}

func TestSearch(t *testing.T) {
	root, dir := app(t)
	put(t, dir+"/a.php", "first\n  "+strings.Repeat("é", 300)+"needle"+strings.Repeat("y", 300)+"\n")
	put(t, dir+"/vendor/b.php", "needle\n")
	put(t, dir+"/image", "\x00needle")
	put(t, dir+"/new\nline", "needle")
	out, err := Search(ctx, root, ops.FileSearchIn{Path: ".", Text: "needle"})
	if err != nil || len(out.Matches) != 2 || !strings.HasPrefix(out.Matches[0], "a.php:2:") || !strings.Contains(out.Matches[0], "needle") ||
		len(out.Matches[0]) > 2*maxLineText || out.Matches[1] != "new?line:1:needle" {
		t.Errorf("%q %v", out.Matches, err)
	}
	if out, _ = Search(ctx, root, ops.FileSearchIn{Path: "vendor", Text: "needle"}); len(out.Matches) != 1 {
		t.Errorf("inside vendor: %q", out.Matches)
	}
	put(t, dir+"/many", strings.Repeat("needle\n", maxMatches+5))
	if out, _ = Search(ctx, root, ops.FileSearchIn{Path: "many", Text: "needle"}); len(out.Matches) != maxMatches || !out.Truncated {
		t.Errorf("%d matches, truncated %v", len(out.Matches), out.Truncated)
	}
}

func TestArchiveAndExtract(t *testing.T) {
	root, dir := app(t)
	put(t, dir+"/site/a.txt", "a")
	put(t, dir+"/site/sub/run.sh", "b")
	_ = os.Chmod(dir+"/site/sub/run.sh", 0o755)
	link(t, "../../secret", dir+"/site/link")
	for range 2 {
		if _, err := Archive(ctx, root, ops.FileArchiveIn{Path: "site"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Extract(ctx, root, ops.FileExtractIn{Path: "site-1.zip"}); err != nil {
		t.Fatal(err)
	}
	if got := content(t, dir+"/site-1/site/sub/run.sh"); got != "b" {
		t.Errorf("got %q", got)
	}
	if st, _ := os.Stat(dir + "/site-1/site/sub/run.sh"); st.Mode().Perm() != 0o755 {
		t.Errorf("mode %v", st.Mode())
	}
	if _, err := Extract(ctx, root, ops.FileExtractIn{Path: "site.zip"}); err != nil {
		t.Fatal(err)
	}
	if got := content(t, dir+"/site-2/site/a.txt"); got != "a" {
		t.Errorf("got %q", got)
	}
	_, err := Archive(ctx, root, ops.FileArchiveIn{Path: "."})
	wantCode(t, err, "invalid")
}

func TestExtractRefusesHostileArchives(t *testing.T) {
	entry := func(name string, mode os.FileMode, body string) func(*zip.Writer) {
		return func(z *zip.Writer) {
			h := &zip.FileHeader{Name: name, Method: zip.Deflate}
			h.SetMode(mode)
			w, _ := z.CreateHeader(h)
			_, _ = w.Write([]byte(body))
		}
	}
	limits := zipLimits{entries: 20, bytes: 1 << 20, ratio: 10, freeSize: 1000}
	many := func(z *zip.Writer) {
		for i := range 21 {
			entry(strings.Repeat("x", i+1), 0o644, "")(z)
		}
	}
	cases := map[string]func(*zip.Writer){
		"parent":        entry("../evil", 0o644, "x"),
		"nested parent": entry("a/../../evil", 0o644, "x"),
		"absolute":      entry("/evil", 0o644, "x"),
		"backslash":     entry(`..\evil`, 0o644, "x"),
		"link":          entry("link", 0o777|os.ModeSymlink, "/etc/passwd"),
		"device":        entry("dev", 0o666|os.ModeDevice, ""),
		"ratio":         entry("bomb", 0o644, strings.Repeat("0", 500_000)),
		"many":          many,
		"many folders":  entry(strings.Repeat("d/", 30)+"f", 0o644, "x"),
		"twice":         func(z *zip.Writer) { entry("a", 0o644, "1")(z); entry("a", 0o644, "2")(z) },
		"file as folder": func(z *zip.Writer) {
			entry("a", 0o644, "1")(z)
			entry("a/b", 0o644, "2")(z)
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			root, dir := app(t)
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			build(z)
			_ = z.Close()
			put(t, dir+"/evil.zip", buf.String())
			if err := extract(ctx, root, "evil.zip", limits); err == nil {
				t.Error("accepted")
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 1 {
				t.Errorf("left behind: %v", entries)
			}
		})
	}
	root, dir := app(t)
	put(t, dir+"/no.zip", "not a zip")
	wantCode(t, extract(ctx, root, "no.zip", limits), "invalid")
}
