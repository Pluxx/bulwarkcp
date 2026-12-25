package store

import (
	"os"
	"path/filepath"
	"testing"

	"bulwarkcp/internal/store/db"
)

func TestBackupAndRestore(t *testing.T) {
	dir := t.TempDir()
	file, backup := filepath.Join(dir, "panel.db"), filepath.Join(dir, "backup")
	ctx := t.Context()
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	set := func(value string) {
		if err := s.SetSetting(ctx, db.SetSettingParams{Key: "k", Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := s.Schema(ctx)
	if err != nil || before < 1 {
		t.Fatalf("schema %d, %v", before, err)
	}
	if err := os.WriteFile(backup+".new", []byte("left over from an interruption"), 0o600); err != nil {
		t.Fatal(err)
	}
	set("old")
	for range 2 { // replaces an earlier backup
		if err := s.Backup(ctx, backup); err != nil {
			t.Fatal(err)
		}
	}
	if st, err := os.Stat(backup); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the backup is open to others: %v, %v", st, err)
	}

	set("new")
	if _, err := s.DB.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99, 1)"); err != nil {
		t.Fatal(err)
	}
	if moved, err := s.Schema(ctx); err != nil || moved != 99 {
		t.Fatalf("a version this program doesn't know: %d, %v", moved, err)
	}
	// A crash leaves the log of the newer database behind.
	log, err := os.ReadFile(file + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := os.WriteFile(file+"-wal", log, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(backup, file); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(file); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, err := s.Setting(ctx, "k"); err != nil || v != "old" {
		t.Errorf("setting %q, %v", v, err)
	}
	if v, err := s.Schema(ctx); err != nil || v != before {
		t.Errorf("schema %d, %v", v, err)
	}
	if err := Restore(filepath.Join(dir, "missing"), file); err == nil {
		t.Error("restored a missing backup")
	}
	if v, _ := s.Setting(ctx, "k"); v != "old" {
		t.Error("a failed restore damaged the database")
	}
}
