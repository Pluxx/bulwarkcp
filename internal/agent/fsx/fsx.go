// Package fsx writes root-owned files. Nothing here may be used below a folder that a site or stack user controls:
// that work runs as that user instead.
package fsx

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// WriteFile replaces a file atomically. It refuses a symlink or a parent folder that others can write to.
func WriteFile(path string, data []byte, mode fs.FileMode, gid int) error {
	dir, base := filepath.Split(path)
	if err := trusted(dir); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if st, err := root.Lstat(base); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	tmp := fmt.Sprintf(".%s.%d.tmp", base, os.Getpid())
	_ = root.Remove(tmp)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }() // no effect after the rename
	_, err = f.Write(data)
	err = errors.Join(err, f.Chown(0, gid), f.Chmod(mode), f.Sync(), f.Close())
	if err != nil {
		return err
	}
	return root.Rename(tmp, base)
}

// trusted requires a folder only root can change.
func trusted(dir string) error {
	st, err := os.Lstat(filepath.Clean(dir))
	if err != nil {
		return err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || !ok || int(sys.Uid) != os.Geteuid() || st.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s is not a folder that only root can change", dir)
	}
	return nil
}

// Txn writes several files and restores the previous state unless Commit is called.
type Txn struct {
	saved []saved
	Dirty bool // something changed
}

type saved struct {
	path   string
	data   []byte
	mode   fs.FileMode
	gid    int
	exists bool
	// odd: another owner than root, or special bits. Write puts that right even if the content is the same.
	odd bool
}

func (t *Txn) remember(path string) (saved, error) {
	s := saved{path: path}
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if !st.Mode().IsRegular() {
		return s, fmt.Errorf("%s is not a regular file", path)
	}
	s.exists, s.mode = true, st.Mode().Perm()
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		s.gid = int(sys.Gid)
		s.odd = int(sys.Uid) != os.Geteuid() || st.Mode() != s.mode
	}
	s.data, err = os.ReadFile(path)
	return s, err
}

// Write reports whether the file changed.
func (t *Txn) Write(path string, data []byte, mode fs.FileMode, gid int) (bool, error) {
	old, err := t.remember(path)
	if err != nil {
		return false, err
	}
	if old.exists && !old.odd && old.mode == mode && old.gid == gid && bytes.Equal(old.data, data) {
		return false, nil
	}
	if err := WriteFile(path, data, mode, gid); err != nil {
		return false, err
	}
	t.saved, t.Dirty = append(t.saved, old), true
	return true, nil
}

// Remove reports whether the file existed.
func (t *Txn) Remove(path string) (bool, error) {
	old, err := t.remember(path)
	if err != nil || !old.exists {
		return false, err
	}
	if err := trusted(filepath.Dir(path)); err != nil {
		return false, err
	}
	if err := os.Remove(path); err != nil {
		return false, err
	}
	t.saved, t.Dirty = append(t.saved, old), true
	return true, nil
}

func (t *Txn) Commit() { t.saved = nil }

// Rollback restores everything written since the start. Safe to defer: after Commit it does nothing.
func (t *Txn) Rollback() error {
	var errs []error
	for i := len(t.saved) - 1; i >= 0; i-- {
		s := t.saved[i]
		if s.exists {
			errs = append(errs, WriteFile(s.path, s.data, s.mode, s.gid))
		} else if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	t.saved = nil
	return errors.Join(errs...)
}
