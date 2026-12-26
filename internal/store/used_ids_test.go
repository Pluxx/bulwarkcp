package store

import (
	"path/filepath"
	"testing"

	"bulwarkcp/internal/store/db"
)

// A job that still names a deleted database must never find the next one, which can belong to somebody else.
func TestDeletedNumbersDontComeBack(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	p, err := s.migrations()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(t.Context(), 10); err != nil {
		t.Fatal(err)
	}
	// As the previous version writes, before and after the migration.
	const old = "INSERT INTO databases (engine, name, username, password_enc, created_at) VALUES ('mariadb', ?, ?, x'00', 1)"
	if _, err := s.DB.Exec(old, "a", "a"); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(old, "b", "b"); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"c", "d", "e"} {
		d, err := s.CreateDatabase(t.Context(), db.CreateDatabaseParams{Engine: "mariadb", Name: name, Username: name, PasswordEnc: []byte{0}})
		if err != nil || d.ID != int64(3+i) {
			t.Fatalf("%s got the number %d, %v", name, d.ID, err)
		}
		if err := s.DeleteDatabase(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.CreateBackupTarget(t.Context(), db.CreateBackupTargetParams{Name: "x", Repository: "local:x", PasswordEnc: []byte{0}})
	if err != nil || id != 1 {
		t.Errorf("the first target got %d, %v", id, err)
	}
}
