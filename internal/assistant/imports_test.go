package assistant

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	root   = "../.."
	module = "bulwarkcp/"
)

// importsOf follows the imports of a package inside this module and returns all others that it reaches.
func importsOf(t *testing.T, path string, seen map[string]bool) {
	t.Helper()
	if seen[path] {
		return
	}
	seen[path] = true
	rel, ours := strings.CutPrefix(path, module)
	if !ours {
		return
	}
	files, err := filepath.Glob(filepath.Join(root, rel, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("%s: no files, %v", path, err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range parsed.Imports {
			next, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			importsOf(t, next, seen)
		}
	}
}

// Everything that talks to a provider belongs to the LLM Module (ADR 029).
func TestThePanelHasNoProviderCode(t *testing.T) {
	programs, err := os.ReadDir(filepath.Join(root, "cmd"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, p := range programs {
		if strings.HasPrefix(p.Name(), "bulwarkcp-pack-") {
			continue
		}
		checked++
		seen := map[string]bool{}
		importsOf(t, module+"cmd/"+p.Name(), seen)
		for path := range seen {
			if strings.HasPrefix(path, module+"internal/packs/") && path != module+"internal/packs/protocol" || strings.Contains(path, "anthropic") {
				t.Errorf("%s imports %s", p.Name(), path)
			}
		}
	}
	if checked < 5 {
		t.Errorf("only %d programs", checked)
	}
	seen := map[string]bool{}
	importsOf(t, module+"cmd/bulwarkcp-pack-llm", seen)
	if !seen["github.com/anthropics/anthropic-sdk-go/v2"] {
		t.Error("the check doesn't find the SDK where it is")
	}
}
