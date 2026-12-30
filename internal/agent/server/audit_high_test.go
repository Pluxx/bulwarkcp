package server

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"slices"
	"syscall"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestRemovedLoopbackPortStaysClosed(t *testing.T) {
	port := publishedPort{Protocol: "tcp", Port: 5432}
	before := stackPorts{Current: []publishedPort{port}, Loopback: []publishedPort{port}}
	after := before.next(nil, nil)
	if !slices.Contains(after.closed(), port) {
		t.Error("open while the last version may still run")
	}
	if again := after.next(nil, nil); !slices.Contains(again.closed(), port) {
		t.Error("open after a second change")
	}
}

func TestSignInsAreNotCutBeforeTenantsAreLeftOut(t *testing.T) {
	if slices.Contains(journalArgs(ops.JournalReadIn{Source: "signin", Lines: 7}), "--lines=7") {
		t.Error("journalctl counts lines of tenants")
	}
	if !slices.Contains(journalArgs(ops.JournalReadIn{Source: "nginx", Lines: 7}), "--lines=7") {
		t.Error("everything is read")
	}
}

func TestOpenFolderFollowsNoLink(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/volume/config", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("volume", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if at, err := openFolder(root, "volume/config"); err != nil {
		t.Error(err)
	} else {
		at.Close()
	}
	if _, err := openFolder(root, "link/config"); err == nil {
		t.Error("followed a link")
	}
}

func TestRestoredFolderKeepsItsHardLinks(t *testing.T) {
	var from, to bytes.Buffer
	w := tar.NewWriter(&from)
	for _, h := range []tar.Header{{Name: "a", Typeflag: tar.TypeReg}, {Name: "b", Typeflag: tar.TypeLink, Linkname: "../a"}} {
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := below(&to, &from, "app/x", resticNode{Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	for r := tar.NewReader(&to); ; {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeLink && h.Linkname != "app/x/a" {
			t.Errorf("leads to %q", h.Linkname)
		}
	}
}

func TestLogsArePlainFiles(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(dir+"/pipe", 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := openLog(root, "pipe"); err == nil {
		t.Error("opened a pipe")
	}
}

func TestImageSizesOfTheRegistryAreChecked(t *testing.T) {
	m := manifest{}
	m.Layers = append(m.Layers, m.Config)
	if m.Config.Size = -1; true {
		if _, err := m.size(); err == nil {
			t.Error("a negative size could hide the others")
		}
	}
}
