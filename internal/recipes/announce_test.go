package recipes

import (
	"slices"
	"strings"
	"testing"

	catalogfiles "bulwarkcp/recipes"
)

func TestCheckWarning(t *testing.T) {
	for _, text := range []string{"Restart in {minutes} min!", "Neustart in 5 Minuten. Bis gleich (kurz)", "Перезапуск"} {
		if err := CheckWarning(text); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
	for _, text := range []string{
		"", " x", "/op me", "-rf", "hi @a", "§4red", `say "x"`, `a\b`, "two\nlines", "a\r", "a\u202eb", "{{text}}", strings.Repeat("a", 101),
	} {
		if CheckWarning(text) == nil {
			t.Errorf("%q was taken", text)
		}
	}
}

func TestAnnounceOfEveryGame(t *testing.T) {
	list, err := Load(catalogfiles.Files)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range list {
		if !r.Console.CanAnnounce() {
			continue
		}
		command, input, err := r.Console.Announce("Restart in 5; now")
		if err != nil {
			t.Fatal(r.ID, err)
		}
		if input == "" { // one argument, whatever is in it
			input = command[len(command)-1]
		}
		got[r.ID] = input
	}
	want := map[string]string{
		"factorio": "Restart in 5; now", "minecraft-bedrock": "say Restart in 5; now", "minecraft-java": "say Restart in 5; now",
		"palworld": "announce Restart in 5; now", "terraria": "say Restart in 5; now",
	}
	for id, line := range want {
		if got[id] != line {
			t.Errorf("%s: %q", id, got[id])
		}
	}
	if len(got) != len(want) {
		t.Error(got)
	}
}

func TestMinecraftPause(t *testing.T) {
	r, _, err := Find(catalogfiles.Files, "minecraft-java")
	if err != nil {
		t.Fatal(err)
	}
	for choice, want := range map[string]string{"": "", "keep": "", "on": `PAUSE_WHEN_EMPTY_SECONDS: "60"`, "off": `PAUSE_WHEN_EMPTY_SECONDS: "-1"`} {
		in := r.Example()
		if choice != "" {
			in.Values["pause_empty"] = choice
		}
		project, err := r.Render(in)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && strings.Contains(project.Compose, "PAUSE_WHEN") || want != "" && !strings.Contains(project.Compose, want) {
			t.Errorf("%q: %s", choice, project.Compose)
		}
	}
	if !slices.ContainsFunc(r.Fields, func(f Field) bool { return f.Name == "pause_empty" && f.Default == "keep" }) {
		t.Error("existing stacks must not change")
	}
}
