package fsx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ErrOffset: the piece doesn't follow the one before.
var ErrOffset = errors.New("the pieces are not in order")

// WriteAt adds a piece to a file that is sent in order. Offset 0 starts it anew. Only root may be able to change the folder.
func WriteAt(path string, data []byte, offset int64) (err error) {
	if err := trusted(filepath.Dir(path)); err != nil {
		return err
	}
	flags := os.O_WRONLY | unix.O_NOFOLLOW
	if offset == 0 {
		flags |= os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if errors.Is(err, os.ErrNotExist) {
		return ErrOffset
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() != offset {
		return ErrOffset
	}
	if _, err := f.WriteAt(data, offset); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
