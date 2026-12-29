package coding

import (
	"strings"
	"testing"
)

// The console script splits commands at spaces, and the unit file knows only programs of root.
func TestTools(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range Tools {
		if seen[tool.ID] || tool.Name == "" || len(tool.Command) == 0 {
			t.Errorf("%+v", tool)
		}
		seen[tool.ID] = true
		for _, command := range [][]string{tool.Command, tool.Continue} {
			if strings.ContainsAny(strings.Join(command, ""), " \t\n*?[$'\"\\") {
				t.Errorf("%s: the shell would change %q", tool.ID, command)
			}
		}
	}
	if _, found := Find("nothing"); found || !seen[Shell] {
		t.Error("find")
	}
}

func TestLimits(t *testing.T) {
	for total, want := range map[int]Limits{
		7931:  {All: 3965, High: 1486, Max: 1982, Reserve: 1486, Awake: 2},
		1900:  {All: 950, High: 356, Max: 475, Reserve: 356, Awake: 2},
		64000: {All: 32000, High: 3072, Max: 4096, Reserve: 3072, Awake: 7},
	} {
		if got := LimitsFor(total); got != want {
			t.Errorf("%d MB: %+v", total, got)
		}
	}
}
