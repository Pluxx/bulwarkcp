package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"strings"
	"testing"
)

func zipped(t *testing.T, text string) string {
	t.Helper()
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	if _, err := z.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestTryArchive(t *testing.T) {
	const dump = "backups/shop.sql.gz"
	rows := strings.Repeat("INSERT INTO t VALUES (1);\n", 5000)
	whole := zipped(t, rows+"-- Dump completed on 2026-12-29\n")
	archive := func(files map[string]string) []byte {
		var out bytes.Buffer
		w := tar.NewWriter(&out)
		for name, content := range files {
			if err := w.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(content)), Mode: 0o600}); err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	var folders bytes.Buffer
	w := tar.NewWriter(&folders)
	if err := errors.Join(w.WriteHeader(&tar.Header{Name: "app/", Typeflag: tar.TypeDir, Mode: 0o750}), w.Close()); err != nil {
		t.Fatal(err)
	}
	good := archive(map[string]string{"/app/index.php": "<?php", dump: whole})
	for _, c := range []struct {
		name   string
		stream []byte
		dumps  []string
		want   string // part of the error, empty for none
	}{
		{"whole", good, []string{dump}, ""},
		{"PostgreSQL", archive(map[string]string{dump: zipped(t, rows+"--\n-- PostgreSQL database dump complete\n--\n\n\\unrestrict abc\n")}), []string{dump}, ""},
		{"no database", archive(map[string]string{"app/index.php": "<?php"}), nil, ""},
		{"new site", folders.Bytes(), nil, ""},
		{"dump missing", good, []string{dump, "backups/other.sql.gz"}, "backups/other.sql.gz"},
		{"dump cut off by the server", archive(map[string]string{dump: zipped(t, rows)}), []string{dump}, "its end is missing"},
		{"dump file cut off", archive(map[string]string{dump: whole[:len(whole)-12]}), []string{dump}, "unexpected EOF"},
		{"dump damaged", archive(map[string]string{dump: whole[:len(whole)/2] + "XXXX" + whole[len(whole)/2+4:]}), []string{dump}, dump},
		{"two faults", archive(map[string]string{dump: zipped(t, rows), "app/big": rows}), []string{dump, "backups/other.sql.gz"}, "backups/other.sql.gz"},
		{"stream cut off", archive(map[string]string{"app/big": rows})[:9000], nil, "read"},
		{"empty", archive(nil), nil, "is empty"},
	} {
		stream := bytes.NewReader(c.stream)
		out, err := tryArchive(stream, c.dumps)
		if stream.Len() > 0 {
			t.Errorf("%s: %d bytes left, so restic would die of the closed pipe", c.name, stream.Len())
		}
		if c.want == "" && (err != nil || c.name != "new site" && (out.Files == 0 || out.Bytes == 0)) || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %+v, %v", c.name, out, err)
		}
	}
}

func TestTail(t *testing.T) {
	var end lastBytes
	for _, part := range []string{strings.Repeat("a", 3*tailSize), "bc", "", strings.Repeat("d", tailSize-1)} {
		if n, err := end.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatal(n, err)
		}
	}
	if want := "c" + strings.Repeat("d", tailSize-1); string(end.last) != want {
		t.Errorf("%d bytes, starting with %.4q", len(end.last), end.last)
	}
}
