package sitezip

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
)

// Folder is packed under its name.
type Folder struct {
	Name string
	Root *os.Root
}

// Packer describes what gets into a ZIP.
type Packer struct {
	Password string   // empty: not encrypted
	Exclude  []string // paths in the ZIP; "**" stands for any number of folders
	Note     func(format string, args ...any)
}

// Files that are compressed already only cost time.
var compressed = []string{
	".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".mp3", ".m4a", ".ogg", ".mp4", ".mov", ".webm", ".mkv", ".zip", ".gz", ".tgz", ".bz2", ".xz", ".zst", ".7z", ".rar",
	".br", ".woff", ".woff2", ".docx", ".xlsx", ".pptx", ".jar", ".phar",
}

type packing struct {
	Packer
	ctx    context.Context
	zip    *zip.Writer
	sealed *sealingCompressor
	files  int
}

// Pack writes the ZIP in one go and returns the number of files. It never follows a link.
func (p Packer) Pack(ctx context.Context, w io.Writer, folders ...Folder) (int, error) {
	run := &packing{Packer: p, ctx: ctx, zip: zip.NewWriter(w)}
	if p.Password != "" {
		run.sealed = &sealingCompressor{password: p.Password}
	}
	for _, folder := range folders {
		if err := run.folder(folder); err != nil {
			return run.files, err
		}
	}
	return run.files, run.zip.Close()
}

func (p *packing) folder(f Folder) error {
	return fs.WalkDir(f.Root.FS(), ".", func(name string, e fs.DirEntry, err error) error {
		if ctxErr := p.ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		inZip := path.Join(f.Name, name)
		if errors.Is(err, fs.ErrNotExist) && name != "." {
			return nil // deleted meanwhile
		}
		if err != nil {
			return fmt.Errorf("read %q: %w", inZip, err)
		}
		if p.excluded(inZip) {
			return skip(e)
		}
		return p.entry(f.Root, name, inZip, e)
	})
}

func skip(e fs.DirEntry) error {
	if e.IsDir() {
		return fs.SkipDir
	}
	return nil
}

func (p *packing) excluded(name string) bool {
	return slices.ContainsFunc(p.Exclude, func(pattern string) bool {
		return matches(strings.Split(pattern, "/"), strings.Split(name, "/"))
	})
}

func matches(pattern, name []string) bool {
	switch {
	case len(pattern) == 0:
		return len(name) == 0
	case pattern[0] == "**":
		return matches(pattern[1:], name) || len(name) > 0 && matches(pattern, name[1:])
	case len(name) == 0:
		return false
	}
	ok, err := path.Match(pattern[0], name[0])
	return err == nil && ok && matches(pattern[1:], name[1:])
}

func (p *packing) entry(root *os.Root, name, inZip string, e fs.DirEntry) error {
	st, err := e.Info()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	header := &zip.FileHeader{Name: inZip, Modified: st.ModTime()}
	header.SetMode(st.Mode() & (fs.ModePerm | fs.ModeDir | fs.ModeSymlink))
	switch {
	case st.IsDir():
		header.Name += "/"
		if _, err := p.zip.CreateHeader(header); err != nil || !isCache(root, name) {
			return err
		}
		return fs.SkipDir
	case st.Mode()&fs.ModeSymlink != 0:
		return p.link(root, name, header)
	case st.Mode().IsRegular():
		return p.file(root, name, header)
	}
	return nil // sockets, pipes and devices
}

// link stores where the link leads as the content, as Info-ZIP does.
func (p *packing) link(root *os.Root, name string, header *zip.FileHeader) error {
	target, err := root.Readlink(name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.EINVAL) {
		return nil // replaced meanwhile
	}
	if err != nil {
		return err
	}
	return p.add(header, true, strings.NewReader(target))
}

func (p *packing) file(root *os.Root, name string, header *zip.FileHeader) error {
	// O_NONBLOCK: a pipe that takes the place of the file must not hold the backup back.
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		p.Note("Could not read %q", header.Name)
		return nil //nolint:nilerr // deleted or swapped meanwhile; one file must not cost the backup of all others
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return err
	}
	p.files++
	return p.add(header, slices.Contains(compressed, strings.ToLower(path.Ext(name))), contextReader{p.ctx, f})
}

func (p *packing) add(header *zip.FileHeader, store bool, content io.Reader) error {
	header.Method = zip.Deflate
	if store {
		header.Method = zip.Store
	}
	if p.sealed != nil {
		return packed(header, p.sealed.add(p.zip, header, content))
	}
	w, err := p.zip.CreateHeader(header)
	if err == nil {
		_, err = io.Copy(w, content)
	}
	return packed(header, err)
}

func packed(header *zip.FileHeader, err error) error {
	if err != nil {
		return fmt.Errorf("pack %q: %w", header.Name, err)
	}
	return nil
}

// cacheMark starts a file that says that a folder can be rebuilt: https://bford.info/cachedir/
var cacheMark = []byte("Signature: 8a477f597d28d172789f06886806bc55")

func isCache(root *os.Root, dir string) bool {
	f, err := root.OpenFile(path.Join(dir, "CACHEDIR.TAG"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	start := make([]byte, len(cacheMark))
	_, err = io.ReadFull(f, start)
	return err == nil && bytes.Equal(start, cacheMark)
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
