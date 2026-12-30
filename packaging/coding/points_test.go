package coding

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// An empty repository inside the project once kept every restore point from being made.
func TestPointsWithAnEmptyRepositoryInside(t *testing.T) {
	script, err := filepath.Abs("points")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	run := func(name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "HOME="+dir+"/.git", "LC_ALL=C")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(name string, args ...string) string {
		t.Helper()
		out, err := run(name, args...)
		if err != nil {
			t.Fatalf("%s %v: %s", name, args, out)
		}
		return out
	}
	write := func(name, text string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	must("git", "init", "-q", ".")
	must("git", "init", "-q", "inner")
	write("inner/f", "stays", 0o600)
	write("a", "old", 0o600)
	must(script, "create", "hand")
	point, _, _ := strings.Cut(must(script, "list"), " ")
	write("a", "new", 0o600)
	must(script, "restore", point)
	for name, want := range map[string]string{"a": "old", "inner/f": "stays"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	if os.Getuid() == 0 {
		return // can read everything
	}
	write("closed", "x", 0)
	if out, err := run(script, "create", "hand"); err == nil || !strings.Contains(out, "could not be read") {
		t.Errorf("a file is missing in the point, and nobody is told: %s", out)
	}
}
