package siteops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

func frames(t *testing.T, head Arriving, end bool, parts ...string) *bytes.Buffer {
	t.Helper()
	body, err := json.Marshal(head)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	err = WriteFrame(&b, FrameHead, body)
	for _, part := range parts {
		err = errors.Join(err, WriteFrame(&b, FrameData, []byte(part)))
	}
	if end {
		err = errors.Join(err, WriteFrame(&b, FrameEnd, nil))
	}
	if err != nil {
		t.Fatal(err)
	}
	return &b
}

func sumOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func noPartLeft(t *testing.T, dir string) {
	t.Helper()
	_ = filepath.WalkDir(dir, func(name string, _ fs.DirEntry, _ error) error {
		if strings.Contains(name, ".bcp-upload-") {
			t.Errorf("%s is left", name)
		}
		return nil
	})
}

func TestReceive(t *testing.T) {
	known := FileFacts{Size: 10, Hash: "sha256", Sum: sumOf("helloworld")}
	wrong := FileFacts{Size: 10, Hash: "sha256", Sum: sumOf("other")}
	for name, test := range map[string]struct {
		path      string
		overwrite bool
		limit     int64
		facts     FileFacts
		cut       bool // no FrameEnd
		code      string
		stored    string // where the content has to be
	}{
		"new":                  {path: "sub/new.txt", limit: 10, facts: known, stored: "sub/new.txt"},
		"no size, no checksum": {path: "new.docx", limit: 10, facts: FileFacts{Size: -1}, stored: "new.docx"},
		"overwrite":            {path: "old.txt", overwrite: true, limit: 10, facts: known, stored: "old.txt"},
		"link inside":          {path: "in/new.txt", limit: 10, facts: known, stored: "sub/new.txt"},
		"exists":               {path: "old.txt", limit: 10, facts: known, code: "conflict"},
		"link in the way":      {path: "dangling", limit: 10, facts: known, stored: "sub/nowhere"},
		"folder in the way":    {path: "sub", overwrite: true, limit: 10, facts: known, code: "conflict"},
		"no such folder":       {path: "gone/new.txt", limit: 10, facts: known, code: "conflict"},
		"too large":            {path: "new.txt", limit: 9, facts: FileFacts{Size: -1}, code: "invalid"},
		"short":                {path: "new.txt", limit: 99, facts: FileFacts{Size: 11}, code: "failed"},
		"long":                 {path: "new.txt", limit: 99, facts: FileFacts{Size: 9}, code: "failed"},
		"wrong checksum":       {path: "new.txt", limit: 10, facts: wrong, code: "failed"},
		"unknown checksum":     {path: "new.txt", limit: 10, facts: FileFacts{Size: 10, Hash: "crc", Sum: "1"}, code: "failed"},
		"no end":               {path: "new.txt", limit: 10, facts: known, cut: true, code: "failed"},
		"no end, no size":      {path: "new.txt", limit: 10, facts: FileFacts{Size: -1}, cut: true, code: "failed"},
		"link out":             {path: "out/new.txt", overwrite: true, limit: 10, facts: known, code: "denied"},
		"file link out":        {path: "secret-link", overwrite: true, limit: 10, facts: known, code: "denied"},
		"dots":                 {path: "../new.txt", limit: 10, facts: known, code: "failed"},
		"loop of links":        {path: "loop/new.txt", limit: 10, facts: known, code: "invalid"},
		"loop as the file":     {path: "loop", overwrite: true, limit: 10, facts: known, code: "invalid"},
		"file as a folder":     {path: "old.txt/new.txt", limit: 10, facts: known, code: "failed"},
		"the folder itself":    {path: ".", overwrite: true, limit: 10, facts: known, code: "invalid"},
	} {
		t.Run(name, func(t *testing.T) {
			root, dir := app(t)
			put(t, filepath.Join(dir, "old.txt"), "old")
			put(t, filepath.Join(dir, "sub/x"), "x")
			if err := os.Chmod(filepath.Join(dir, "old.txt"), 0o600); err != nil {
				t.Fatal(err)
			}
			link(t, "sub", filepath.Join(dir, "in"))
			link(t, "sub/nowhere", filepath.Join(dir, "dangling"))
			link(t, "..", filepath.Join(dir, "out"))
			link(t, "pool", filepath.Join(dir, "loop"))
			link(t, "loop", filepath.Join(dir, "pool"))
			link(t, "../secret", filepath.Join(dir, "secret-link"))

			in := Arriving{Path: test.path, Overwrite: test.overwrite, MaxBytes: test.limit, FileFacts: test.facts}
			_, err := Receive(ctx, root, frames(t, in, !test.cut, "hello", "world"))
			noPartLeft(t, filepath.Dir(dir))
			if got := content(t, filepath.Join(filepath.Dir(dir), "secret")); got != "top secret needle" {
				t.Error("a file outside was changed")
			}
			if test.code == "" {
				if err != nil || content(t, filepath.Join(dir, test.stored)) != "helloworld" {
					t.Fatal(err)
				}
				st, _ := os.Stat(filepath.Join(dir, test.stored))
				if want := map[bool]fs.FileMode{true: 0o600, false: fileMode}[test.overwrite]; st.Mode().Perm() != want {
					t.Errorf("mode %v", st.Mode())
				}
				return
			}
			if got := codeOf(err); got != test.code {
				t.Errorf("code %q: %v", got, err)
			}
			for _, name := range []string{"new.txt", "old.txt", "loop", "pool", "sub", "gone", "secret"} {
				if err != nil && strings.Contains(err.Error(), name) {
					t.Errorf("the error has a name: %v", err)
				}
			}
			if content(t, filepath.Join(dir, "old.txt")) != "old" {
				t.Error("the old file was changed")
			}
		})
	}
}

func codeOf(err error) string {
	if coded, ok := errors.AsType[*proto.Error](err); ok {
		return coded.Code
	}
	if err != nil {
		return "failed"
	}
	return ""
}

func TestReceiveNeedsAHeadFirst(t *testing.T) {
	root, _ := app(t)
	var b bytes.Buffer
	_ = WriteFrame(&b, FrameData, []byte("x"))
	for name, from := range map[string]io.Reader{"nothing": strings.NewReader(""), "data": &b, "endless": strings.NewReader("h\xff\xff\xff\xff")} {
		if _, err := Receive(ctx, root, from); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestReceiveStopsWhenCanceled(t *testing.T) {
	root, dir := app(t)
	stopped, cancel := context.WithCancel(ctx)
	r, w := io.Pipe()
	done := make(chan error)
	go func() {
		_, err := Receive(stopped, root, r)
		done <- err
	}()
	start := frames(t, Arriving{Path: "new.txt", MaxBytes: 99, FileFacts: FileFacts{Size: -1}}, false, "hello")
	if _, err := w.Write(start.Bytes()); err != nil {
		t.Fatal(err)
	}
	cancel()
	w.Close()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	noPartLeft(t, dir)
}

// Another upload to the same place replaces the unfinished file. It must neither get our name nor be deleted.
func TestReceiveLeavesTheUploadOfOthers(t *testing.T) {
	root, dir := app(t)
	part := filepath.Join(dir, ops.UploadName("new.txt"))
	r, w := io.Pipe()
	done := make(chan error)
	go func() {
		_, err := Receive(ctx, root, r)
		done <- err
	}()
	start := frames(t, Arriving{Path: "new.txt", MaxBytes: 99, FileFacts: FileFacts{Size: -1}}, false, "hello")
	if _, err := w.Write(start.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(part); err != nil {
		t.Fatal(err)
	}
	put(t, part, "of others")
	_ = WriteFrame(w, FrameEnd, nil)
	if err := <-done; codeOf(err) != "conflict" {
		t.Error(err)
	}
	if content(t, part) != "of others" {
		t.Error("the other upload is gone")
	}
	if _, err := os.Lstat(filepath.Join(dir, "new.txt")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the file got its name")
	}
}

// Whoever renames the folder meanwhile, or puts a link in its place, gets no file elsewhere and no rest.
func TestReceiveIntoAFolderThatMoves(t *testing.T) {
	root, dir := app(t)
	in, moved, trap := filepath.Join(dir, "in"), filepath.Join(dir, "moved"), t.TempDir()
	if err := os.Mkdir(in, 0o755); err != nil {
		t.Fatal(err)
	}
	r, w := io.Pipe()
	done := make(chan error)
	go func() {
		_, err := Receive(ctx, root, r)
		done <- err
	}()
	start := frames(t, Arriving{Path: "in/new.txt", MaxBytes: 99, FileFacts: FileFacts{Size: -1}}, false, "hello")
	if _, err := w.Write(start.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(in, moved); err != nil {
		t.Fatal(err)
	}
	link(t, trap, in)
	_ = WriteFrame(w, FrameEnd, nil)
	if err := <-done; codeOf(err) != "conflict" {
		t.Error(err)
	}
	for _, folder := range []string{moved, trap} {
		if left, err := os.ReadDir(folder); err != nil || len(left) > 0 {
			t.Error(folder, left, err)
		}
	}
}

func TestDropPart(t *testing.T) {
	root, dir := app(t)
	put(t, filepath.Join(dir, "sub", ops.UploadName("a")), "half")
	link(t, "sub", filepath.Join(dir, "in"))
	for range 2 { // nothing to delete is fine
		if _, err := DropPart(ctx, root, DropPartIn{Path: "in/a"}); err != nil {
			t.Error(err)
		}
	}
	noPartLeft(t, dir)
}

// The values come from "rclone hashsum quickxor" 1.76.1.
func TestQuickXor(t *testing.T) {
	for text, want := range map[string]string{
		"":                        "0000000000000000000000000000000000000000",
		"\x4a\x01\x02":            "4a08800000000000000000000300000000000000",
		"hello\n":                 "6828031bd8f00605000000000600000000000000",
		strings.Repeat("k", 1000): "3ff9c94f7ef2939ffce4273f11ca4f15aa50852a",
	} {
		sum, err := newChecksum("quickxor")
		if err != nil {
			t.Fatal(err)
		}
		for part := range slices.Chunk([]byte(text), 7) {
			_, _ = sum.Write(part)
		}
		if got := hex.EncodeToString(sum.Sum(nil)); got != want {
			t.Errorf("%d bytes: %s", len(text), got)
		}
	}
}
