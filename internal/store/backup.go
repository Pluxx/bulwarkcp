package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

// Schema returns the number of the newest migration in the database.
func (s *Store) Schema(ctx context.Context) (int64, error) {
	p, err := s.migrations()
	if err != nil {
		return 0, err
	}
	return p.GetDBVersion(ctx)
}

// Backup writes a consistent copy while others use the database.
func (s *Store) Backup(ctx context.Context, file string) error {
	unfinished := file + ".new"
	if err := Remove(unfinished); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, "VACUUM INTO ?", unfinished); err != nil {
		return fmt.Errorf("copy the database: %w", err)
	}
	f, err := os.OpenFile(unfinished, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(f.Chmod(0o600), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(unfinished, file)
}

// Restore replaces a database that nobody has open. The backup stays, so this can run again after an interruption.
func Restore(backup, file string) error {
	from, err := os.Open(backup)
	if err != nil {
		return err
	}
	defer from.Close()
	unfinished := file + ".new"
	if err := Remove(unfinished); err != nil {
		return err
	}
	to, err := os.OpenFile(unfinished, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, from)
	if err := errors.Join(err, to.Sync(), to.Close()); err != nil {
		return err
	}
	// The log belongs to the old file and would damage the restored one.
	if err := Remove(file+"-wal", file+"-shm"); err != nil {
		return err
	}
	return os.Rename(unfinished, file)
}

// Remove deletes files that may be missing.
func Remove(files ...string) error {
	for _, f := range files {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
