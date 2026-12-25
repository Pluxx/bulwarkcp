package kernel

import (
	"strings"
	"testing"
)

func TestHugePages(t *testing.T) {
	for _, on := range []bool{true, false} {
		if got := savesMemory(HugePagesConfig(on)); got == nil || *got != on {
			t.Errorf("%v is read back as %v", on, got)
		}
	}
	if _, own, _ := strings.Cut(HugePagesConfig(true), "\n"); savesMemory(own) != nil {
		t.Error("a file that somebody took over still counts as ours")
	}
	for _, c := range []struct {
		state, line string
		want        bool
	}{
		{"[always] madvise never\n", "root=/dev/sda2 ro", true},
		{"always [madvise] never\n", "root=/dev/sda2 ro", false},
		{"always madvise [never]\n", "", false},
		{"[always] madvise never\n", "ro transparent_hugepage=always", false},
	} {
		if got := WantsHugePages(c.state, c.line); got != c.want {
			t.Errorf("%q with %q: %v", c.state, c.line, got)
		}
	}
}
