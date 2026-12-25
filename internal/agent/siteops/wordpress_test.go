package siteops

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

func packed(t *testing.T, headers ...tar.Header) []byte {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	w := tar.NewWriter(z)
	for _, h := range headers {
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		_, _ = io.CopyN(w, zeros{}, h.Size)
	}
	if err := errors.Join(w.Close(), z.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestUnpackWordPress(t *testing.T) {
	file := func(name string, size int64) tar.Header {
		return tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o4777}
	}
	top := tar.Header{Typeflag: tar.TypeDir, Name: "wordpress/"}
	good := packed(t, top, file("wordpress/index.php", 10), file("wordpress/wp-admin/a.php", 90))
	root, dir := app(t)
	if err := unpackWordPress(ctx, root, bytes.NewReader(good), treeLimits{files: 3, bytes: 100}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(dir + "/wp-admin/a.php"); err != nil || st.Mode() != fileMode || st.Size() != 90 {
		t.Errorf("%v %v", st, err)
	}
	for name, archive := range map[string][]byte{
		"size":        packed(t, file("wordpress/a", 60), file("wordpress/b", 60)),
		"count":       packed(t, file("wordpress/a", 0), file("wordpress/b", 0), file("wordpress/c", 0), file("wordpress/d", 0)),
		"parent":      packed(t, file("wordpress/../../secret", 1)),
		"absolute":    packed(t, file("/etc/passwd", 1)),
		"other top":   packed(t, file("index.php", 1)),
		"top is file": packed(t, file("wordpress", 1)),
		"symlink":     packed(t, tar.Header{Typeflag: tar.TypeSymlink, Name: "wordpress/a", Linkname: "../../secret"}),
		"hard link":   packed(t, tar.Header{Typeflag: tar.TypeLink, Name: "wordpress/a", Linkname: "wordpress/index.php"}),
		"pipe":        packed(t, tar.Header{Typeflag: tar.TypeFifo, Name: "wordpress/a"}),
		"twice":       packed(t, file("wordpress/a", 1), file("wordpress/a", 1)),
		"cut off":     good[:len(good)-9],
		"no archive":  []byte("<html>"),
	} {
		root, dir := app(t)
		if err := unpackWordPress(ctx, root, bytes.NewReader(archive), treeLimits{files: 3, bytes: 100}); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if got := content(t, dir+"/../secret"); got != "top secret needle" {
			t.Errorf("%s: wrote outside: %q", name, got)
		}
	}
}

func TestWordPressFolder(t *testing.T) {
	root, dir := app(t)
	put(t, dir+"/public/"+wordPressStage+"/left/over", "x")
	if err := PrepareWordPress(root, "public"); err != nil {
		t.Fatal(err)
	}
	archive := packed(t, tar.Header{Typeflag: tar.TypeReg, Name: "wordpress/index.php"})
	if err := ReceiveWordPress(ctx, root, "public", bytes.NewReader(archive)); err != nil {
		t.Fatal(err)
	}
	file := dir + "/public/" + wordPressStage + "/wp-config.php"
	if st, err := os.Stat(file); err != nil || st.Mode() != fs.FileMode(0o600) {
		t.Fatalf("%v %v", st, err)
	}
	config := content(t, file)
	values := map[string]bool{}
	for _, m := range regexp.MustCompile(`define\('\w+_(?:KEY|SALT)', '([A-Z2-7]{52})'\);`).FindAllStringSubmatch(config, -1) {
		values[m[1]] = true
	}
	if len(values) != 8 || !strings.HasPrefix(config, "<?php\n") {
		t.Errorf("%d different salts in %s", len(values), config)
	}
	if err := DiscardWordPress(root, "public"); err != nil {
		t.Fatal(err)
	}
	put(t, dir+"/public/index.html", "mine")
	wantCode(t, PrepareWordPress(root, "public"), "conflict")
	link(t, "..", dir+"/up")
	if PrepareWordPress(root, "up") == nil {
		t.Error("followed a link out of the app folder")
	}
}

func TestCopyChecked(t *testing.T) {
	const sum = "a9993e364706816aba3e25717850c26c9cd0d89d" // of "abc"
	var out bytes.Buffer
	if err := copyChecked(&out, strings.NewReader("abc"), sum+"\n"); err != nil || out.String() != "abc" {
		t.Errorf("%q %v", out.String(), err)
	}
	for _, c := range [][2]string{{"abd", sum}, {"abc", ""}, {"abc", "<html>"}} {
		out.Reset()
		if copyChecked(&out, strings.NewReader(c[0]), c[1]) == nil || out.Len() > 0 {
			t.Errorf("accepted %q with %q", c[0], c[1])
		}
	}
}

func TestInstallerError(t *testing.T) {
	for out, want := range map[string]string{
		"\nerror: The database does not answer: no\nmore": "The database does not answer: no",
		"":                 "the installer stopped without a message",
		"<p>\nOld PHP\n\n": "the installer stopped: Old PHP",
	} {
		if got := installerError(out); got != want {
			t.Errorf("%q: %q", out, got)
		}
	}
}
