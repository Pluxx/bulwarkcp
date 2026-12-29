package server

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"bulwarkcp/internal/agent/exec"
)

// tarNames reads a tar to its end and returns the content of each file by its name.
func tarNames(t *testing.T, from io.Reader) map[string]string {
	t.Helper()
	found := map[string]string{}
	for r := tar.NewReader(from); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return found
		}
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		found[h.Name] = string(content)
	}
}

// TestRealRestic needs root and restic, which the build container doesn't have: test/restic runs it.
func TestRealRestic(t *testing.T) {
	if _, err := os.Stat(exec.Restic.String()); err != nil || os.Getenv("REAL_RESTIC") == "" {
		t.Skip("no restic here")
	}
	ctx := context.Background()
	job := resticJob{Site: "shop", Repository: filepath.Join(t.TempDir(), "repo"), Password: "made-up", KeepDaily: 1}
	app := sitePath("shop") + "/app"
	for name, content := range map[string]string{"index.html": "home", "css/a b.css": "style", "css/deep/ü.css": "deep", "-dash/x": "dash"} {
		file := filepath.Join(app, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(content), 0o640)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.MkdirAll(app+"/empty", 0o755), os.Symlink("index.html", app+"/link"), job.restic(ctx, nil, nil, "init")); err != nil {
		t.Fatal(err)
	}
	save := func(at string) {
		if err := job.restic(ctx, nil, nil, "backup", "--tag", job.tag(), "--host", job.host(), "--time", at, sitePath("shop")); err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range []string{"2026-01-01 03:00:00", "2026-01-10 03:00:00", "2026-01-20 03:00:00"} {
		save(at)
	}
	list, err := job.snapshots(ctx)
	if err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}

	job.Snapshot, job.Path = list[0].ID, "."
	top, err := job.browse(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range top.Entries {
		names = append(names, e.Name)
	}
	if slices.Sort(names); !slices.Equal(names, []string{"-dash", "css", "empty", "index.html", "link"}) {
		t.Errorf("top folder: %q", names)
	}
	job.Path = "css"
	if sub, err := job.browse(ctx); err != nil || len(sub.Entries) != 2 {
		t.Errorf("css: %+v %v", sub, err)
	}
	for _, missing := range []string{"index.html", "nothing"} {
		job.Path = missing
		if _, err := job.browse(ctx); err == nil {
			t.Errorf("%s is listed like a folder", missing)
		}
	}

	for entry, want := range map[string]map[string]string{
		"index.html": {"app/index.html": "home"},
		"css":        {"app/css/": "", "app/css/a b.css": "style", "app/css/deep/": "", "app/css/deep/ü.css": "deep"},
		"css/deep":   {"app/css/deep/": "", "app/css/deep/ü.css": "deep"},
		"-dash":      {"app/-dash/": "", "app/-dash/x": "dash"},
		"empty":      {"app/empty/": ""},
	} {
		job.Path = entry
		var out bytes.Buffer
		if err := job.dumpEntry(ctx, &out); err != nil {
			t.Errorf("%s: %v", entry, err)
			continue
		}
		got := tarNames(t, &out)
		if len(got) != len(want) {
			t.Errorf("%s: %q", entry, got)
		}
		for name, content := range want {
			if have, ok := got[name]; !ok || have != content {
				t.Errorf("%s: %s is %q (%v)", entry, name, have, ok)
			}
		}
	}
	for _, refused := range []string{"link", "nothing"} {
		job.Path = refused
		if err := job.dumpEntry(ctx, io.Discard); err == nil {
			t.Errorf("%s was restored", refused)
		}
	}

	job.Keep = true
	kept, err := job.keep(ctx)
	if err != nil || kept == job.Snapshot {
		t.Fatal(kept, err)
	}
	if err := job.forget(ctx); err != nil {
		t.Fatal(err)
	}
	if list, err = job.snapshots(ctx); err != nil || len(list) != 2 || !list[0].Kept || list[0].ID != kept || list[1].Kept {
		t.Fatalf("after removing old ones: %+v %v", list, err)
	}
	job.Snapshot, job.Keep = kept, false
	if _, err := job.keep(ctx); err != nil {
		t.Fatal(err)
	}
	if err := job.forget(ctx); err != nil {
		t.Fatal(err)
	}
	if list, err = job.snapshots(ctx); err != nil || len(list) != 1 {
		t.Fatalf("the released one is still there: %+v %v", list, err)
	}
}
