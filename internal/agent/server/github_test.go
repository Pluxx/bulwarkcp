package server

import (
	"testing"
	"time"
)

func TestNewestVersionOnGithub(t *testing.T) {
	const old, late = `"2026-01-02T00:00:00Z"`, `"2026-01-09T00:00:00Z"`
	release := func(tag, more, at, file, changed string) string {
		return `{"tag_name": "` + tag + `", ` + more + `"published_at": ` + at + `, "assets": [{"name": "` + file + `", "digest": "sha256:` + tag + `", "updated_at": ` + changed + `}]}`
	}
	list := "[" + release("v1.9.0", "", old, "x", old) + "," + release("v1.10.0", "", old, "x", old) + "," + release("v1.11.0", "", late, "x", late) + "," +
		release("v1.12.0", "", old, "x", late) + "," + release("v1.13.0", `"prerelease": true, `, old, "x", old) + "," + release("v1.14.0", `"draft": true, `, old, "x", old) + "," +
		release("v1.15.0", "", old, "other", old) + "," + release("v1.16.0", "", old, "x", "null") + "," + release("v2.0.0/../x", "", old, "x", old) + "]"
	before := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	if version, sum, err := githubNewest([]byte(list), "x", before); err != nil || version != "1.10.0" || sum != "v1.10.0" {
		t.Error(version, sum, err)
	}
	for _, bad := range []string{`[]`, `{}`} {
		if version, _, err := githubNewest([]byte(bad), "x", before); err == nil {
			t.Error(bad, version)
		}
	}
}
