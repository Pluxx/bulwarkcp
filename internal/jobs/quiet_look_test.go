package jobs

import (
	"errors"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

func TestQuietLook(t *testing.T) {
	r, agent := newRun(t)
	waiting := []ops.Package{{Name: "nginx", Current: "1", Candidate: "2"}}
	var down error
	agent.on("package.list", func(map[string]any) (any, error) { return ops.PackageListOut{Packages: waiting}, down })
	agent.on("software.versions", func(map[string]any) (any, error) { return ops.SoftwareVersionsOut{}, nil })
	var panel ops.PanelReleaseOut
	agent.on("panel.release", func(map[string]any) (any, error) { return panel, nil })
	due := func() bool {
		t.Helper()
		is, err := new(quietLook).due(t.Context(), r.Deps)
		if err != nil {
			t.Fatal(err)
		}
		return is
	}
	if due() {
		t.Error("looks before the first job did")
	}
	if _, err := countUpdates(t.Context(), r, true); err != nil {
		t.Fatal(err)
	}
	if due() {
		t.Error("looks again right away")
	}
	// look runs with a last look long ago and tells whether that started a job.
	var l quietLook
	look := func() bool {
		t.Helper()
		if _, err := r.Store.DB.ExecContext(t.Context(), "DELETE FROM jobs WHERE state != 'running'"); err != nil {
			t.Fatal(err)
		}
		if err := r.Store.TouchUpdates(t.Context(), time.Now().Add(-time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
		if !due() {
			t.Error("not due after an hour")
		}
		if err := l.run(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
		if again, _ := l.due(t.Context(), r.Deps); again {
			t.Error("tries again right away")
		}
		var jobs int
		if err := r.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM jobs WHERE kind = 'system.updates'").Scan(&jobs); err != nil {
			t.Fatal(err)
		}
		return jobs > 0
	}
	if look() || due() {
		t.Error("nothing is new, but there is a job or no note of the look")
	}
	if u, err := PendingUpdates(t.Context(), r.Store); err != nil || u.All != 1 {
		t.Errorf("the numbers are gone: %+v %v", u, err)
	}
	down = errors.New("no network")
	if look() {
		t.Error("a job without an answer")
	}
	down, waiting[0].Candidate = nil, "3"
	if !look() {
		t.Error("no job for a new version")
	}
	if look() {
		t.Error("a second job for the same, after one that failed")
	}
	waiting[0].Candidate, panel.Offered = "2", "9.9.9"
	if !look() {
		t.Error("no job for a new version of the panel")
	}
}
