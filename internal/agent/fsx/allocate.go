package fsx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// Allocate makes a file of exactly this size that only root can read, or changes the size of one, and reserves all of its room
// on the disk. Nothing is written to that room. When there is no room for it, the file is empty.
func Allocate(path string, size int64) (err error) {
	dir, base := filepath.Split(path)
	if err := trusted(dir); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	// Not blocking, because a pipe in its place would wait for somebody.
	f, err := root.OpenFile(base, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if err := own(f, path); err != nil {
		return err
	}
	if err := errors.Join(f.Chmod(0o600), f.Truncate(size)); err != nil {
		return err
	}
	for {
		err := unix.Fallocate(int(f.Fd()), 0, 0, size)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return errors.Join(fmt.Errorf("reserve %d MB for %s: %w", size>>20, path, err), f.Truncate(0))
		}
		return f.Sync()
	}
}

// own refuses what somebody else put there: another name of the file would keep its content readable.
func own(f *os.File, path string) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.Mode().IsRegular() || int(sys.Uid) != os.Geteuid() || sys.Nlink != 1 {
		return fmt.Errorf("%s is not a file that only root has made", path)
	}
	return nil
}

// Discard removes a regular file without keeping its content, unlike Txn. It is no error when there is none.
func Discard(path string) error {
	if err := trusted(filepath.Dir(path)); err != nil {
		return err
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	return os.Remove(path)
}
