package siteops

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

const keptPrefix = ".before-clone-"

func incoming(stamp string) string { return ".bcp-clone-" + stamp }

// isOwnFile names what the panel itself puts into an app folder; a clone leaves it out.
func isOwnFile(name string) bool {
	return strings.HasPrefix(name, ".bcp-") || strings.HasPrefix(name, keptPrefix) || ops.IsRestoredCopy(name)
}

// Send writes the app folder as a tar stream.
func Send(ctx context.Context, root *os.Root, w io.Writer) error {
	t := tar.NewWriter(w)
	err := walk(ctx, root, ".", func(name string, e fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // deleted meanwhile
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if isOwnFile(e.Name()) {
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		err = sendEntry(ctx, root, t, name, e)
		if errors.Is(err, fs.ErrNotExist) { // caches and sessions come and go
			return nil
		}
		return err
	})
	return errors.Join(err, t.Close())
}

func sendEntry(ctx context.Context, root *os.Root, t *tar.Writer, name string, e fs.DirEntry) error {
	st, err := e.Info()
	if err != nil {
		return err
	}
	header := &tar.Header{Name: name, Mode: int64(st.Mode().Perm()), ModTime: st.ModTime(), Format: tar.FormatGNU}
	switch {
	case st.IsDir():
		header.Typeflag = tar.TypeDir
		return t.WriteHeader(header)
	case st.Mode()&fs.ModeSymlink != 0:
		target, err := root.Readlink(name)
		if err != nil {
			return err
		}
		if path.IsAbs(target) { // the copy must point into its own folder, not into the source
			inside, ok := strings.CutPrefix(path.Clean(target)+"/", path.Clean(root.Name())+"/")
			if !ok {
				note("Left out a link that leads outside the site: %s", printable(name))
				return nil
			}
			if target, err = filepath.Rel(path.Dir(name), path.Clean(inside)); err != nil {
				return err
			}
		}
		header.Typeflag, header.Linkname = tar.TypeSymlink, target
		return t.WriteHeader(header)
	case !st.Mode().IsRegular():
		return nil
	}
	f, st, err := openFile(root, name)
	if err != nil {
		return err
	}
	defer f.Close()
	header.Typeflag, header.Size = tar.TypeReg, st.Size()
	if err := t.WriteHeader(header); err != nil {
		return err
	}
	n, err := io.Copy(t, io.LimitReader(ctxReader{ctx, f}, header.Size))
	if err == nil && n < header.Size { // the file shrank while it was read
		_, err = io.CopyN(t, zeros{}, header.Size-n)
	}
	return err
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// ReceiveClone unpacks into a folder of its own; Swap puts it in place once both sides are done.
func ReceiveClone(ctx context.Context, root *os.Root, stamp string, r io.Reader) error {
	return receive(ctx, root, incoming(stamp), 0o700, r)
}

// ReceiveRelease unpacks fetched code into a new release folder.
func ReceiveRelease(ctx context.Context, root *os.Root, id string, r io.Reader) error {
	return receive(ctx, root, ReleaseDir(id), dirMode, r)
}

// receive creates dir and fills it. The stream comes from another site or repository and is treated as hostile.
func receive(ctx context.Context, root *os.Root, dir string, mode fs.FileMode, r io.Reader) error {
	if err := root.Mkdir(dir, mode); err != nil {
		return err
	}
	into, err := root.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer into.Close()
	room, err := freeSpace(into)
	if err != nil {
		return err
	}
	type folder struct {
		name string
		mode fs.FileMode
		time time.Time
	}
	var folders []folder
	t := tar.NewReader(ctxReader{ctx, r})
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !filepath.IsLocal(name) || path.Clean(name) != name {
			return proto.Errorf("invalid", "refused path in the copy: %q", h.Name)
		}
		mode := fs.FileMode(h.Mode) & fs.ModePerm
		switch h.Typeflag {
		case tar.TypeDir:
			err = into.Mkdir(name, 0o700)
			folders = append(folders, folder{name, mode, h.ModTime})
		case tar.TypeSymlink:
			err = into.Symlink(h.Linkname, name)
		case tar.TypeReg:
			if room -= h.Size; room < copyReserve { // a file with holes is small only where it comes from
				return proto.Errorf("conflict", "there is not enough free disk space for the copy")
			}
			err = receiveFile(into, name, mode, h.ModTime, t)
		default:
			err = proto.Errorf("invalid", "refused entry in the copy: %q", h.Name)
		}
		if err != nil {
			return err
		}
	}
	for _, f := range slices.Backward(folders) { // children first: a folder may be read-only
		if err := errors.Join(into.Chtimes(f.name, f.time, f.time), into.Chmod(f.name, f.mode)); err != nil {
			return err
		}
	}
	return nil
}

// copyReserve stays free for the rest of the server.
const copyReserve = 1 << 30

func freeSpace(root *os.Root) (int64, error) {
	dir, err := root.Open(".")
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	var st unix.Statfs_t
	if err := unix.Fstatfs(int(dir.Fd()), &st); err != nil { //nolint:gosec // a descriptor fits
		return 0, fmt.Errorf("measure the free space: %w", err)
	}
	return int64(st.Bavail) * st.Bsize, nil //nolint:gosec // no disk is that large
}

func receiveFile(into *os.Root, name string, mode fs.FileMode, modified time.Time, r io.Reader) error {
	f, err := into.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if err = errors.Join(err, f.Chmod(mode), f.Close()); err != nil {
		return err
	}
	return into.Chtimes(name, modified, modified)
}

// Swap moves the old content into a folder of its own and the received one into place, or changes nothing. A process that is
// killed on the way leaves that to UndoSwap.
func Swap(root *os.Root, stamp string) (err error) {
	kept, ready := keptPrefix+stamp, readyName(stamp)
	made := false
	var moved [][2]string
	defer func() {
		if err == nil {
			return
		}
		for _, m := range slices.Backward(moved) {
			if back := root.Rename(m[1], m[0]); back != nil { // UndoSwap goes on from here
				err = errors.Join(err, back)
				return
			}
		}
		if made { // it tells the caller that the files were replaced
			err = errors.Join(err, root.Remove(kept))
		}
	}()
	move := func(from, to string) error {
		if err := renameNew(root, from, to); err != nil {
			return err
		}
		moved = append(moved, [2]string{from, to})
		return nil
	}
	if _, err := root.Lstat(ready); !errors.Is(err, fs.ErrNotExist) { // else UndoSwap would take the old files for new ones
		return errors.Join(proto.Errorf("conflict", "%s is in the way. Delete it and try again", ready), err)
	}
	old, err := siteEntries(root)
	if err != nil {
		return err
	}
	received, err := readDir(root, incoming(stamp))
	if err != nil {
		return err
	}
	if err := root.Mkdir(kept, 0o700); err != nil { // also when there is nothing to keep: it shows that the swap happened
		return err
	}
	made = true
	for _, name := range old {
		if err := move(name, path.Join(kept, name)); err != nil {
			return err
		}
	}
	if err := move(incoming(stamp), ready); err != nil { // from here on, what is in the app folder is new
		return err
	}
	for _, e := range received {
		if err := move(path.Join(ready, e.Name()), e.Name()); err != nil {
			return err
		}
	}
	return root.Remove(ready)
}

func readyName(stamp string) string { return incoming(stamp) + "-ready" }

// siteEntries lists the app folder without what belongs to the panel.
func siteEntries(root *os.Root) ([]string, error) {
	entries, err := readDir(root, ".")
	var names []string
	for _, e := range entries {
		if !isOwnFile(e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names, err
}

func DropReceived(root *os.Root, stamp string) error { return removeTree(root, incoming(stamp)) }

// UndoSwap deletes what was received. If Swap was killed, it first puts the old content back.
func UndoSwap(root *os.Root, stamp string) error {
	kept, ready := keptPrefix+stamp, readyName(stamp)
	_, half := root.Lstat(incoming(stamp))
	if _, err := root.Lstat(ready); err == nil {
		if half == nil { // Swap renames one to the other, so this one isn't from it
			return removeTree(root, incoming(stamp))
		}
		if _, err := root.Lstat(kept); err != nil { // Swap makes it first: again not from there
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		fresh, err := siteEntries(root)
		if err != nil {
			return err
		}
		for _, name := range fresh {
			if err := renameNew(root, name, path.Join(ready, name)); err != nil {
				return err
			}
		}
	} else if errors.Is(half, fs.ErrNotExist) {
		return nil // finished, or never begun
	} else if half != nil {
		return half
	}
	old, err := readDir(root, kept)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range old {
		if err := renameNew(root, path.Join(kept, e.Name()), e.Name()); err != nil {
			return err
		}
	}
	if err == nil {
		if err := root.Remove(kept); err != nil {
			return err
		}
	}
	return errors.Join(removeTree(root, incoming(stamp)), removeTree(root, ready))
}

// removeTree also deletes folders that were made read-only.
func removeTree(root *os.Root, name string) error {
	if root.RemoveAll(name) == nil {
		return nil
	}
	_ = root.Chmod(name, 0o700)
	_ = walk(context.Background(), root, name, func(name string, e fs.DirEntry, err error) error {
		if err == nil && e.IsDir() {
			_ = root.Chmod(name, 0o700)
		}
		return nil
	})
	return root.RemoveAll(name)
}
