package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPackageState(t *testing.T) {
	dir := t.TempDir()
	patterns := []string{dir + "/status", dir + "/lists", dir + "/lists/*"}
	if packageState(patterns) != "" {
		t.Error("a state without files, which would keep an answer forever")
	}
	write := func(name, text string) {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("status", "a")
	last := packageState(patterns)
	if last == "" || packageState(patterns) != last {
		t.Error("the state changes by itself")
	}
	for name, change := range map[string]func(){
		"a new list": func() { write("lists/debian", "1") },
		"same size, other time": func() {
			if err := os.Chtimes(dir+"/status", time.Time{}, time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		change()
		if now := packageState(patterns); now == last {
			t.Errorf("%s changes nothing", name)
		} else {
			last = now
		}
	}
}
