package siteops

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

const (
	maxEntries  = 5000
	maxDirNames = 50_000 // of a larger folder, the list shows a part
	// Above this size the etag comes from inode, size and time: a download in chunks would hash the file each time.
	maxHashed = 8 << 20
)

func List(_ context.Context, root *os.Root, in ops.FileListIn) (out ops.FileListOut, err error) {
	dir, err := resolve(root, in.Path)
	if err != nil {
		return out, err
	}
	d, err := openDir(root, dir)
	if err != nil {
		return out, err
	}
	defer d.Close()
	names, err := d.ReadDir(maxDirNames)
	if err != nil && !errors.Is(err, io.EOF) {
		return out, err
	}
	isDir := func(e fs.DirEntry) bool { return e.IsDir() }
	if len(names) <= maxEntries { // links to folders open like folders, unless looking them all up takes too long
		linked := map[string]bool{}
		for _, e := range names {
			if e.Type()&fs.ModeSymlink != 0 {
				linked[e.Name()] = leadsToDir(root, path.Join(dir, e.Name()))
			}
		}
		isDir = func(e fs.DirEntry) bool { return e.IsDir() || linked[e.Name()] }
	}
	slices.SortFunc(names, func(a, b fs.DirEntry) int {
		if x, y := isDir(a), isDir(b); x != y {
			if x {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name())), strings.Compare(a.Name(), b.Name()))
	})

	out.Entries, out.Truncated = []ops.FileEntry{}, len(names) == maxDirNames
	size := 0
	for _, e := range names {
		st, err := root.Lstat(path.Join(dir, e.Name()))
		if err != nil {
			continue // gone since the folder was read
		}
		entry := ops.FileEntry{
			Name: e.Name(), Dir: isDir(e), Link: st.Mode()&fs.ModeSymlink != 0, Size: st.Size(),
			Mode: fmt.Sprintf("%04o", unixMode(st)), Modified: st.ModTime().Unix(),
		}
		line, _ := json.Marshal(entry)
		if size += len(line) + 1; size > maxReply || len(out.Entries) == maxEntries {
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, entry)
	}
	return out, nil
}

func leadsToDir(root *os.Root, name string) bool {
	target, err := resolve(root, name)
	if err != nil {
		return false
	}
	st, err := root.Lstat(target)
	return err == nil && st.IsDir()
}

// unixMode includes the setuid, setgid and sticky bits, so the file list shows them.
func unixMode(st fs.FileInfo) uint32 {
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return sys.Mode & 0o7777
	}
	return uint32(st.Mode().Perm())
}

func Read(_ context.Context, root *os.Root, in ops.FileReadIn) (out ops.FileReadOut, err error) {
	name, err := resolve(root, in.Path)
	if err != nil {
		return out, err
	}
	f, st, err := openFile(root, name)
	if err != nil {
		return out, err
	}
	defer f.Close()
	if out.ETag, err = etag(f, st); err != nil {
		return out, err
	}
	buf := make([]byte, in.Length)
	n, err := f.ReadAt(buf, in.Offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return out, err
	}
	out.Data, out.Size, out.Path = buf[:n], st.Size(), openedPath(root, f)
	return out, nil
}

// openedPath asks the kernel which file was really opened, since the site can swap a link at any moment. Empty: not known.
func openedPath(root *os.Root, f *os.File) string {
	real, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	if err != nil {
		return ""
	}
	inside, ok := strings.CutPrefix(real, path.Clean(root.Name())+"/")
	if !ok {
		return ""
	}
	return inside
}

func etag(f *os.File, st fs.FileInfo) (string, error) {
	h := sha256.New()
	if st.Size() > maxHashed {
		var inode uint64
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			inode = sys.Ino
		}
		fmt.Fprintf(h, "%d %d %d", inode, st.Size(), st.ModTime().UnixNano())
	} else if _, err := io.Copy(h, io.NewSectionReader(f, 0, maxHashed)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func Write(_ context.Context, root *os.Root, in ops.FileWriteIn) (out ops.FileWriteOut, err error) {
	target, err := resolve(root, in.Path)
	if err != nil {
		return out, err
	}
	if target == "." {
		return out, proto.Errorf("invalid", "not a file name")
	}
	mode := fs.FileMode(fileMode)
	if in.Offset == 0 || in.Final {
		if mode, err = checkTarget(root, target, in.ETag); err != nil {
			return out, err
		}
	}
	tmp := path.Join(path.Dir(target), ops.UploadName(path.Base(target)))
	f, err := openUpload(root, tmp, in.Offset)
	if err != nil {
		return out, err
	}
	_, err = f.WriteAt(in.Data, in.Offset)
	if err == nil { // a repeated chunk replaces what came after it
		err = f.Truncate(in.Offset + int64(len(in.Data)))
	}
	if err == nil && in.Final {
		err = errors.Join(f.Chmod(mode), f.Sync())
	}
	if err = errors.Join(err, f.Close()); err == nil && in.Final {
		err = rename(root, tmp, target, !in.Exclusive)
	}
	if err != nil {
		return out, errors.Join(err, root.Remove(tmp))
	}
	if !in.Final {
		return out, nil
	}
	written, st, err := openFile(root, target)
	if err != nil {
		return out, err
	}
	defer written.Close()
	out.ETag, err = etag(written, st)
	return out, err
}

// checkTarget returns the mode the new file gets and refuses to overwrite a change the caller has not seen.
func checkTarget(root *os.Root, target, want string) (fs.FileMode, error) {
	st, err := root.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		if want != "" {
			return 0, proto.Errorf("conflict", "the file was deleted in the meantime")
		}
		return fileMode, nil
	}
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() {
		return 0, proto.Errorf("conflict", "%s exists and is not a file", target)
	}
	if want == "" {
		return st.Mode().Perm(), nil
	}
	f, st, err := openFile(root, target)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	got, err := etag(f, st)
	if err != nil {
		return 0, err
	}
	if got != want {
		return 0, proto.Errorf("conflict", "the file was changed in the meantime")
	}
	return st.Mode().Perm(), nil
}

func openUpload(root *os.Root, tmp string, offset int64) (*os.File, error) {
	if offset == 0 {
		if err := root.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		return root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	}
	f, err := root.OpenFile(tmp, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, proto.Errorf("conflict", "the upload has to start again")
	}
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil && (!st.Mode().IsRegular() || st.Size() < offset) {
		err = proto.Errorf("conflict", "a part of the upload is missing, it has to start again")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func Mkdir(_ context.Context, root *os.Root, in ops.FileMkdirIn) (out ops.FileMkdirOut, err error) {
	name, err := resolve(root, in.Path)
	if err != nil {
		return out, err
	}
	if st, err := root.Lstat(name); err == nil && !st.IsDir() {
		return out, proto.Errorf("conflict", "%s exists and is not a folder", in.Path)
	}
	return out, root.MkdirAll(name, dirMode)
}

func Rename(_ context.Context, root *os.Root, in ops.FileRenameIn) (out ops.FileRenameOut, err error) {
	from, err := resolveEntry(root, in.From)
	if err != nil {
		return out, err
	}
	to, err := resolveEntry(root, in.To)
	if err != nil {
		return out, err
	}
	return out, rename(root, from, to, in.Overwrite)
}

// renameNew never replaces an existing entry, not even one created a moment ago.
func renameNew(root *os.Root, from, to string) error {
	return rename(root, from, to, false)
}

func rename(root *os.Root, from, to string, overwrite bool) error {
	return renameAcross(root, from, root, to, overwrite)
}

// renameBetween moves an entry from one folder of the site to another, never over something.
func renameBetween(fromRoot *os.Root, from string, toRoot *os.Root, to string) error {
	return renameAcross(fromRoot, from, toRoot, to, false)
}

func renameAcross(fromRoot *os.Root, from string, toRoot *os.Root, to string, overwrite bool) error {
	flags := uint(unix.RENAME_NOREPLACE)
	if overwrite {
		flags = 0
	}
	fromDir, err := openDir(fromRoot, path.Dir(from))
	if err != nil {
		return err
	}
	defer fromDir.Close()
	toDir, err := openDir(toRoot, path.Dir(to))
	if err != nil {
		return err
	}
	defer toDir.Close()
	err = unix.Renameat2(int(fromDir.Fd()), path.Base(from), int(toDir.Fd()), path.Base(to), flags)
	switch {
	case overwrite && (errors.Is(err, unix.EEXIST) || errors.Is(err, unix.ENOTEMPTY)):
		return proto.Errorf("conflict", "%s is a folder with files in it. Rename or delete it first", to)
	case overwrite && errors.Is(err, unix.EISDIR):
		return proto.Errorf("conflict", "%s is a folder, not a file", to)
	case overwrite && errors.Is(err, unix.ENOTDIR):
		return proto.Errorf("conflict", "%s is a file, not a folder", to)
	case errors.Is(err, unix.EEXIST):
		return proto.Errorf("conflict", "%s exists already", to)
	case errors.Is(err, unix.EXDEV):
		return proto.Errorf("conflict", "%s is on another file system and cannot be moved there", from)
	case errors.Is(err, unix.EINVAL):
		return proto.Errorf("invalid", "a folder cannot be moved into itself")
	case err != nil:
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

func Delete(_ context.Context, root *os.Root, in ops.FileDeleteIn) (out ops.FileDeleteOut, err error) {
	name, err := resolveEntry(root, in.Path)
	if err != nil {
		return out, err
	}
	if _, err := root.Lstat(name); err != nil {
		return out, err
	}
	return out, root.RemoveAll(name)
}

// Chmod refuses the app folder itself: its mode keeps other sites out.
func Chmod(_ context.Context, root *os.Root, in ops.FileChmodIn) (out ops.FileChmodOut, err error) {
	name, err := resolve(root, in.Path)
	if err != nil {
		return out, err
	}
	if name == "." {
		return out, proto.Errorf("invalid", "not possible for the app folder itself")
	}
	mode, err := strconv.ParseUint(in.Mode, 8, 32)
	if err != nil {
		return out, err
	}
	return out, root.Chmod(name, fs.FileMode(mode)&fs.ModePerm)
}
