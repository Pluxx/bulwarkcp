package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWaitMigrated(t *testing.T) {
	st, err := Open(t.TempDir() + "/panel.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	wait := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		return st.WaitMigrated(ctx)
	}
	if err := wait(); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("a new database:", err)
	}
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := wait(); err != nil {
		t.Error("migrated:", err)
	}
	if _, err := st.DB.Exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, 1)"); err != nil {
		t.Fatal(err)
	}
	if err := wait(); err != nil {
		t.Error("a newer schema, as after going back to an older version:", err)
	}
	if _, err := st.DB.Exec("DELETE FROM goose_db_version WHERE version_id > 1"); err != nil {
		t.Fatal(err)
	}
	if err := wait(); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("an older schema:", err)
	}
}
