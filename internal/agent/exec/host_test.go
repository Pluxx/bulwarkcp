package exec

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUnitArgsKeepSecretsOut(t *testing.T) {
	for _, c := range []struct {
		env, prop string
		ok        bool
	}{
		{"DEBIAN_FRONTEND=noninteractive", "MemoryMax=1G", true},
		{"HOME=/srv", "EnvironmentFile=-/etc/bulwarkcp/env/a.env", true},
		{"HOME=/srv", "LoadCredential=key:/etc/bulwarkcp/key", true},
		{"RESTIC_PASSWORD=s3cret", "", false},
		{"MYSQL_PWD=s3cret", "", false},
		{"home=s3cret", "", false},
		{"HOME", "", false},
		{"=s3cret", "", false},
		{"", "Environment=TOKEN=s3cret", false},
		{"", "environment =TOKEN=s3cret", false},
		{"", "SetCredential=token:s3cret", false},
		{"", "PassEnvironment=TOKEN", false},
	} {
		cmd, props := Cmd{Bin: Restic, Args: []string{"$HOME"}}, []string(nil)
		if c.env != "" {
			cmd.Env = []string{c.env}
		}
		if c.prop != "" {
			props = []string{c.prop}
		}
		args, err := unitArgs("x.service", cmd, props)
		if (err == nil) != c.ok {
			t.Errorf("%q %q: %v", c.env, c.prop, err)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("the error shows the value: %v", err)
		}
		_, value, _ := strings.Cut(c.env, "=")
		if c.ok && slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, value) }) {
			t.Errorf("the value is on the command line: %q", args)
		}
	}
}

func TestEndState(t *testing.T) {
	for text, want := range map[string]endState{
		"ActiveState=inactive\nJob=12\nExecMainStatus=0\n":   {running: true}, // created, but not started yet
		"ActiveState=activating\nJob=12\nExecMainStatus=0\n": {running: true},
		"ActiveState=inactive\nJob=\nExecMainStatus=0\n":     {},
		"ActiveState=inactive\nExecMainStatus=0\n":           {},
		"ActiveState=failed\nJob=\nExecMainStatus=100\n":     {failed: true, code: 100},
	} {
		if got, err := parseEndState(text); err != nil || got != want {
			t.Errorf("%q: %+v %v", text, got, err)
		}
	}
	if _, err := parseEndState("Job=\n"); err == nil {
		t.Error("no answer counts as finished")
	}
}

func TestLogTail(t *testing.T) {
	file := filepath.Join(t.TempDir(), "log")
	var lines []string
	tail := &logTail{file: file, to: &limited{line: func(s string) { lines = append(lines, s) }}}
	tail.copy() // no file yet
	for _, text := range []string{"one\ntw", "one\ntwo\n", "one\ntwo\n"} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		tail.copy()
	}
	if !slices.Equal(lines, []string{"one", "two"}) {
		t.Errorf("%q", lines)
	}
}

func TestOneUnitAtATime(t *testing.T) {
	endLogDir = t.TempDir() + "/"
	unlock, err := PackageUnit.lock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := PackageUnit.lock(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second caller gets in: %v", err)
	}
	unlock()
	again, err := PackageUnit.lock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	again()
}
