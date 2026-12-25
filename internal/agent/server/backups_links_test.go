package server

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"maps"
	"strings"
	"testing"
	"time"
)

func TestRestoreLeavesOutLinksWithoutTarget(t *testing.T) {
	when := time.Unix(1_700_000_000, 123_456_789)
	files := []tar.Header{
		{Typeflag: tar.TypeDir, Name: "app/", Mode: 0o2750, Uid: 1234, Gname: "s_demo", ModTime: when},
		{Typeflag: tar.TypeSymlink, Name: "app/gone", ModTime: when},
		{Typeflag: tar.TypeReg, Name: "app/" + strings.Repeat("long/", 60) + "\xff ü.txt", Mode: 0o4640, Size: 5, ModTime: when, PAXRecords: map[string]string{"SCHILY.xattr.user.note": "kept"}},
		{Typeflag: tar.TypeSymlink, Name: "app/current", Linkname: "releases/7", ModTime: when},
	}
	var in, out bytes.Buffer
	w := tar.NewWriter(&in)
	for _, h := range files {
		h.Format = tar.FormatPAX
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			_, _ = io.WriteString(w, "hello")
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	in.Write(make([]byte, 4096)) // padding
	whole := bytes.Clone(in.Bytes())

	dropped, err := withoutBrokenLinks(&out, &in)
	if err != nil || dropped != 1 || in.Len() != 0 {
		t.Fatalf("dropped %d, %d bytes unread: %v", dropped, in.Len(), err)
	}
	r := tar.NewReader(&out)
	for _, want := range []tar.Header{files[0], files[2], files[3]} {
		got, err := r.Next()
		if err != nil {
			t.Fatal(err)
		}
		if got.Name != want.Name || got.Linkname != want.Linkname || got.Mode != want.Mode || got.Uid != want.Uid || got.Gname != want.Gname || !got.ModTime.Equal(when) {
			t.Errorf("%+v became %+v", want, got)
		}
		if note := "SCHILY.xattr.user.note"; got.PAXRecords[note] != want.PAXRecords[note] {
			t.Errorf("records: %v", maps.Clone(got.PAXRecords))
		}
		if data, _ := io.ReadAll(r); int64(len(data)) != want.Size {
			t.Errorf("%s has %d bytes", got.Name, len(data))
		}
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("after the last entry: %v", err)
	}
	if _, err := withoutBrokenLinks(io.Discard, bytes.NewReader(whole[:1500])); err == nil {
		t.Error("a cut-off backup passed as complete")
	}
}
