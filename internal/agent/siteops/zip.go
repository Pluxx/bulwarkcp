package siteops

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

// zipLimits stop archives that unpack to far more than they are.
type zipLimits struct {
	entries  int
	bytes    int64
	ratio    int64 // unpacked size per byte of the zip, once freeSize is passed
	freeSize int64
}

var extractLimits = zipLimits{entries: 100_000, bytes: 10 << 30, ratio: 100, freeSize: 100 << 20}

func Archive(ctx context.Context, root *os.Root, in ops.FileArchiveIn) (out ops.FileArchiveOut, err error) {
	if len(in.Names) > 0 {
		return out, archiveSelection(ctx, root, in.Path, in.Names)
	}
	name, err := resolveEntry(root, in.Path)
	if err != nil {
		return out, err
	}
	st, err := root.Lstat(name)
	if err != nil {
		return out, err
	}
	if !st.IsDir() && !st.Mode().IsRegular() {
		return out, proto.Errorf("invalid", "%s is not a file or folder", in.Path)
	}
	return out, writeArchive(ctx, root, path.Dir(name), []string{name}, name)
}

// archiveSelection packs several entries of a folder into files.zip inside it.
func archiveSelection(ctx context.Context, root *os.Root, folder string, names []string) error {
	dir, err := resolve(root, folder)
	if err != nil {
		return err
	}
	entries := make([]string, len(names))
	for i, name := range names {
		entries[i] = path.Join(dir, name)
	}
	return writeArchive(ctx, root, dir, entries, path.Join(dir, "files"))
}

// writeArchive writes a zip of the entries, with their paths below parent, and names it base.zip or the next free name.
func writeArchive(ctx context.Context, root *os.Root, parent string, names []string, base string) error {
	tmp := path.Join(parent, ".bcp-archive-"+rand.Text()[:12])
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }() // no effect after the rename
	defer f.Close()
	skipped, err := pack(ctx, root, parent, names, f)
	if err = errors.Join(err, f.Chmod(fileMode), f.Close()); err != nil {
		return err
	}
	if skipped > 0 {
		note("Left out %d links and special files.", skipped)
	}
	_, err = firstFree(base, ".zip", func(free string) error { return renameNew(root, tmp, free) })
	return err
}

func pack(ctx context.Context, root *os.Root, parent string, names []string, w io.Writer) (skipped int, err error) {
	z := zip.NewWriter(w)
	entries := 0
	add := func(name string, st fs.FileInfo) error {
		if entries++; entries > extractLimits.entries { // could not be unpacked here again, and the list is kept in memory
			return proto.Errorf("invalid", "more than %d files and folders; pack parts of it", extractLimits.entries)
		}
		inZip := name
		if parent != "." {
			inZip = strings.TrimPrefix(name, parent+"/")
		}
		return packEntry(ctx, root, z, name, inZip, st)
	}
	visit := func(name string, e fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // deleted meanwhile
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if !e.IsDir() && !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".bcp-") {
			skipped++
			return nil
		}
		st, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		return add(name, st)
	}
	packTree := func(name string) error {
		st, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if !st.IsDir() && !st.Mode().IsRegular() {
			skipped++
			return nil
		}
		if err := add(name, st); err != nil || !st.IsDir() {
			return err
		}
		return walk(ctx, root, name, visit)
	}
	for _, name := range names {
		if err := packTree(name); err != nil {
			return 0, errors.Join(err, z.Close())
		}
	}
	if entries == 0 {
		return skipped, errors.Join(proto.Errorf("invalid", "nothing to pack: only links and special files were chosen"), z.Close())
	}
	return skipped, z.Close()
}

func packEntry(ctx context.Context, root *os.Root, z *zip.Writer, name, inZip string, st fs.FileInfo) error {
	header := &zip.FileHeader{Name: inZip, Modified: st.ModTime(), Method: zip.Deflate}
	header.SetMode(st.Mode() & (fs.ModePerm | fs.ModeDir))
	if st.IsDir() {
		header.Name += "/"
		header.Method = zip.Store
		_, err := z.CreateHeader(header)
		return err
	}
	f, _, err := openFile(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // deleted while packing
	}
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := z.CreateHeader(header)
	if err == nil {
		_, err = io.Copy(w, ctxReader{ctx, f})
	}
	return err
}

// firstFree tries name+ext, name-1+ext, name-2+ext and so on until create finds one that does not exist.
func firstFree(name, ext string, create func(string) error) (string, error) {
	for i := range 1000 {
		free := name + ext
		if i > 0 {
			free = fmt.Sprintf("%s-%d%s", name, i, ext)
		}
		err := create(free)
		var coded *proto.Error
		if errors.Is(err, fs.ErrExist) || errors.As(err, &coded) && coded.Code == "conflict" {
			continue
		}
		return free, err
	}
	return "", proto.Errorf("conflict", "%s%s exists already", name, ext)
}

func Extract(ctx context.Context, root *os.Root, in ops.FileExtractIn) (ops.FileExtractOut, error) {
	return ops.FileExtractOut{}, extract(ctx, root, in.Path, extractLimits)
}

func extract(ctx context.Context, root *os.Root, name string, limits zipLimits) error {
	name, err := resolve(root, name)
	if err != nil {
		return err
	}
	f, st, err := openFile(root, name)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return proto.Errorf("invalid", "not a zip file that can be read: %v", err)
	}
	limits.bytes = min(limits.bytes, max(limits.freeSize, st.Size()*limits.ratio))
	if err := checkEntries(z.File, limits); err != nil {
		return err
	}
	base := strings.TrimSuffix(name, path.Ext(name))
	if strings.Trim(path.Base(base), ".") == "" || base == name { // ".zip", or no extension
		base = name + "-files"
	}
	folder, err := firstFree(base, "", func(free string) error { return root.Mkdir(free, dirMode) })
	if err != nil {
		return err
	}
	into, err := root.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer into.Close()
	if err := unpack(ctx, into, z.File, limits); err != nil {
		return errors.Join(err, root.RemoveAll(folder))
	}
	return nil
}

// checkEntries refuses the whole archive before anything is written.
func checkEntries(files []*zip.File, limits zipLimits) error {
	if len(files) > limits.entries {
		return proto.Errorf("invalid", "the archive has more than %d entries", limits.entries)
	}
	var total uint64
	for _, f := range files {
		name := strings.TrimSuffix(f.Name, "/")
		if !filepath.IsLocal(name) || path.Clean(name) != name || strings.ContainsAny(name, "\\\x00") || len(name) > 1024 {
			return proto.Errorf("invalid", "the archive has an entry with a refused path: %q", f.Name)
		}
		if mode := f.Mode(); !mode.IsRegular() && !mode.IsDir() {
			return proto.Errorf("invalid", "the archive has a link or special file: %q", f.Name)
		}
		if f.Flags&1 != 0 {
			return proto.Errorf("invalid", "archives with a password are not supported")
		}
		if total += f.UncompressedSize64; f.UncompressedSize64 > uint64(limits.bytes) || total > uint64(limits.bytes) {
			return tooLarge(limits)
		}
	}
	return nil
}

func tooLarge(limits zipLimits) error {
	return proto.Errorf("invalid", "the archive unpacks to more than %d MB, which is too much for its size", limits.bytes>>20)
}

// unpack counts what it writes: the sizes in the archive are only claims.
func unpack(ctx context.Context, into *os.Root, files []*zip.File, limits zipLimits) error {
	folders := map[string]bool{".": true}
	left, room := limits.bytes, limits.entries
	mkdir := func(dir string) error {
		for d := dir; !folders[d]; d = path.Dir(d) {
			folders[d] = true
			room--
		}
		if room < 0 {
			return proto.Errorf("invalid", "the archive has more than %d entries", limits.entries)
		}
		return into.MkdirAll(dir, dirMode)
	}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.Mode().IsDir() {
			if err := mkdir(strings.TrimSuffix(f.Name, "/")); err != nil {
				return err
			}
			continue
		}
		room--
		if err := mkdir(path.Dir(f.Name)); err != nil {
			return err
		}
		n, err := unpackFile(ctx, into, f, left)
		if err != nil {
			return fmt.Errorf("unpack %s: %w", f.Name, err)
		}
		if left -= n; left < 0 {
			return tooLarge(limits)
		}
	}
	return nil
}

func unpackFile(ctx context.Context, into *os.Root, f *zip.File, left int64) (int64, error) {
	r, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer r.Close()
	mode := fs.FileMode(fileMode)
	if f.Mode()&0o111 != 0 {
		mode = 0o755
	}
	w, err := into.OpenFile(f.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(w, io.LimitReader(ctxReader{ctx, r}, left+1))
	err = errors.Join(err, w.Close())
	if err == nil && !f.Modified.IsZero() {
		_ = into.Chtimes(f.Name, f.Modified, f.Modified)
	}
	return n, err
}
