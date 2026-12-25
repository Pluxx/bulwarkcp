package sitezip

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const password = "correct horse battery"

type tree map[string]string

func (files tree) make(t *testing.T) *os.Root {
	t.Helper()
	dir := t.TempDir()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		if target, ok := strings.CutPrefix(files[name], "-> "); ok {
			err = os.Symlink(target, full)
		} else {
			err = os.WriteFile(full, []byte(files[name]), 0o640)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func pack(t *testing.T, p Packer, folders ...Folder) []byte {
	t.Helper()
	p.Note = t.Logf
	var out bytes.Buffer
	if _, err := p.Pack(t.Context(), &out, folders...); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func unpack(t *testing.T, u Unpacker, data []byte) (map[string]string, error) {
	t.Helper()
	if u.MaxBytes == 0 {
		u.MaxBytes = 1 << 30
	}
	var stream bytes.Buffer
	if err := u.Tar(t.Context(), &stream, bytes.NewReader(data), int64(len(data))); err != nil {
		return nil, err
	}
	found := map[string]string{}
	for r := tar.NewReader(&stream); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return found, nil
		}
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		found[h.Name] = string(content)
		if h.Typeflag == tar.TypeSymlink {
			found[h.Name] = "-> " + h.Linkname
		}
		if h.Typeflag == tar.TypeReg && h.Mode != 0o640 {
			t.Errorf("%s: mode %o", h.Name, h.Mode)
		}
	}
}

func TestPackAndUnpack(t *testing.T) {
	random := make([]byte, 3<<20+7) // more than one block of the key stream, not a multiple of it
	_, _ = rand.Read(random)
	app := tree{
		"public/index.php": strings.Repeat("<?php echo 1;", 10000), "empty": "", "photo.JPG": string(random), "random": string(random),
		"out": "-> /etc/shadow", "in": "-> public/index.php", "ä ö/\xff.txt": "name", "var/cache/x": "no", "deep/var/cache/x": "no", "var/cached": "yes",
		".restore-aaaaaaaa/x": "no", "tagged/CACHEDIR.TAG": "Signature: 8a477f597d28d172789f06886806bc55\n", "tagged/x": "no", "fake/CACHEDIR.TAG": "x", "fake/x": "yes",
	}
	dumps := tree{"shop.sql.gz": "dump", "shop.sql.gz.part": "no"}
	want := map[string]string{"app/": "", "backups/": "", "app/tagged/": "", "backups/shop.sql.gz": "dump"}
	for _, dir := range []string{"public", "ä ö", "var", "deep", "deep/var", "fake"} {
		want["app/"+dir+"/"] = ""
	}
	for name, content := range app {
		if content != "no" && !strings.HasPrefix(name, "tagged/") {
			want["app/"+name] = content
		}
	}
	exclude := []string{"app/**/var/cache", "app/.restore-*", "backups/*.part"}
	for _, secret := range []string{"", password} {
		data := pack(t, Packer{Password: secret, Exclude: exclude}, Folder{"app", app.make(t)}, Folder{"backups", dumps.make(t)})
		got, err := unpack(t, Unpacker{Password: secret}, data)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got, want) {
			t.Errorf("password %q: got %q, want %q", secret, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
		}
		if got, err = unpack(t, Unpacker{Password: secret, Folder: "app"}, data); err != nil || got["public/index.php"] != app["public/index.php"] || len(got) != len(want)-3 {
			t.Errorf("only app: %q, %v", slices.Sorted(maps.Keys(got)), err)
		}
		if secret != "" && bytes.Contains(data, []byte("/etc/shadow")) {
			t.Error("the target of a link is readable without the password")
		}
	}
}

func TestDamageIsFound(t *testing.T) {
	data := pack(t, Packer{Password: password}, Folder{"app", tree{"a": strings.Repeat("some text ", 1000)}.make(t)})
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	f := z.File[1]
	start, err := f.DataOffset()
	if err != nil || f.Method != methodAES || f.Flags&flagSecret == 0 {
		t.Fatalf("%+v, %v", f.FileHeader, err)
	}
	for _, wrong := range []string{"", "another password"} {
		var out bytes.Buffer
		err := Unpacker{Password: wrong, MaxBytes: 1 << 20}.Tar(t.Context(), &out, bytes.NewReader(data), int64(len(data)))
		if !errors.Is(err, errPassword) || out.Len() != 0 { // tar empties a file as soon as it sees its header
			t.Errorf("password %q: %d bytes, %v", wrong, out.Len(), err)
		}
	}
	for name, at := range map[string]int64{"content": saltSize + checkSize, "checksum": int64(f.CompressedSize64) - 1} {
		changed := bytes.Clone(data)
		changed[start+at] ^= 1
		if _, err := unpack(t, Unpacker{Password: password}, changed); !errors.Is(err, errDamaged) {
			t.Errorf("changed %s: %v", name, err)
		}
	}
	for _, size := range []int{0, 1, len(data) / 2, len(data) - 1} {
		if _, err := unpack(t, Unpacker{Password: password}, data[:size]); err == nil {
			t.Errorf("accepted the first %d bytes", size)
		}
	}
}

func TestEverySaltIsNew(t *testing.T) {
	data := pack(t, Packer{Password: password}, Folder{"app", tree{"a.zip": "same", "b.zip": "same"}.make(t)})
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var seen [][]byte
	for _, f := range z.File[1:] {
		raw, err := f.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		content, _ := io.ReadAll(raw)
		seen = append(seen, content[:saltSize], content[saltSize+checkSize:len(content)-macSize])
	}
	if bytes.Equal(seen[0], seen[2]) || bytes.Equal(seen[1], seen[3]) {
		t.Fatal("two files share a salt or a key stream")
	}
}

func TestHostileZips(t *testing.T) {
	type entry struct {
		name    string
		mode    fs.FileMode
		content string
	}
	for name, entries := range map[string][]entry{
		"parent":           {{"../x", 0o644, "x"}},
		"inner parent":     {{"app/../../x", 0o644, "x"}},
		"absolute":         {{"/etc/x", 0o644, "x"}},
		"not clean":        {{"app//x", 0o644, "x"}},
		"empty name":       {{"", 0o644, "x"}},
		"behind a link":    {{"app/l", 0o777 | fs.ModeSymlink, "/etc"}, {"app/l/x", 0o644, "x"}},
		"before its link":  {{"app/l/x", 0o644, "x"}, {"app/l", 0o777 | fs.ModeSymlink, "/etc"}},
		"deep behind link": {{"app/l", 0o777 | fs.ModeSymlink, "/etc"}, {"app/l/a/b/x", 0o644, "x"}},
		"twice":            {{"app/x", 0o777 | fs.ModeSymlink, "/etc/x"}, {"app/x", 0o644, "x"}},
		"empty link":       {{"app/l", 0o777 | fs.ModeSymlink, ""}},
		"long link":        {{"app/l", 0o777 | fs.ModeSymlink, strings.Repeat("a", maxLink+1)}},
		"device":           {{"app/d", 0o644 | fs.ModeDevice, ""}},
		"pipe":             {{"app/p", 0o644 | fs.ModeNamedPipe, ""}},
		"too large":        {{"app/a", 0o644, strings.Repeat("a", 60_000)}, {"app/b", 0o644, strings.Repeat("a", 60_000)}},
	} {
		var out bytes.Buffer
		z := zip.NewWriter(&out)
		for _, e := range entries {
			h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
			h.SetMode(e.mode)
			w, err := z.CreateHeader(h)
			if err == nil {
				_, err = io.WriteString(w, e.content)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if got, err := unpack(t, Unpacker{MaxBytes: 100_000}, out.Bytes()); err == nil || len(got) != 0 {
			t.Errorf("%s: accepted as %v", name, got)
		}
	}
}

// A small entry that claims less than it holds must not write more than it claims.
func TestClaimedSizeIsBinding(t *testing.T) {
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	var packed bytes.Buffer
	inner := zip.NewWriter(&packed)
	w, _ := inner.Create("x")
	_, _ = w.Write(make([]byte, 1<<20))
	_ = inner.Close()
	real, err := zip.NewReader(bytes.NewReader(packed.Bytes()), int64(packed.Len()))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := real.File[0].OpenRaw()
	h := &zip.FileHeader{Name: "app/x", Method: zip.Deflate, CRC32: real.File[0].CRC32, CompressedSize64: real.File[0].CompressedSize64, UncompressedSize64: 10}
	h.SetMode(0o640)
	to, err := z.CreateRaw(h)
	if err == nil {
		_, err = io.Copy(to, raw)
	}
	if err = errors.Join(err, z.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := unpack(t, Unpacker{MaxBytes: 100_000}, out.Bytes()); !errors.Is(err, errDamaged) {
		t.Fatal(err)
	}
}

// entries returns the raw parts of a ZIP, to put them together in another way.
func entries(t *testing.T, data []byte) []*zip.File {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return z.File
}

func TestEncryptedEntriesTellNoChecksum(t *testing.T) {
	data := pack(t, Packer{Password: password}, Folder{"app", tree{"pin": "1234", "big": strings.Repeat("a", 100_000), "ä": "x", "l": "-> /etc/shadow"}.make(t)})
	for _, f := range entries(t, data)[1:] {
		_, version, err := innerMethod(f.Extra)
		if err != nil || version != withoutCRC || f.CRC32 != 0 || f.Modified.IsZero() || f.CompressedSize64 == 0 || (f.Flags&flagUTF8 != 0) != (f.Name == "app/ä") {
			t.Errorf("%+v, %v", f.FileHeader, err)
		}
	}
	if bytes.Contains(data, binary.LittleEndian.AppendUint32(nil, crc32.ChecksumIEEE([]byte("1234")))) {
		t.Error("the CRC of a short file is in the ZIP")
	}
}

// The first ZIP files of the panel had the CRC, as those of WinZip have for larger files.
func TestOlderEncryptionStillOpens(t *testing.T) {
	data := pack(t, Packer{Password: password}, Folder{"app", tree{"a": "some text"}.make(t)})
	for name, sum := range map[string]uint32{"right": crc32.ChecksumIEEE([]byte("some text")), "wrong": 7} {
		var out bytes.Buffer
		z := zip.NewWriter(&out)
		header := entries(t, data)[1].FileHeader
		header.CRC32 = sum
		header.Extra = bytes.Replace(header.Extra, []byte{withoutCRC, 0, 'A', 'E'}, []byte{withCRC, 0, 'A', 'E'}, 1)
		if err := copyRaw(z, &header, entries(t, data)[1]); err != nil {
			t.Fatal(err)
		}
		got, err := unpack(t, Unpacker{Password: password}, out.Bytes())
		if ok := err == nil && got["app/a"] == "some text"; ok != (name == "right") {
			t.Errorf("%s CRC: %v, %v", name, got, err)
		}
	}
}

func copyRaw(z *zip.Writer, header *zip.FileHeader, from *zip.File) error {
	raw, err := from.OpenRaw()
	if err != nil {
		return err
	}
	w, err := z.CreateRaw(header)
	if err == nil {
		_, err = io.Copy(w, raw)
	}
	return errors.Join(err, z.Close())
}

func TestPlainEntryInAnEncryptedZip(t *testing.T) {
	for name, content := range map[string]string{"file": "<?php evil();", "link": "-> /etc/shadow", "empty": ""} {
		data := pack(t, Packer{}, Folder{"app", tree{"x": content}.make(t)})
		if got, err := unpack(t, Unpacker{Password: password}, data); err == nil || got != nil {
			t.Errorf("%s: accepted as %v", name, got)
		}
	}
	data := pack(t, Packer{}, Folder{"app", tree{}.make(t)})
	if _, err := unpack(t, Unpacker{Password: password}, data); err != nil {
		t.Errorf("a folder has nothing to encrypt: %v", err)
	}
}

func TestExcludedPaths(t *testing.T) {
	p := &packing{Packer: Packer{Exclude: []string{"app/**/node_modules/.cache", "app/.restore-*"}}}
	for name, want := range map[string]bool{
		"app/node_modules/.cache": true, "app/a/b/node_modules/.cache": true, "app/node_modules": false, "node_modules/.cache": false,
		"app/.restore-12345678": true, "app/a/.restore-12345678": false, "app": false,
	} {
		if got := p.excluded(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func BenchmarkPack(b *testing.B) {
	data := make([]byte, 64<<20)
	_, _ = rand.Read(data)
	dir := b.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.zip"), data, 0o600); err != nil {
		b.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer root.Close()
	for _, secret := range []string{"", password} {
		b.Run(fmt.Sprintf("encrypted=%v", secret != ""), func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				if _, err := (Packer{Password: secret, Note: b.Logf}).Pack(b.Context(), io.Discard, Folder{"app", root}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
