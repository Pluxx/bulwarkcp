package server

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBelowPutsEveryEntryIntoTheFolder(t *testing.T) {
	var in, out bytes.Buffer
	w := tar.NewWriter(&in)
	for _, name := range []string{"a.css", "sub/b", "../../escape"} {
		if err := errors.Join(w.WriteHeader(&tar.Header{Name: name, Size: 1, Mode: 0o644}), func() error { _, err := w.Write([]byte("x")); return err }()); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := below(&out, &in, "app/public", resticNode{Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	var names []string
	for r := tar.NewReader(&out); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
	if want := []string{"app/public/", "app/public/a.css", "app/public/sub/b", "app/public/escape"}; !slices.Equal(names, want) {
		t.Fatal(names)
	}
}

func TestRenamedSnapshotIsTheNewOneOfTheSameTime(t *testing.T) {
	at := time.Date(2026, 12, 1, 3, 0, 0, 7, time.UTC)
	old := resticSnapshot{ID: "aaa", Time: at}
	other := resticSnapshot{ID: "bbb", Time: at.Add(time.Hour)}
	id, err := renamedSnapshot([]resticSnapshot{old, other}, []resticSnapshot{other, {ID: "ccc", Time: at}}, old)
	if err != nil || id != "ccc" {
		t.Fatal(id, err)
	}
	if _, err := renamedSnapshot([]resticSnapshot{old}, []resticSnapshot{old}, old); err == nil {
		t.Fatal("found a snapshot that is not new")
	}
	if _, err := matchOne([]resticSnapshot{{ID: "aaa1"}, {ID: "aaa2"}}, "aaa"); err == nil {
		t.Fatal("two snapshots match")
	}
}

func TestLineWriterSplitsAndBounds(t *testing.T) {
	var lines []string
	w := &lineWriter{line: func(l []byte) error { lines = append(lines, string(l)); return nil }}
	for _, part := range []string{"on", "e\ntwo\nthr", "ee\n"} {
		if _, err := w.Write([]byte(part)); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(lines, []string{"one", "two", "three"}) {
		t.Fatal(lines)
	}
	if _, err := w.Write([]byte(strings.Repeat("x", maxLine+1))); err == nil {
		t.Fatal("a line without end is accepted")
	}
}
