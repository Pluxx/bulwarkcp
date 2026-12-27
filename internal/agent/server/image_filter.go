package server

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/lazyre"
)

// An image from a build is the work of a stranger. Docker would unpack 20 KB to 800 MB, and takes names from the archive, so one could
// replace the image of the database. filterImage lets through exactly what a build of ours makes: one image with the expected name, whose
// layers are not compressed and stay inside the limits.

const (
	maxImageJSON    = 4 << 20
	maxImageEntries = 1000
	maxImageFiles   = 200_000
	maxLayerPadding = 1 << 20
)

var blobName = lazyre.New(`\Ablobs/sha256/[0-9a-f]{64}\z`)

type imageFilter struct {
	name   string // such as bulwarkcp/shop:r3
	bytes  int64  // what the blobs may still take, all of their bytes: long names cost Docker room, too
	files  int
	limits struct {
		bytes int64
		files int
	}
	seen   map[string]bool
	json   map[string][]byte // blobs that are nothing but JSON, by digest
	layers map[string]layerSize
	top    string // digest of the manifest in index.json
	docker *dockerManifest
}

type layerSize struct {
	bytes int64
	files int
}

// dockerManifest is the older of the two descriptions. Docker reads either, so both must say the same.
type dockerManifest struct {
	Config   string
	RepoTags []string
	Layers   []string
}

func newImageFilter(name string, maxBytes int64, maxFiles int) *imageFilter {
	f := &imageFilter{name: name, bytes: maxBytes, files: maxFiles, seen: map[string]bool{}, json: map[string][]byte{}, layers: map[string]layerSize{}}
	f.limits.bytes, f.limits.files = maxBytes, maxFiles
	return f
}

// filterImage returns errImageCut if the archive ends too early, as it does after a failed build.
func filterImage(in io.Reader, out io.Writer, name string, maxBytes int64) error {
	return newImageFilter(name, maxBytes, maxImageFiles).run(in, out)
}

func (f *imageFilter) run(in io.Reader, out io.Writer) error {
	end := &tarEnd{Reader: in}
	r, w := tar.NewReader(end), tar.NewWriter(out)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return cutImage(err)
		}
		if err := f.entry(h, r, w); err != nil {
			return cutImage(err)
		}
	}
	if _, err := io.CopyN(io.Discard, end, maxLayerPadding); err == nil {
		return refusedImage("data after its end")
	} else if !errors.Is(err, io.EOF) {
		return err
	}
	if !end.complete() || f.top == "" || f.docker == nil {
		return errImageCut
	}
	// The layers come before what names them. Docker keeps nothing of an archive without its end, which is still missing here.
	if err := f.roles(); err != nil {
		return err
	}
	return w.Close()
}

var errImageCut = errors.New("the build ended before its image was complete")

func cutImage(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return errImageCut
	}
	return err
}

func refusedImage(format string, args ...any) error {
	return proto.Errorf("invalid", "the image was refused: %s", fmt.Sprintf(format, args...))
}

func errImageLarge() error {
	return refusedImage("it is larger than allowed")
}

func errImageDamaged() error { return refusedImage("a layer is compressed or damaged") }

func (f *imageFilter) entry(h *tar.Header, r io.Reader, w *tar.Writer) error {
	if h.Typeflag == tar.TypeDir && (h.Name == "blobs/" || h.Name == "blobs/sha256/") {
		return nil
	}
	if h.Typeflag != tar.TypeReg || f.seen[h.Name] || len(f.seen) >= maxImageEntries || isSparse(h) {
		return refusedImage("unexpected entry %q", h.Name)
	}
	f.seen[h.Name] = true
	head := &tar.Header{Typeflag: tar.TypeReg, Name: h.Name, Size: h.Size, Mode: 0o644}
	if blobName.MatchString(h.Name) {
		if err := w.WriteHeader(head); err != nil {
			return err
		}
		return f.blob(h, r, w)
	}
	check := map[string]func([]byte) error{"oci-layout": nil, "index.json": f.index, "manifest.json": f.manifest}
	fn, known := check[h.Name]
	if !known || h.Size > maxImageJSON {
		return refusedImage("unexpected entry %q", h.Name)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if fn != nil {
		if err := fn(data); err != nil {
			return err
		}
	}
	if err := w.WriteHeader(head); err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func isSparse(h *tar.Header) bool {
	for name := range h.PAXRecords {
		if strings.HasPrefix(name, "GNU.sparse.") {
			return true
		}
	}
	return h.Typeflag == tar.TypeGNUSparse
}

func (f *imageFilter) blob(h *tar.Header, r io.Reader, w io.Writer) error {
	if f.bytes -= h.Size; f.bytes < 0 {
		return errImageLarge()
	}
	sum := sha256.New()
	sumHex := strings.TrimPrefix(h.Name, "blobs/sha256/")
	err := f.content(io.TeeReader(r, io.MultiWriter(w, sum)), "sha256:"+sumHex, h.Size)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		if _, cut := io.Copy(io.Discard, r); cut == nil { // the layer itself ends too early, not the archive around it
			return errImageDamaged()
		}
	}
	if err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != sumHex {
		return refusedImage("a part has another content than its name says")
	}
	return nil
}

// content sorts a blob by what it is. roles compares that later with what the image uses it for.
func (f *imageFilter) content(r io.Reader, id string, size int64) error {
	b := bufio.NewReader(r)
	if start, _ := b.Peek(1); len(start) == 1 && start[0] == '{' && size <= maxImageJSON {
		data, err := io.ReadAll(b)
		if err != nil {
			return err
		}
		if json.Valid(data) {
			return f.keepJSON(id, data)
		}
		b = bufio.NewReader(bytes.NewReader(data)) // the first name in a layer can start like this, too
	}
	return f.layer(b, id, size)
}

func (f *imageFilter) keepJSON(id string, data []byte) error {
	total := len(data)
	for _, other := range f.json {
		total += len(other)
	}
	if total > maxImageJSON {
		return refusedImage("its descriptions are too long")
	}
	f.json[id] = data
	return nil
}

// packedStarts are the first bytes by which Docker takes a blob for a compressed one, whatever its type says. What is a layer for this
// filter would be another one there.
var packedStarts = []string{"\x1f\x8b", "BZh", "\xfd7zXZ\x00", "\x28\xb5\x2f\xfd", "\x04\x22\x4d\x18"}

func isPacked(start []byte) bool {
	if len(start) >= 4 && start[0]&0xf0 == 0x50 && string(start[1:4]) == "\x2a\x4d\x18" { // zstd skips such a frame
		return true
	}
	return slices.ContainsFunc(packedStarts, func(magic string) bool { return bytes.HasPrefix(start, []byte(magic)) })
}

func (f *imageFilter) layer(b *bufio.Reader, id string, size int64) error {
	if start, _ := b.Peek(8); isPacked(start) {
		return errImageDamaged()
	}
	before := f.files
	layer := tar.NewReader(b)
	for {
		h, err := layer.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, tar.ErrHeader) {
			return errImageDamaged()
		}
		if err != nil {
			return err
		}
		if isSparse(h) {
			return refusedImage("a layer has a file with holes")
		}
		if f.files--; f.files < 0 {
			return errManyFiles()
		}
	}
	f.layers[id] = layerSize{bytes: size, files: before - f.files}
	_, err := io.CopyN(io.Discard, b, maxLayerPadding)
	if err == nil {
		return refusedImage("data after the end of a layer")
	}
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func errManyFiles() error { return refusedImage("it has more than %d files", maxImageFiles) }

func (f *imageFilter) index(data []byte) error {
	var index struct {
		Manifests []struct {
			MediaType   string
			Digest      string
			Annotations map[string]string
		}
	}
	if err := json.Unmarshal(data, &index); err != nil {
		return refusedImage("its index can't be read")
	}
	if len(index.Manifests) != 1 {
		return refusedImage("%d images instead of one", len(index.Manifests))
	}
	if got := index.Manifests[0].Annotations["io.containerd.image.name"]; got != "docker.io/"+f.name {
		return refusedImage("it calls itself %q", got)
	}
	if !slices.Contains(imageTypes, index.Manifests[0].MediaType) { // a list of images would lead on to others
		return refusedImage("it is not described as an image")
	}
	f.top = index.Manifests[0].Digest
	return nil
}

func (f *imageFilter) manifest(data []byte) error {
	var list []dockerManifest
	if err := json.Unmarshal(data, &list); err != nil {
		return refusedImage("its manifest can't be read")
	}
	if len(list) != 1 || len(list[0].RepoTags) != 1 || list[0].RepoTags[0] != f.name {
		return refusedImage("it has other names than expected")
	}
	f.docker = &list[0]
	return nil
}

var imageTypes = []string{"application/vnd.oci.image.manifest.v1+json", "application/vnd.docker.distribution.manifest.v2+json"}

// plainLayers are the types without compression.
var plainLayers = []string{"application/vnd.oci.image.layer.v1.tar", "application/vnd.docker.image.rootfs.diff.tar"}

// roles checks that every blob is what the image uses it for, and counts a layer as often as it is used.
func (f *imageFilter) roles() error {
	var m struct {
		Config struct{ Digest string }
		Layers []struct{ MediaType, Digest string }
	}
	if json.Unmarshal(f.json[f.top], &m) != nil || f.json[m.Config.Digest] == nil || m.Config.Digest == f.top {
		return refusedImage("it is not described as an image")
	}
	want := dockerManifest{Config: blobPath(m.Config.Digest)}
	var total layerSize
	used := map[string]bool{f.top: true, m.Config.Digest: true}
	for _, l := range m.Layers {
		size, ok := f.layers[l.Digest]
		if !ok || !slices.Contains(plainLayers, l.MediaType) {
			return refusedImage("it uses something as a layer that is none")
		}
		want.Layers = append(want.Layers, blobPath(l.Digest))
		used[l.Digest] = true
		total.bytes += size.bytes
		total.files += size.files
		if total.bytes > f.limits.bytes {
			return errImageLarge()
		}
		if total.files > f.limits.files {
			return errManyFiles()
		}
	}
	if len(used) != len(f.json)+len(f.layers) {
		return refusedImage("it has parts that it doesn't use")
	}
	if f.docker.Config != want.Config || !slices.Equal(f.docker.Layers, want.Layers) {
		return refusedImage("its two descriptions differ")
	}
	return nil
}

func blobPath(id string) string { return "blobs/sha256/" + strings.TrimPrefix(id, "sha256:") }
