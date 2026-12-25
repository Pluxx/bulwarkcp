package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/panelupdate"
	"bulwarkcp/internal/store/db"
)

func updateState(t *testing.T) (write func(name string, v any)) {
	t.Helper()
	old := panelupdate.Dir
	panelupdate.Dir = t.TempDir()
	t.Cleanup(func() { panelupdate.Dir = old })
	return func(name string, v any) {
		raw, err := json.Marshal(v)
		if err == nil {
			err = os.WriteFile(filepath.Join(panelupdate.Dir, name), raw, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestAutoPanelUpdate(t *testing.T) {
	night := time.Date(2026, 12, 24, 5, 30, 0, 0, time.Local) // after 4:00 plus at most an hour
	offered := ops.PanelReleaseOut{Installed: "0.1.0", Repository: true, Offered: "0.2.0", Rollout: 100}
	with := func(change func(*ops.PanelReleaseOut)) ops.PanelReleaseOut { r := offered; change(&r); return r }
	security := with(func(r *ops.PanelReleaseOut) { r.Security = true })
	for _, c := range []struct {
		name    string
		release ops.PanelReleaseOut
		plan    *PanelPlan
		at      time.Time
		last    *panelupdate.Result
		tried   time.Duration
		busy    string
		since   time.Duration
		want    bool
	}{
		{name: "on by default", release: offered, want: true},
		{name: "switched off", release: offered, plan: &PanelPlan{false, 4}},
		{name: "other hour", release: offered, plan: &PanelPlan{true, 12}},
		{name: "at noon", release: offered, plan: &PanelPlan{true, 12}, at: night.Add(8 * time.Hour), want: true},
		{name: "past midnight", release: offered, plan: &PanelPlan{true, 23}, at: time.Date(2026, 12, 25, 0, 30, 0, 0, time.Local), want: true},
		{name: "by day", release: offered, at: night.Add(8 * time.Hour)},
		{name: "no repository", release: with(func(r *ops.PanelReleaseOut) { r.Repository = false })},
		{name: "nothing new", release: with(func(r *ops.PanelReleaseOut) { r.Offered = "" })},
		{name: "not rolled out", release: with(func(r *ops.PanelReleaseOut) { r.Rollout = 0 })},
		{name: "security ignores the rollout", release: with(func(r *ops.PanelReleaseOut) { r.Rollout, r.Security = 0, true }), want: true},
		{name: "failed here before", release: offered, last: &panelupdate.Result{To: "0.2.0", Outcome: panelupdate.RolledBack}},
		{name: "an older one failed", release: offered, last: &panelupdate.Result{To: "0.1.9", Outcome: panelupdate.RolledBack}, want: true},
		{name: "download failed yesterday", release: offered, last: &panelupdate.Result{To: "0.2.0", Outcome: panelupdate.Unchanged}, tried: 24 * time.Hour, want: true},
		{name: "tried already", release: offered, tried: time.Hour},
		{name: "a backup runs", release: offered, busy: "backup.run"},
		{name: "a site can't hold it up", release: offered, busy: "site.deploy", want: true},
		{name: "a security release waits for a backup", release: security, busy: "backup.run", since: 23 * time.Hour},
		{name: "but not forever", release: security, busy: "backup.run", since: 24 * time.Hour, want: true},
		{name: "a normal release does", release: offered, busy: "backup.run", since: 90 * 24 * time.Hour},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, write := newDeps(t), updateState(t)
			set := func(key, value string) {
				if err := d.Store.SetSetting(t.Context(), db.SetSettingParams{Key: key, Value: value}); err != nil {
					t.Fatal(err)
				}
			}
			if c.at.IsZero() {
				c.at = night
			}
			raw, _ := json.Marshal(PanelRelease{c.release, 1, c.at.Add(-c.since).Unix(), c.release.Offered})
			set(settingPanelRelease, string(raw))
			if c.plan != nil {
				if err := SetPanelPlan(t.Context(), d.Store, *c.plan); err != nil {
					t.Fatal(err)
				}
			}
			if c.last != nil {
				write(panelupdate.ResultFile, c.last)
			}
			if c.tried != 0 {
				set(settingPanelTried, strconv.FormatInt(c.at.Add(-c.tried).Unix(), 10))
			}
			if c.busy != "" {
				if _, err := Enqueue(t.Context(), d.Store.Queries, d.Box, Spec{Kind: c.busy, Args: struct{}{}}); err != nil {
					t.Fatal(err)
				}
				if _, err := d.Store.ClaimJob(t.Context(), time.Now().Unix()); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 { // the second look must not start another one
				if err := autoPanelUpdate(t.Context(), d, c.at); err != nil {
					t.Fatal(err)
				}
			}
			state, started := "queued", 0
			queued, err := d.Store.ListJobs(t.Context(), db.ListJobsParams{State: &state})
			for _, j := range queued {
				if j.Kind == "panel.update" {
					started++
				}
			}
			if err != nil || started > 1 || (started == 1) != c.want {
				t.Errorf("started %d times, %v", started, err)
			}
		})
	}
}

func TestRolloutSpreads(t *testing.T) {
	const servers = 2000
	early, both := 0, 0
	for i := range servers {
		id := strconv.Itoa(i)
		first := rolledOut(ops.PanelReleaseOut{Offered: "1.0.0", Rollout: 25}, id)
		if first && !rolledOut(ops.PanelReleaseOut{Offered: "1.0.0", Rollout: 50}, id) {
			t.Fatal("a server drops out when the share grows")
		}
		if first {
			early++
			if rolledOut(ops.PanelReleaseOut{Offered: "1.0.1", Rollout: 25}, id) {
				both++
			}
		}
	}
	if early < 400 || early > 600 {
		t.Errorf("%d of %d servers at 25%%", early, servers)
	}
	if both > early/2 {
		t.Errorf("the same servers are always first: %d of %d", both, early)
	}
}

func TestSecurityReleaseWaits(t *testing.T) {
	d, write := newDeps(t), updateState(t)
	now := time.Now()
	check := func(offered, problem string, security bool, since time.Duration) {
		t.Helper()
		r := PanelRelease{ops.PanelReleaseOut{Repository: true, Offered: offered, Security: security, Problem: problem}, 1, now.Add(-since).Unix(), offered}
		raw, _ := json.Marshal(r)
		if err := errors.Join(d.Store.SetSetting(t.Context(), db.SetSettingParams{Key: settingPanelRelease, Value: string(raw)}),
			reportIndex(t.Context(), d, r), warnOfWaitingRelease(t.Context(), d, now)); err != nil {
			t.Fatal(err)
		}
	}
	is := func(want ...string) {
		t.Helper()
		got := []string{}
		for _, a := range unresolved(t, d) {
			got = append(got, a.Key)
		}
		if !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	}
	check("0.2.0", "", false, 48*time.Hour)
	is()
	check("0.2.0", "", true, 23*time.Hour)
	is()
	check("0.2.0", "", true, 25*time.Hour)
	is(panelUpdateLate)
	check("0.2.1", "", true, time.Hour)
	is()
	check("", panelupdate.StaleIndex, false, 25*time.Hour)
	is(panelIndexBad)
	check("", "", false, 25*time.Hour)
	is()
	write(panelupdate.ResultFile, panelupdate.Result{To: "0.2.0", Outcome: panelupdate.Updated})
	check("0.2.0", "", true, 25*time.Hour)
	is()
}

func TestNextRelease(t *testing.T) {
	first := nextRelease(PanelRelease{}, ops.PanelReleaseOut{Offered: "0.2.0"}, 10)
	if first.Since != 10 || first.CheckedAt != 10 {
		t.Errorf("%+v", first)
	}
	if again := nextRelease(first, ops.PanelReleaseOut{Offered: "0.2.0"}, 20); again.Since != 10 || again.CheckedAt != 20 {
		t.Errorf("same version: %+v", again)
	}
	if other := nextRelease(first, ops.PanelReleaseOut{Offered: "0.3.0"}, 20); other.Since != 20 {
		t.Errorf("other version: %+v", other)
	}
	if bad := nextRelease(first, ops.PanelReleaseOut{Problem: panelupdate.StaleIndex}, 20); bad.CheckedAt != 10 || bad.Offered != "" {
		t.Errorf("unusable index: %+v", bad)
	} else if back := nextRelease(bad, ops.PanelReleaseOut{Offered: "0.2.0"}, 30); back.Since != 10 {
		t.Errorf("a bad index in between restarts the clock: %+v", back)
	}
}

func TestPingDoesNotWaitForAPlace(t *testing.T) {
	d := newDeps(t)
	started := make(chan struct{}, parallel)
	Handle("test.long", func(ctx context.Context, _ *Run, _ struct{}) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})
	t.Cleanup(func() { delete(handlers, "test.long") })
	add := func(kind string) int64 {
		id, err := Enqueue(t.Context(), d.Store.Queries, d.Box, Spec{Kind: kind, Args: struct{}{}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	for range parallel {
		add("test.long")
	}
	ctx, stop := context.WithCancel(t.Context())
	wakeups, done := make(chan struct{}, 1), make(chan error, 1)
	go func() { done <- (&Worker{Deps: d}).Run(ctx, wakeups) }()
	for range parallel {
		<-started
	}
	ping := add(PingKind)
	for range 150 { // more than one part of the list
		add("test.long")
	}
	wakeups <- struct{}{}
	state := ""
	for range 500 {
		job, err := d.Store.GetJob(t.Context(), ping)
		if err != nil {
			t.Fatal(err)
		}
		if state = job.State; state == "done" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	if err := <-done; err != nil || state != "done" {
		t.Errorf("the ping is %q, %v", state, err)
	}
}

func TestReportPanelUpdate(t *testing.T) {
	d := newDeps(t)
	report := func(outcome, reason string) {
		t.Helper()
		if err := ReportPanelUpdate(t.Context(), d, panelupdate.Result{From: "0.1.0", To: "0.2.0", Outcome: outcome, Reason: reason, FinishedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		outcome, key, severity string
	}{
		{panelupdate.Unchanged, panelUpdateBad, "warning"}, {panelupdate.RolledBack, panelUpdateBad, "warning"},
		{panelupdate.Broken, panelUpdateBad, "critical"}, {panelupdate.Updated, panelUpdateDone, "info"},
	} {
		report(c.outcome, "no space")
		open := unresolved(t, d)
		if len(open) != 1 || open[0].Key != c.key || open[0].Severity != c.severity {
			t.Errorf("%s: %+v", c.outcome, open)
		}
	}
	if a := panelUpdateAlert(panelupdate.Result{Outcome: panelupdate.RolledBack, Blocked: true}); a.Severity != "critical" {
		t.Errorf("%+v", a)
	}
	entries, err := d.Store.ListAudit(t.Context(), db.ListAuditParams{Q: "panel-update"})
	if err != nil || len(entries) != 4 || entries[0].Ok != 1 || entries[1].Ok != 0 || entries[0].Target != "0.2.0" {
		t.Errorf("%+v, %v", entries, err)
	}
}
