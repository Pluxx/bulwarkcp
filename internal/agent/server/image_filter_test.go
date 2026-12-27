package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

type tarFile struct {
	tar.Header
	data []byte
}

func entry(name, data string) tarFile { return tarFile{tar.Header{Name: name}, []byte(data)} }

func packed(t *testing.T, files ...tarFile) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, f := range files {
		h := f.Header
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		h.Mode, h.Size = 0o644, int64(len(f.data))
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func blob(data []byte) tarFile {
	sum := sha256.Sum256(data)
	return entry("blobs/sha256/"+hex.EncodeToString(sum[:]), string(data))
}

// resum writes the checksum of a header that a test has changed.
func resum(data []byte) []byte {
	copy(data[148:], "        ")
	sum := 0
	for _, b := range data[:512] {
		sum += int(b)
	}
	copy(data[148:], fmt.Sprintf("%06o\x00 ", sum))
	return data
}

// withHole has one entry that claims 8 GB, as "tar --sparse" writes it.
func withHole(t *testing.T, name string) []byte {
	data := packed(t, tarFile{Header: tar.Header{Name: name, Format: tar.FormatGNU}})
	data[156] = tar.TypeGNUSparse
	copy(data[483:], "77777777777\x00")
	return resum(data)
}

// withPAX has one entry with a record that archive/tar doesn't write.
func withPAX(t *testing.T, key, value string) []byte {
	record := " " + key + "=" + value + "\n"
	record = fmt.Sprint(len(record)+2) + record
	pax := packed(t, tarFile{Header: tar.Header{Name: "pax"}, data: []byte(record)})
	pax[156] = tar.TypeXHeader
	return append(resum(pax)[:1024], packed(t, entry("x", ""))...)
}

// startingWith is a layer for archive/tar, and a compressed one for whoever looks at its first bytes.
func startingWith(t *testing.T, magic string) []byte {
	data := packed(t, entry("0123456789", "program"))
	copy(data, magic)
	return resum(data)
}

const testImage = "bulwarkcp/shop:r3"

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// testArchive is an image as BuildKit writes it, unless a test changes a part of it.
type testArchive struct {
	layers    [][]byte // the blobs
	uses      [][]byte // what the manifest names as layers; nil: all blobs
	mediaType string
	index     string // instead of the right one, like the next
	manifest  string
	more      []tarFile
}

func (a testArchive) pack(t *testing.T) []byte {
	t.Helper()
	config := []byte(`{"config":{}}`)
	if a.uses == nil {
		a.uses = a.layers
	}
	if a.mediaType == "" {
		a.mediaType = plainLayers[0]
	}
	type descriptor struct {
		MediaType string `json:"mediaType,omitempty"`
		Digest    string `json:"digest"`
	}
	list, paths := []descriptor{}, []string{}
	for _, l := range a.uses {
		list, paths = append(list, descriptor{a.mediaType, digestOf(l)}), append(paths, blobPath(digestOf(l)))
	}
	text := func(v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	manifest := []byte(text(map[string]any{"config": descriptor{Digest: digestOf(config)}, "layers": list}))
	if a.index == "" {
		a.index = text(map[string]any{"manifests": []any{map[string]any{"mediaType": imageTypes[0], "digest": digestOf(manifest), "annotations": map[string]string{"io.containerd.image.name": "docker.io/" + testImage}}}})
	}
	if a.manifest == "" {
		a.manifest = text([]any{map[string]any{"Config": blobPath(digestOf(config)), "RepoTags": []string{testImage}, "Layers": paths}})
	}
	files := []tarFile{{Header: tar.Header{Name: "blobs/", Typeflag: tar.TypeDir}}, {Header: tar.Header{Name: "blobs/sha256/", Typeflag: tar.TypeDir}}}
	for _, l := range a.layers {
		files = append(files, blob(l))
	}
	files = append(files, blob(config), blob(manifest), entry("index.json", a.index), entry("manifest.json", a.manifest), entry("oci-layout", "{}"))
	return packed(t, append(files, a.more...)...)
}

func TestFilterImage(t *testing.T) {
	const limit = 8 << 10
	image := func(layers ...[]byte) []byte { return testArchive{layers: layers}.pack(t) }
	small := packed(t, entry("app", "program"), tarFile{Header: tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../../etc/passwd"}})
	other := packed(t, entry("b", "x"))
	sized := func(name string, n int) []byte { return packed(t, entry(name, strings.Repeat("x", n))) }
	var zipped bytes.Buffer
	z := gzip.NewWriter(&zipped)
	_, _ = z.Write(small)
	_ = z.Close()
	wrong := blob(small)
	wrong.data = other
	good := image(small)
	named := func(name string) string {
		return `{"manifests":[{"mediaType":"` + imageTypes[1] + `","digest":"sha256:x","annotations":{"io.containerd.image.name":"` + name + `"}}]}`
	}
	hole := withHole(t, "x")
	bracedHole := withHole(t, "{x")
	paxHole := withPAX(t, "GNU.sparse.name", "x")

	for name, c := range map[string]struct {
		archive []byte
		want    string // "": accepted
	}{
		"good":                   {good, ""},
		"without layers":         {image(), ""},
		"two layers":             {image(small, other), ""},
		"name like JSON":         {image(packed(t, entry("{x", "y"))), ""},
		"at the limit":           {image(sized("a", 4<<10)), ""},
		"too large":              {image(sized("a", 9<<10)), "larger than allowed"},
		"large in total":         {image(sized("a", 4<<10), sized("b", 4<<10)), "larger than allowed"},
		"a layer used often":     {testArchive{layers: [][]byte{sized("a", 3<<10)}, uses: [][]byte{sized("a", 3<<10), sized("a", 3<<10)}}.pack(t), "larger than allowed"},
		"large names":            {image(packed(t, tarFile{Header: tar.Header{Name: strings.Repeat("n", 9<<10)}})), "larger than allowed"},
		"compressed":             {image(zipped.Bytes()), "compressed or damaged"},
		"zstd":                   {image(startingWith(t, "\x28\xb5\x2f\xfd")), "compressed or damaged"},
		"zstd, skippable frame":  {image(startingWith(t, "\x5a\x2a\x4d\x18")), "compressed or damaged"},
		"gzip for Docker":        {image(startingWith(t, "\x1f\x8b\x08")), "compressed or damaged"},
		"bzip2 for Docker":       {image(startingWith(t, "BZh9")), "compressed or damaged"},
		"xz for Docker":          {image(startingWith(t, "\xfd7zXZ\x00")), "compressed or damaged"},
		"half a layer":           {image(small[:515]), "compressed or damaged"},
		"with holes":             {image(hole), "holes"},
		"with holes, like JSON":  {image(bracedHole), "holes"},
		"with holes in PAX":      {image(paxHole), "holes"},
		"after a layer":          {image(append(bytes.Clone(small), make([]byte, maxLayerPadding+1)...)), "larger than allowed"},
		"after the archive":      {append(bytes.Clone(good), make([]byte, maxLayerPadding+1)...), "after its end"},
		"JSON as a layer":        {image([]byte(`{"a":1}`)), "as a layer"},
		"layer of another type":  {testArchive{layers: [][]byte{small}, mediaType: plainLayers[0] + "+gzip"}.pack(t), "as a layer"},
		"layer that is missing":  {testArchive{layers: [][]byte{small}, uses: [][]byte{small, other}}.pack(t), "as a layer"},
		"layer that is not used": {testArchive{layers: [][]byte{small, other}, uses: [][]byte{small}}.pack(t), "doesn't use"},
		"no such manifest":       {testArchive{layers: [][]byte{small}, index: named("docker.io/" + testImage)}.pack(t), "not described as an image"},
		"list of images":         {testArchive{index: strings.Replace(named("docker.io/"+testImage), imageTypes[1], "application/vnd.oci.image.index.v1+json", 1)}.pack(t), "not described as an image"},
		"two descriptions":       {testArchive{layers: [][]byte{small}, manifest: `[{"RepoTags":["` + testImage + `"],"Config":"x","Layers":[]}]`}.pack(t), "descriptions differ"},
		"wrong digest":           {packed(t, wrong), "another content"},
		"extra file":             {testArchive{more: []tarFile{entry("repositories", "{}")}}.pack(t), "unexpected entry"},
		"path out":               {packed(t, entry("../../etc/cron.d/x", "")), "unexpected entry"},
		"path in a blob":         {packed(t, entry("blobs/sha256/../../x", "")), "unexpected entry"},
		"symlink":                {packed(t, tarFile{Header: tar.Header{Name: "index.json", Typeflag: tar.TypeSymlink, Linkname: "/etc/shadow"}}), "unexpected entry"},
		"second index":           {testArchive{more: []tarFile{entry("index.json", "{}")}}.pack(t), "unexpected entry"},
		"foreign name":           {testArchive{index: named("docker.io/library/postgres:18-alpine")}.pack(t), "calls itself"},
		"foreign tag":            {testArchive{manifest: `[{"RepoTags":["postgres:18-alpine"]}]`}.pack(t), "other names"},
		"second tag":             {testArchive{manifest: `[{"RepoTags":["` + testImage + `","postgres:18-alpine"]}]`}.pack(t), "other names"},
		"two images":             {testArchive{index: `{"manifests":[{},{}]}`}.pack(t), "2 images"},
		"two in manifest":        {testArchive{manifest: `[{"RepoTags":["` + testImage + `"]},{}]`}.pack(t), "other names"},
		"no JSON":                {testArchive{index: "x"}.pack(t), "can't be read"},
		"nothing":                {nil, errImageCut.Error()},
		"cut in a layer":         {good[:1700], errImageCut.Error()},
		"without its end":        {good[:len(good)-1024], errImageCut.Error()},
		"without an index":       {packed(t, blob(small)), errImageCut.Error()},
	} {
		err := filterImage(bytes.NewReader(c.archive), io.Discard, testImage, limit)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
		if errors.Is(err, errImageCut) != (c.want == errImageCut.Error()) {
			t.Errorf("%s: a cut archive is not told from a refused one: %v", name, err)
		}
	}

	var out bytes.Buffer
	if err := filterImage(bytes.NewReader(good), &out, testImage, limit); err != nil {
		t.Fatal(err)
	}
	if err := filterImage(&out, io.Discard, testImage, limit); err != nil {
		t.Errorf("what the filter writes is not an image: %v", err)
	}
	padded := image(append(bytes.Clone(small), make([]byte, maxLayerPadding+1)...))
	if err := filterImage(bytes.NewReader(padded), io.Discard, testImage, 8<<20); err == nil || !strings.Contains(err.Error(), "after the end of a layer") {
		t.Errorf("data after a layer: %v", err)
	}
}

func TestFilterImageCountsFiles(t *testing.T) {
	layer := packed(t, entry("a", ""), entry("b", ""))
	count := func(maxFiles int, archive []byte) error {
		f := newImageFilter(testImage, 1<<20, maxFiles)
		return f.run(bytes.NewReader(archive), io.Discard)
	}
	once := testArchive{layers: [][]byte{layer}}.pack(t)
	twice := testArchive{layers: [][]byte{layer}, uses: [][]byte{layer, layer}}.pack(t)
	if err := errors.Join(count(2, once), count(4, twice)); err != nil {
		t.Error(err)
	}
	for name, err := range map[string]error{"one layer": count(1, once), "a layer used twice": count(3, twice)} {
		if err == nil || !strings.Contains(err.Error(), "files") {
			t.Errorf("%s: %v", name, err)
		}
	}
	many := make([]tarFile, maxImageEntries+1)
	for i := range many {
		many[i] = blob(fmt.Appendf(nil, `{"n":%d}`, i))
	}
	if err := filterImage(bytes.NewReader(packed(t, many...)), io.Discard, testImage, 1<<20); err == nil || !strings.Contains(err.Error(), "unexpected entry") {
		t.Errorf("many parts: %v", err)
	}
}
