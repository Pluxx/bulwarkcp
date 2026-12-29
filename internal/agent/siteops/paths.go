// Package siteops works inside a site's app folder. Its functions run in a process of the site user and reach files only
// through an os.Root on that folder, so neither ".." nor a link can lead outside.
package siteops

import (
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
	"unicode"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

const (
	sitesDir = "/srv/sites"
	// maxReply keeps lists well below proto.MaxFrame.
	maxReply  = 900 << 10
	maxDepth  = 128
	walkBatch = 1000
	maxLinks  = 40
	dirMode   = 0o755
	fileMode  = 0o644
)

func siteDir(site string) string { return sitesDir + "/" + site }

// AppDir is the folder that people see as the files of a site, or of a workspace, see validate.FilePlace.
func AppDir(place string) string {
	if name, ok := strings.CutPrefix(place, validate.WorkspaceMark); ok {
		return WorkspaceDir(name) + "/work"
	}
	return siteDir(place) + "/app"
}

// resolve returns the path without links. Links to an absolute path work when they stay inside the app folder.
// The part after the first missing component is kept as it is. The result is only a name: os.Root still guards its use.
func resolve(root *os.Root, name string) (string, error) {
	var done []string
	todo := strings.Split(name, "/")
	for links := 0; len(todo) > 0; {
		part := todo[0]
		todo = todo[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if len(done) == 0 {
				return "", outside(name)
			}
			done = done[:len(done)-1]
			continue
		}
		current := path.Join(append(slices.Clone(done), part)...)
		st, err := root.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) && !slices.Contains(todo, "..") {
			return path.Join(append([]string{current}, todo...)...), nil
		}
		if err != nil {
			return "", err
		}
		if st.Mode()&fs.ModeSymlink == 0 {
			done = append(done, part)
			continue
		}
		if links++; links > maxLinks {
			return "", proto.Errorf("invalid", "%s: too many links", name)
		}
		target, err := root.Readlink(current)
		if err != nil {
			return "", err
		}
		if path.IsAbs(target) {
			inside, ok := strings.CutPrefix(path.Clean(target)+"/", path.Clean(root.Name())+"/")
			if !ok {
				return "", outside(name)
			}
			done, target = nil, inside
		}
		todo = append(strings.Split(target, "/"), todo...)
	}
	if len(done) == 0 {
		return ".", nil
	}
	return path.Join(done...), nil
}

// resolveEntry is resolve for operations on the entry itself: a link stays a link.
func resolveEntry(root *os.Root, name string) (string, error) {
	if name == "." {
		return "", proto.Errorf("invalid", "not possible for the app folder itself")
	}
	dir, err := resolve(root, path.Dir(name))
	return path.Join(dir, path.Base(name)), err
}

func outside(name string) error {
	return proto.Errorf("denied", "%s: leads outside the site's app folder", name)
}

// openFile opens a regular file for reading. O_NONBLOCK keeps a planted pipe from blocking us.
func openFile(root *os.Root, name string) (*os.File, fs.FileInfo, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = proto.Errorf("invalid", "%s is not a file", name)
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

func openDir(root *os.Root, name string) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if errors.Is(err, syscall.ENOTDIR) {
		return nil, proto.Errorf("invalid", "%s is not a folder", name)
	}
	return f, err
}

func readDir(root *os.Root, name string) ([]fs.DirEntry, error) {
	d, err := openDir(root, name)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	entries, err := d.ReadDir(-1)
	slices.SortFunc(entries, byName)
	return entries, err
}

// walk visits everything below dir without following links. visit gets a non-nil error for a folder that cannot be
// read and may return fs.SkipDir for a folder.
func walk(ctx context.Context, root *os.Root, dir string, visit func(name string, e fs.DirEntry, err error) error) error {
	return walkDepth(ctx, root, dir, 0, visit)
}

// walkDepth reads folders in parts, so one with millions of files needs no more memory than others.
func walkDepth(ctx context.Context, root *os.Root, dir string, depth int, visit func(string, fs.DirEntry, error) error) error {
	d, err := openDir(root, dir)
	if err != nil {
		return visit(dir, nil, err)
	}
	defer d.Close()
	if depth > maxDepth {
		return visit(dir, nil, errors.New("folders are nested too deeply"))
	}
	for {
		entries, err := d.ReadDir(walkBatch)
		slices.SortFunc(entries, byName)
		for _, e := range entries {
			if err := walkEntry(ctx, root, path.Join(dir, e.Name()), e, depth, visit); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return visit(dir, nil, err)
		}
	}
}

func walkEntry(ctx context.Context, root *os.Root, name string, e fs.DirEntry, depth int, visit func(string, fs.DirEntry, error) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := visit(name, e, nil)
	if errors.Is(err, fs.SkipDir) {
		return nil
	}
	if err == nil && e.IsDir() {
		return walkDepth(ctx, root, name, depth+1, visit)
	}
	return err
}

func byName(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) }

// ctxReader stops a copy when the operation is canceled.
type ctxReader struct {
	ctx context.Context
	io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// printable makes text from a site safe for a one-line result: no line breaks, and no characters that reorder text and
// so could disguise a name.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Bidi_Control, r):
			return -1
		case unicode.IsControl(r), r == '\u2028', r == '\u2029':
			return '?'
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}

// NotePrefix marks the stderr lines of a helper that are meant for the user. The rest, such as a crash report, is not.
const NotePrefix = "note: "

func note(format string, args ...any) {
	fmt.Fprintf(os.Stderr, NotePrefix+format+"\n", args...)
}
