package siteops

import (
	"os"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

func TestDumps(t *testing.T) {
	root, dir := app(t)
	for i, name := range []string{"new.sql.gz", "old.sql", "running.sql.gz.part", "restore-1/x.sql"} {
		put(t, dir+"/"+name, "SELECT 1")
		when := time.Unix(int64(1000-i), 0)
		if err := os.Chtimes(dir+"/"+name, when, when); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", dir+"/link.sql"); err != nil {
		t.Fatal(err)
	}
	out, err := Dumps(ctx, root, ops.DBDumpsIn{})
	if err != nil || out.Truncated || len(out.Entries) != 2 || out.Entries[0].Name != "new.sql.gz" || out.Entries[1].Name != "old.sql" {
		t.Errorf("%+v %v", out, err)
	}
	for _, name := range []string{"link.sql", "running.sql.gz.part", "restore-1/x.sql", "../a/x.sql"} {
		if _, err := ReadDump(ctx, root, ops.DBDumpReadIn{Name: name, Length: 10}); err == nil {
			t.Errorf("%s can be read", name)
		}
	}
	if part, err := ReadDump(ctx, root, ops.DBDumpReadIn{Name: "old.sql", Offset: 7, Length: 10}); err != nil || string(part.Data) != "1" || part.Size != 8 {
		t.Errorf("%+v %v", part, err)
	}
}
