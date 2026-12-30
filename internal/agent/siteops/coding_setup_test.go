package siteops

import (
	"os"
	"reflect"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestVariables(t *testing.T) {
	root := openRoot(t)
	for _, value := range []string{"old", "new"} {
		if _, err := SetVariable(t.Context(), root, ops.CodingVariableSetIn{Name: "API_KEY", Value: value}); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.Symlink("/etc/passwd", ".variables/LINK"); err != nil {
		t.Fatal(err)
	}
	if got, err := ListVariables(t.Context(), root, ops.CodingVariableListIn{}); err != nil || !reflect.DeepEqual(got.Names, []string{"API_KEY"}) {
		t.Errorf("%v %v", got, err)
	}
	st, err := root.Stat(".variables/API_KEY")
	if text, readErr := root.ReadFile(".variables/API_KEY"); err != nil || readErr != nil || string(text) != "new" || st.Mode().Perm() != 0o600 {
		t.Errorf("%q %v %v", text, st, err)
	}
	if _, err := DeleteVariable(t.Context(), root, ops.CodingVariableDeleteIn{Name: "API_KEY"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := ListVariables(t.Context(), root, ops.CodingVariableListIn{}); len(got.Names) != 0 {
		t.Error(got)
	}
}

func TestInstructions(t *testing.T) {
	root := openRoot(t)
	if err := root.Mkdir(".codex", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(".codex/AGENTS.md", []byte("my own"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteInstructions(t.Context(), root, ops.CodingInstructionsSetIn{Text: "Use tabs."}); err != nil {
		t.Fatal(err)
	}
	for tool, link := range instructionLinks {
		want := "Use tabs."
		if tool == "codex" {
			want = "my own"
		}
		if text, err := root.ReadFile(link); err != nil || string(text) != want {
			t.Errorf("%s: %q %v", tool, text, err)
		}
	}
	if got, err := ReadInstructions(t.Context(), root, ops.CodingInstructionsIn{}); err != nil || got.Text != "Use tabs." || !reflect.DeepEqual(got.Own, []string{"codex"}) {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := WriteInstructions(t.Context(), root, ops.CodingInstructionsSetIn{}); err != nil {
		t.Fatal(err)
	}
	for tool, link := range instructionLinks {
		if _, err := root.Lstat(link); os.IsNotExist(err) == (tool == "codex") {
			t.Errorf("%s after removing: %v", tool, err)
		}
	}
}

func openRoot(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}
