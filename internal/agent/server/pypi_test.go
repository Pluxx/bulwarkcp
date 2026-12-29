package server

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestNewestVersionOnPyPI(t *testing.T) {
	list := `{"releases": {
		"1.9.0": [{"upload_time_iso_8601": "2026-01-01T00:00:00.5Z"}],
		"1.10.0": [{"upload_time_iso_8601": "2026-01-02T00:00:00Z"}],
		"1.11.0": [{"upload_time_iso_8601": "2026-01-02T00:00:00Z"}, {"upload_time_iso_8601": "2026-01-09T00:00:00Z"}],
		"1.12.0": [{"upload_time_iso_8601": "2026-01-02T00:00:00Z", "yanked": true}],
		"1.13.0": [], "1.14.0": [{}], "2.0.0rc1": [{"upload_time_iso_8601": "2026-01-02T00:00:00Z"}]}}`
	before := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	if got, err := pypiNewest([]byte(list), before); err != nil || got != "1.10.0" {
		t.Error(got, err)
	}
	for _, bad := range []string{`{}`, `[]`, `{"releases": {"1.0.0": [{}]}`} {
		if got, err := pypiNewest([]byte(bad), before); err == nil {
			t.Error(bad, got)
		}
	}
}

func TestGiveToRootStaysInTheFolder(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
	outside, dir := t.TempDir()+"/file", t.TempDir()
	if err := os.WriteFile(outside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(outside, 1234, 1234); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir+"/link"); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.WriteFile(dir+"/lock", nil, 0o600), os.Chmod(dir+"/lock", 0o666)); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := giveToRoot(root); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(outside); err != nil || statOf(st).Uid != 1234 {
		t.Error("the target of a link changed its owner", err)
	}
	if st, err := os.Stat(dir + "/lock"); err != nil || st.Mode().Perm() != 0o644 {
		t.Error("others can still write", st, err)
	}
}
