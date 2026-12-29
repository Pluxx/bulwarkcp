package validate

import (
	"strings"
	"testing"
)

func TestPanelRepository(t *testing.T) {
	for target, want := range map[string]string{
		"local:main":                              "local:main/panel",
		"s3:https://s3.example.com/bucket":        "s3:https://s3.example.com/bucket/panel",
		"s3:https://s3.example.com/bucket/a/b/":   "s3:https://s3.example.com/bucket/a/b/panel",
		"b2:bucket":                               "b2:bucket:panel",
		"b2:bucket:":                              "b2:bucket:panel",
		"b2:bucket:a/b":                           "b2:bucket:a/b/panel",
		"gdrive:Bulwark CP":                       "gdrive:Bulwark CP/panel",
		"sftp://me@b.example.com:23/a/":           "sftp://me@b.example.com:23/a/panel",
		"rest:https://b.example.com":              "rest:https://b.example.com/panel",
		"rest:https://b.example.com/me/":          "rest:https://b.example.com/me/panel",
		"rest:https://b.example.com:8000/me/site": "rest:https://b.example.com:8000/me/site-panel",
	} {
		if got := PanelRepository(target); got != want {
			t.Errorf("%s: %s instead of %s", target, got, want)
		}
	}
}

func TestPanelRepositoryClash(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"s3:https://s3.example.com/x", "s3:https://s3.example.com/x/panel", true},
		{"s3:https://s3.example.com/x", "s3:https://S3.Example.com:443/x//panel/deep/", true},
		{"rest:https://b.example.com/me/a", "rest:https://b.example.com/me/a-panel", true},
		{"b2:bucket:a", "b2:bucket:a/panel", true},
		{"onedrive:Backups", "onedrive:backups/Panel", true},
		{"sftp://me@b.example.com/a", "sftp://me@B.example.com/a/panel", true},
		{"local:main", "local:panel", false},
		{"s3:https://s3.example.com/x", "s3:https://s3.example.com/x", false},
		{"s3:https://s3.example.com/x", "s3:https://s3.example.com/x/panels", false},
		{"s3:https://s3.example.com/x", "s3:https://other.example.com/x/panel", false},
	} {
		if PanelRepositoryClash(c.a, c.b) != c.want || PanelRepositoryClash(c.b, c.a) != c.want {
			t.Errorf("%s and %s: not %v", c.a, c.b, c.want)
		}
	}
}

func TestPanelBackupPassword(t *testing.T) {
	for s, ok := range map[string]bool{
		"correct horse": true, "short": false, " correct horse": false, "correct\nhorse battery": false, strings.Repeat("x", 513): false,
	} {
		if (PanelBackupPassword(s) == nil) != ok {
			t.Errorf("%q: not %v", s, ok)
		}
	}
}

func TestBackupHost(t *testing.T) {
	for s, ok := range map[string]bool{"bulwarkcp": true, "bulwarkcp-0a1b2c3d": true, "bulwarkcp-0A1B2C3D": false, "--tag": false, "bulwarkcp\n": false, "x": false} {
		if (BackupHost(s) == nil) != ok {
			t.Errorf("%q: not %v", s, ok)
		}
	}
}
