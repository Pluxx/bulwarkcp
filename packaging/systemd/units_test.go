// Package systemd only holds the test of the units in this folder. Units that the agent renders have golden files in internal/render.
package systemd

import (
	"bytes"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden file")

const goldenFile = "testdata/sandbox.golden"

// operational lines say when and how long a unit runs, not what it may reach. Any other line of a unit counts, also one that this
// test has never seen: an added ReadWritePaths= weakens a sandbox as much as a dropped ProtectSystem=.
var operational = map[string]bool{
	"Type": true, "Restart": true, "RestartSec": true, "RestartSteps": true, "RestartMaxDelaySec": true, "TimeoutStopSec": true,
	"TimeoutAbortSec": true, "WatchdogSec": true, "RemainAfterExit": true, "Environment": true, "OOMScoreAdjust": true,
	"LogRateLimitIntervalSec": true, "LogRateLimitBurst": true,
}

// unit has the values of each line in their order: "@service" and then "~@privileged" is not the same as the other way round.
type unit map[string][]string

// parse returns the lines that count. systemd ignores a line in the wrong section, so that one is missing here, too.
func parse(text string) (unit, error) {
	u, section := unit{}, ""
	for number, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasSuffix(line, `\`) {
			return nil, fmt.Errorf("line %d goes on in the next one, which this test doesn't read", number+1)
		}
		if line[0] == '[' {
			section = line
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("line %d has no =", number+1)
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if (section == "[Service]" || section == "[Socket]") && !operational[key] {
			u[key] = append(u[key], value)
		}
	}
	return u, nil
}

// differences names what a unit lost, gained or changed since the stored state.
func differences(name string, stored, now unit) []string {
	var out []string
	keys := slices.Collect(maps.Keys(stored))
	for key := range now {
		if _, ok := stored[key]; !ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		before, after := stored[key], now[key]
		switch {
		case slices.Equal(before, after):
		case len(after) == 0:
			out = append(out, fmt.Sprintf("%s: %s=%s is gone", name, key, strings.Join(before, " | ")))
		case len(before) == 0:
			out = append(out, fmt.Sprintf("%s: %s=%s is new", name, key, strings.Join(after, " | ")))
		default:
			out = append(out, fmt.Sprintf("%s: %s=%s was %s", name, key, strings.Join(after, " | "), strings.Join(before, " | ")))
		}
	}
	return out
}

// write has one block per unit. A unit without any line that counts still has its block, so that a new unit can't come unseen.
func write(units map[string]unit) []byte {
	var b bytes.Buffer
	b.WriteString("; What the units of the package may do. Written by: go test ./packaging/systemd -update\n")
	for _, name := range slices.Sorted(maps.Keys(units)) {
		fmt.Fprintf(&b, "\n;; %s\n[Service]\n", name)
		for _, key := range slices.Sorted(maps.Keys(units[name])) {
			for _, value := range units[name][key] {
				fmt.Fprintf(&b, "%s=%s\n", key, value)
			}
		}
	}
	return b.Bytes()
}

func readGolden(text string) (map[string]unit, error) {
	units := map[string]unit{}
	for _, block := range strings.Split(text, "\n;; ")[1:] {
		name, lines, _ := strings.Cut(block, "\n")
		u, err := parse(lines)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		units[name] = u
	}
	return units, nil
}

func readUnits(t *testing.T) map[string]unit {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	units := map[string]unit{}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) == ".go" {
			continue
		}
		text, err := os.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		if units[entry.Name()], err = parse(string(text)); err != nil {
			t.Fatalf("%s: %v", entry.Name(), err)
		}
	}
	return units
}

func TestSandboxOfThePackage(t *testing.T) {
	units := readUnits(t)
	if *update {
		if err := os.WriteFile(goldenFile, write(units), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	text, err := os.ReadFile(goldenFile)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := readGolden(string(text))
	if err != nil {
		t.Fatal(err)
	}
	for name := range stored {
		if units[name] == nil {
			t.Errorf("%s is gone", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(units)) {
		if stored[name] == nil {
			t.Errorf("%s is new", name)
			continue
		}
		for _, difference := range differences(name, stored[name], units[name]) {
			t.Error(difference)
		}
	}
	if t.Failed() {
		t.Log("If this is meant: go test ./packaging/systemd -update, and say in the commit why the unit needs it")
	}
}

func TestWeakenedUnitsAreNoticed(t *testing.T) {
	const good = "[Service]\nRestart=always\nProtectClock=yes\nSystemCallFilter=@system-service\nSystemCallFilter=~@privileged\nCapabilityBoundingSet=\n"
	stored, err := parse(good)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ from, to, want string }{
		"same":              {"", "", ""},
		"only operational":  {"Restart=always", "Restart=no", ""},
		"spaces":            {"ProtectClock=yes", " ProtectClock = yes ", ""},
		"dropped":           {"ProtectClock=yes\n", "", "x: ProtectClock=yes is gone"},
		"commented out":     {"ProtectClock", "#ProtectClock", "x: ProtectClock=yes is gone"},
		"weakened":          {"ProtectClock=yes", "ProtectClock=no", "x: ProtectClock=no was yes"},
		"misspelled":        {"ProtectClock", "ProtectClocks", "x: ProtectClock=yes is gone\nx: ProtectClocks=yes is new"},
		"set twice":         {"ProtectClock=yes", "ProtectClock=yes\nProtectClock=no", "x: ProtectClock=yes | no was yes"},
		"wrong section":     {"ProtectClock=yes\n", "[Unit]\nProtectClock=yes\n[Service]\n", "x: ProtectClock=yes is gone"},
		"list emptied":      {"~@privileged\n", "~@privileged\nSystemCallFilter=\n", "x: SystemCallFilter=@system-service | ~@privileged |  was @system-service | ~@privileged"},
		"no capability set": {"CapabilityBoundingSet=\n", "", "x: CapabilityBoundingSet= is gone"},
		"new way out":       {"[Service]\n", "[Service]\nReadWritePaths=/etc\n", "x: ReadWritePaths=/etc is new"},
	} {
		t.Run(name, func(t *testing.T) {
			now, err := parse(strings.Replace(good, c.from, c.to, 1))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(differences("x", stored, now), "\n"); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	for _, bad := range []string{"[Service]\nSystemCallFilter=@a \\\n@b", "[Service]\nnonsense"} {
		if _, err := parse(bad); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}
