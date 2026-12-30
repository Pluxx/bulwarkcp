package main

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

func answers(lines string) *prompter {
	return &prompter{in: bufio.NewReader(strings.NewReader(lines)), out: io.Discard}
}

func TestStorageAnswers(t *testing.T) {
	for name, c := range map[string]struct {
		repository, input string
		env               map[string]string
		fails             bool
	}{
		"s3":               {"", "s3:https://s3.example.com/bucket\nid\nkey\n\n", map[string]string{"AWS_ACCESS_KEY_ID": "id", "AWS_SECRET_ACCESS_KEY": "key"}, false},
		"s3 with a region": {"s3:https://s3.example.com/bucket", "id\nkey\neu-central-1\n", map[string]string{"AWS_ACCESS_KEY_ID": "id", "AWS_SECRET_ACCESS_KEY": "key", "AWS_DEFAULT_REGION": "eu-central-1"}, false},
		"s3 without a key": {"s3:https://s3.example.com/bucket", "id\n\n\n", nil, true},
		"rest, open":       {"rest:https://b.example.com/x", "\n", nil, false},
		"rest":             {"rest:https://b.example.com/x", "me\nsecret\n", map[string]string{"RESTIC_REST_USERNAME": "me", "RESTIC_REST_PASSWORD": "secret"}, false},
		"local":            {"local:main", "", nil, false},
		"cloud":            {"gdrive:backups", "", nil, true},
		"a path":           {"local:../../etc", "", nil, true},
		"a program":        {"sftp:host:/x", "", nil, true},
		"cut off":          {"b2:bucket:x", "id\n", nil, true},
		"nothing":          {"", "", nil, true},
	} {
		place, err := answers(c.input).storage(c.repository)
		if (err != nil) != c.fails {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !c.fails && len(place.Env) != len(c.env) {
			t.Errorf("%s: %d values", name, len(place.Env))
		}
		for _, e := range place.Env {
			if !c.fails && c.env[e.Name] != e.Value {
				t.Errorf("%s: %s is %q", name, e.Name, e.Value)
			}
		}
	}
}

func TestLongAnswersEnd(t *testing.T) {
	if _, err := answers(strings.Repeat("x", 1<<20)).line("Password"); err == nil {
		t.Fatal("no limit")
	}
}

func TestPickSnapshot(t *testing.T) {
	list := []ops.Snapshot{{ID: "aabb01"}, {ID: "aabb02"}, {ID: "cc03"}}
	for wanted, want := range map[string]string{"": "aabb01", "cc": "cc03", "aabb02": "aabb02", "aabb": "", "dd": ""} {
		got, err := pickSnapshot(list, wanted)
		if got.ID != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q %v", wanted, got.ID, err)
		}
	}
}

func TestUnwatchedRestoreTakesOnlyAClearNewest(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	at := func(hours time.Duration, host string) ops.Snapshot {
		return ops.Snapshot{ID: "aabbccddee", Time: now.Add(-hours * time.Hour).Format(time.RFC3339), Host: host}
	}
	for name, c := range map[string]struct {
		list  []ops.Snapshot
		fails bool
	}{
		"fresh":                  {[]ops.Snapshot{at(10, "a"), at(34, "a"), at(90, "a")}, false},
		"old":                    {[]ops.Snapshot{at(49, "a")}, true},
		"two panels":             {[]ops.Snapshot{at(10, "a"), at(34, "b")}, true},
		"another one, long gone": {[]ops.Snapshot{at(10, "a"), at(90, "b")}, false},
		"no time":                {[]ops.Snapshot{{ID: "aabbccddee"}}, true},
	} {
		if err := clearlyNewest(c.list, now); (err != nil) != c.fails {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRestoreTakesNoPasswordArgument(t *testing.T) {
	err := restorePanel([]string{"--repository", "local:main", "hunter2"})
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatal(err)
	}
}

func TestRestoreWaitsForRunningWork(t *testing.T) {
	if err := refuseWork("\n"); err != nil {
		t.Error(err)
	}
	if err := refuseWork("Restore a backup of shop\n"); !errors.Is(err, errWork) || !strings.Contains(err.Error(), "Restore a backup of shop") {
		t.Error(err)
	}
}
