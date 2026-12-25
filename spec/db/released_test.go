package dbspec

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"io/fs"
	"strings"
	"testing"
)

// released.sum lists the migrations that a release has shipped, as written by sha256sum. It is empty before the first one.
//
//go:embed released.sum
var released string

// Servers have already run a released migration, so a change to it never reaches them. New ones come after it.
func TestReleasedMigrationsNeverChange(t *testing.T) {
	files, err := fs.Glob(Migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range changedMigrations(t, files, released) {
		t.Error(problem)
	}
}

func changedMigrations(t *testing.T, files []string, list string) (problems []string) {
	t.Helper()
	for i, line := range strings.Split(strings.TrimSpace(list), "\n") {
		sum, name, ok := strings.Cut(line, "  ")
		if !ok {
			if line != "" {
				problems = append(problems, "not a line of sha256sum: "+line)
			}
			continue
		}
		if i >= len(files) || files[i] != "migrations/"+name {
			problems = append(problems, name+" was removed, renamed, or a new migration has a lower number")
			continue
		}
		data, err := Migrations.ReadFile(files[i])
		if err != nil {
			t.Fatal(err)
		}
		if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != sum {
			problems = append(problems, name+" was changed after its release; write a new migration instead")
		}
	}
	return problems
}

func TestChangedMigrationsAreFound(t *testing.T) {
	data, err := Migrations.ReadFile("migrations/00001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	good := sha256.Sum256(data)
	files := []string{"migrations/00001_init.sql"}
	for _, c := range []struct {
		files []string
		list  string
		want  int
	}{
		{files, "", 0},
		{files, hex.EncodeToString(good[:]) + "  00001_init.sql\n", 0},
		{files, strings.Repeat("0", 64) + "  00001_init.sql\n", 1},
		{files, hex.EncodeToString(good[:]) + "  00001_renamed.sql\n", 1},
		{append([]string{"migrations/00000_early.sql"}, files...), hex.EncodeToString(good[:]) + "  00001_init.sql\n", 1},
		{nil, hex.EncodeToString(good[:]) + "  00001_init.sql\n", 1},
		{files, "nonsense\n", 1},
	} {
		if got := changedMigrations(t, c.files, c.list); len(got) != c.want {
			t.Errorf("%q: %q", c.list, got)
		}
	}
}
