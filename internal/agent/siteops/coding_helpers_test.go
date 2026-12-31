package siteops

import (
	"flag"
	"os"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

var updateSkill = flag.Bool("update-skill", false, "rewrite the golden file")

var twoHelpers = ops.CodingHelpersSetIn{Workspace: "shop", Helpers: []ops.CodingHelper{
	{Name: "review", Tool: "codex", When: "Before a merge: --- \"quoted\" {{.Mark}} $(id)"}, {Name: "second-opinion", Tool: "claude-code", Model: "opus", When: "Bei schwierigen Entscheidungen"},
}}

func TestSkillOfHelpers(t *testing.T) {
	root := openRoot(t)
	for range 2 {
		if _, err := WriteHelpers(t.Context(), root, twoHelpers); err != nil {
			t.Fatal(err)
		}
	}
	const golden = "testdata/ask-helper.golden"
	for _, file := range skillFiles {
		text, err := root.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if *updateSkill {
			if err := os.WriteFile(golden, text, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if want, err := os.ReadFile(golden); err != nil || string(want) != string(text) {
			t.Errorf("%s differs, %v; run go test ./internal/agent/siteops -run Skill -update-skill and read the diff\n%s", file, err, text)
		}
		// Permissions could stand in the head, so nothing of a person does.
		if head := strings.SplitN(string(text), "\n---\n", 2)[0]; strings.Contains(head, "merge") || strings.Contains(head, "review`") {
			t.Error(head)
		}
	}
	if _, err := WriteHelpers(t.Context(), root, ops.CodingHelpersSetIn{Workspace: "shop"}); err != nil {
		t.Fatal(err)
	}
	for _, file := range skillFiles {
		if _, err := root.Lstat(strings.TrimSuffix(file, "/SKILL.md")); !os.IsNotExist(err) {
			t.Errorf("%s stays: %v", file, err)
		}
	}
}

// Nothing is written over a file of a person, and nothing outside of the home folder.
func TestSkillOfAPersonStays(t *testing.T) {
	outside := t.TempDir()
	for name, put := range map[string]func(*os.Root) error{
		"text":   func(r *os.Root) error { return r.WriteFile(skillFiles[1], []byte("mine"), 0o600) },
		"folder": func(r *os.Root) error { return r.Mkdir(skillFiles[1], 0o700) },
		"link":   func(r *os.Root) error { return r.Symlink(outside+"/SKILL.md", skillFiles[1]) },
	} {
		root := openRoot(t)
		if err := root.MkdirAll(".claude/skills/ask-helper", 0o700); err != nil {
			t.Fatal(err)
		}
		if err := put(root); err != nil {
			t.Fatal(err)
		}
		if _, err := WriteHelpers(t.Context(), root, twoHelpers); err == nil || !strings.Contains(err.Error(), "a skill of your own at ~/.claude/skills/ask-helper/SKILL.md") {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := root.Lstat(skillFiles[0]); !os.IsNotExist(err) {
			t.Errorf("%s: half of it was written: %v", name, err)
		}
		if _, err := WriteHelpers(t.Context(), root, ops.CodingHelpersSetIn{}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := root.Lstat(skillFiles[1]); err != nil {
			t.Errorf("the %s of a person is gone: %v", name, err)
		}
	}
	root := openRoot(t)
	if err := root.Symlink(outside, ".agents"); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteHelpers(t.Context(), root, twoHelpers); err == nil {
		t.Error("a link out of the home folder was followed")
	}
	if left, err := os.ReadDir(outside); err != nil || len(left) != 0 {
		t.Error(left, err)
	}
}
