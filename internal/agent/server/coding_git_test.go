package server

import (
	"reflect"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestGitStatus(t *testing.T) {
	const ids = "100644 100644 100644 aaaa bbbb "
	text := "# branch.oid abc\x00# branch.head main\x00# branch.upstream origin/main\x00# branch.ab +2 -1\x00" +
		"1 .M N... " + ids + "src/a b.js\x00" + "1 A. N... " + ids + "added\x00" + "1 .D N... " + ids + "gone\x00" +
		"u UU N... 100644 100644 100644 100644 a b c both\x00" + "? new folder/\x00" + "? bad\nname\x00" + "1 short\x00"
	want := ops.CodingGitStatusOut{Branch: "main", Upstream: "origin/main", Ahead: 2, Behind: 1, More: true, Changes: []ops.GitChange{
		{Path: "src/a b.js", Kind: "changed"}, {Path: "added", Kind: "added"}, {Path: "gone", Kind: "deleted"}, {Path: "both", Kind: "conflict"}, {Path: "new folder/", Kind: "new"},
	}}
	if got := gitStatus(text); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	if got := gitStatus("1 D. N... " + ids + "a\x00? a\x00").Changes; !reflect.DeepEqual(got, []ops.GitChange{{Path: "a", Kind: "changed"}}) {
		t.Errorf("taken out of Git: %+v", got)
	}
	if got := gitStatus("# branch.oid (initial)\x00# branch.head main\x00"); !got.Empty || len(got.Changes) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestGitPoints(t *testing.T) {
	got := gitPoints("30 31 start\n20 21 hand\nx 1 hand\n5 6 <b>\n-1 2 back\n7 8\n")
	if want := []ops.GitPoint{{Number: 30, At: 31, Reason: "start"}, {Number: 20, At: 21, Reason: "hand"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestMissingPerson(t *testing.T) {
	for settings, want := range map[string]int{"": 4, "user.email a@b\n": 2, "user.name A\n": 2, "user.email a@b\nuser.name A\n": 0} {
		if got := missingPerson(settings, "demo"); len(got) != want {
			t.Errorf("%q: %q", settings, got)
		}
	}
}
