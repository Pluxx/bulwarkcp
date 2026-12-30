package sitezip

import (
	"archive/tar"
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
)

// Unpacker turns a ZIP into a tar stream. The caller has compared the file with its checksum already; the limits here are for the
// day that this fails.
type Unpacker struct {
	Password string
	Folder   string // only what is below it, relative to it; empty: everything
	MaxBytes int64  // of the stream
}

const (
	maxEntries = 5_000_000
	maxLink    = 4096
	aroundFile = 2 << 10 // what an entry takes in a tar stream besides its content
)

// Tar checks the names and sizes of all entries and the password before it writes the first one: what reads the stream replaces files.
func (u Unpacker) Tar(ctx context.Context, w io.Writer, in io.ReaderAt, size int64) error {
	z, err := zip.NewReader(in, size)
	if err != nil {
		return errors.Join(errDamaged, err)
	}
	if err := errors.Join(u.check(z.File), u.tryPassword(z.File)); err != nil {
		return err
	}
	out := tar.NewWriter(w)
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, ok := u.below(f.Name)
		if !ok {
			continue
		}
		if err := u.entry(ctx, out, f, name); err != nil {
			return fmt.Errorf("unpack %q: %w", f.Name, err)
		}
	}
	return out.Close()
}

// below returns the name relative to the wanted folder.
func (u Unpacker) below(name string) (string, bool) {
	name = strings.TrimSuffix(name, "/")
	if u.Folder == "" {
		return name, true
	}
	return strings.CutPrefix(name, u.Folder+"/")
}

// tryPassword opens the first encrypted entry; all of a ZIP have the same password.
func (u Unpacker) tryPassword(files []*zip.File) error {
	for _, f := range files {
		if f.Method == methodAES {
			_, _, err := openEntry(f, u.Password)
			return err
		}
	}
	return nil
}

func (u Unpacker) check(files []*zip.File) error {
	if len(files) > maxEntries {
		return fmt.Errorf("the ZIP has more than %d entries", maxEntries)
	}
	var total uint64
	limit := uint64(max(u.MaxBytes, 0))
	links, seen := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		if f.Mode()&fs.ModeSymlink != 0 {
			links[strings.TrimSuffix(f.Name, "/")] = true
		}
	}
	for _, f := range files {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "." || !filepath.IsLocal(name) || path.Clean(name) != name || strings.Contains(name, "\x00") || seen[name] {
			return fmt.Errorf("the ZIP has an entry with a refused path: %q", f.Name)
		}
		seen[name] = true
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if links[dir] {
				return fmt.Errorf("the ZIP has an entry behind a link: %q", f.Name)
			}
		}
		switch f.Mode().Type() {
		case 0, fs.ModeDir:
		case fs.ModeSymlink:
			if f.UncompressedSize64 == 0 || f.UncompressedSize64 > maxLink {
				return fmt.Errorf("the ZIP has a damaged link: %q", f.Name)
			}
		default:
			return fmt.Errorf("the ZIP has a special file: %q", f.Name)
		}
		if u.Password != "" && !f.Mode().IsDir() && f.Method != methodAES { // somebody added or replaced it
			return fmt.Errorf("the ZIP has a password, but this entry is not encrypted: %q", f.Name)
		}
		if _, wanted := u.below(f.Name); !wanted {
			continue
		}
		if f.UncompressedSize64 > limit || total+aroundFile > limit-f.UncompressedSize64 {
			return fmt.Errorf("the ZIP unpacks to more than the %d MB that have room", limit>>20)
		}
		total += f.UncompressedSize64 + aroundFile
	}
	return nil
}

func (u Unpacker) entry(ctx context.Context, out *tar.Writer, f *zip.File, name string) error {
	mode := f.Mode()
	header := &tar.Header{Name: name, Mode: int64(mode.Perm()), ModTime: f.Modified, Format: tar.FormatPAX}
	if mode.IsDir() {
		header.Typeflag, header.Name = tar.TypeDir, name+"/"
		return out.WriteHeader(header)
	}
	if mode&fs.ModeSymlink != 0 {
		var target strings.Builder
		if err := u.content(ctx, &target, f); err != nil {
			return err
		}
		header.Typeflag, header.Linkname = tar.TypeSymlink, target.String()
		return out.WriteHeader(header)
	}
	header.Typeflag, header.Size = tar.TypeReg, int64(f.UncompressedSize64) //nolint:gosec // below MaxBytes, see check
	if err := out.WriteHeader(header); err != nil {
		return err
	}
	return u.content(ctx, out, f)
}

// content copies exactly what the entry claims to hold, whatever comes out of it.
func (u Unpacker) content(ctx context.Context, w io.Writer, f *zip.File) error {
	in, check, err := openEntry(f, u.Password)
	if err != nil {
		return err
	}
	sum := crc32.NewIEEE()
	size := int64(f.UncompressedSize64) //nolint:gosec // below MaxBytes, see check
	in = contextReader{ctx, in}
	if _, err := io.CopyN(io.MultiWriter(w, sum), in, size); err != nil {
		return errors.Join(errDamaged, err)
	}
	if n, err := io.ReadFull(in, make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
		return errors.Join(errDamaged, err)
	}
	if err := check(); err != nil {
		return err
	}
	if hasCRC(f) && sum.Sum32() != f.CRC32 {
		return errDamaged
	}
	return nil
}
