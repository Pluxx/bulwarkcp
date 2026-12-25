package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShutdownPlan(t *testing.T) {
	for name, c := range map[string]struct {
		text string // "" for no file
		at   int64
		fail bool
	}{
		"none":     {"", 0, false},
		"restart":  {"USEC=1766545200000000\nWARN_WALL=1\nMODE=reboot\n", 1766545200, false},
		"poweroff": {"USEC=1766545200000000\nWARN_WALL=1\nMODE=poweroff\n", 0, false},
		"dry run":  {"USEC=1766545200000000\nMODE=dry-reboot\n", 0, false},
		"no time":  {"MODE=reboot\n", 0, false},
		"broken":   {"USEC=soon\nMODE=reboot\n", 0, true},
	} {
		file := filepath.Join(t.TempDir(), "scheduled")
		if c.text != "" {
			if err := os.WriteFile(file, []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		plan, err := readShutdownPlan(file)
		if (err != nil) != c.fail || err == nil && plan.rebootAt() != c.at {
			t.Errorf("%s: %+v, %v", name, plan, err)
		}
	}
}
