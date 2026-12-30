package jobs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/notify"
	"bulwarkcp/internal/store/db"
)

func newChannel(t *testing.T, d *Deps) {
	t.Helper()
	id, err := d.Store.CreateChannel(t.Context(), db.CreateChannelParams{Name: "mail", Kind: "webhook", ConfigEnc: []byte{}, MinSeverity: "info", Enabled: 1})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := d.Box.SealJSON(ChannelLabel(id), notify.Config{"url": "x"})
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, d, "UPDATE channels SET config_enc = ? WHERE id = ?", sealed, id)
}

func jobsIn(t *testing.T, d *Deps, state string) (rows []db.Job) {
	t.Helper()
	rows, err := d.Store.ListJobs(t.Context(), db.ListJobsParams{State: &state})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func enqueued(t *testing.T, r *Run, s Spec) int64 {
	t.Helper()
	id, err := Enqueue(t.Context(), r.Store.Queries, r.Box, s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestStartAfterAKill(t *testing.T) {
	r, _ := newRun(t)
	newChannel(t, r.Deps)
	pushed, half, fine := newSite(t, r, "pushed"), newSite(t, r, "half"), newSite(t, r, "fine")
	execSQL(t, r.Deps, "UPDATE sites SET state = 'pending' WHERE id = ?", half.ID)
	database := newDatabase(t, r, fine, "fine", DatabaseCreating)
	alert, err := r.Store.CreateAlert(t.Context(), db.CreateAlertParams{Key: "k", Severity: "critical", Title: "Trouble"})
	if err != nil {
		t.Fatal(err)
	}
	enqueued(t, r, Spec{Kind: phpCheckKind, Args: phpCheckArgs{Update: php8412, Step: 1}})
	enqueued(t, r, Spec{Kind: "alert.notify", Args: noticeArgs{AlertID: alert}})
	enqueued(t, r, Spec{Kind: "alert.notify", Args: noticeArgs{AlertID: alert, Attempt: len(noticeDelays)}}) // perhaps it kills the worker
	for kind, site := range map[string]db.Site{"site.push": pushed, "site.create": half, "site.scan": fine} {
		enqueued(t, r, Spec{Kind: kind, SiteID: &site.ID, Args: struct{}{}})
	}
	restored, copied := newSite(t, r, "restored"), newSite(t, r, "copied")
	enqueued(t, r, Spec{Kind: "backup.restore", SiteID: &restored.ID, Args: RestoreArgs{InPlace: true, Files: true}})
	enqueued(t, r, Spec{Kind: "backup.restore", SiteID: &copied.ID, Args: RestoreArgs{Files: true}})
	suspended := newSite(t, r, "suspended")
	execSQL(t, r.Deps, "UPDATE sites SET state = 'suspended' WHERE id = ?", suspended.ID)
	enqueued(t, r, Spec{Kind: "site.suspend", SiteID: &suspended.ID, Args: SiteArgs{SiteID: suspended.ID}})
	execSQL(t, r.Deps, "UPDATE jobs SET state = 'running'")

	if err := pickUpInterrupted(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, j := range jobsIn(t, r.Deps, "queued") {
		kinds = append(kinds, j.Kind)
		if j.Kind == phpCheckKind {
			var a phpCheckArgs
			if err := r.Box.OpenJSON(argsLabel, j.ArgsEnc, &a); err != nil || a.Step != 1 || a.Tries != 1 {
				t.Errorf("%v %+v", err, a)
			}
		}
	}
	if slices.Sort(kinds); !slices.Equal(kinds, []string{"alert.notify", phpCheckKind}) {
		t.Errorf("goes on: %v", kinds)
	}
	for _, c := range []struct {
		site  db.Site
		state string
	}{{pushed, "failed"}, {half, "failed"}, {fine, "active"}, {restored, "failed"}, {copied, "active"}} {
		if got := stateOf(t, r, c.site); got.State != c.state || (got.LastError != "") != (c.state == "failed") {
			t.Errorf("%s: %s %q", got.Name, got.State, got.LastError)
		}
	}
	if got := stateOf(t, r, suspended); got.State != "suspended" || got.LastError == "" { // the server may still show it
		t.Errorf("%s %q", got.State, got.LastError)
	}
	if d, err := r.Store.GetDatabase(t.Context(), database.ID); err != nil || d.State != DatabaseFailed {
		t.Errorf("%v %s", err, d.State)
	}
	if n, err := r.Store.FailInterruptedJobs(t.Context(), db.FailInterruptedJobsParams{Error: interruptedText, FinishedAt: 1}); err != nil || n != 9 {
		t.Fatal(n, err)
	}
	for _, j := range jobsIn(t, r.Deps, "failed") {
		if len(j.ArgsEnc) != 0 {
			t.Errorf("%s keeps its arguments", j.Kind)
		}
	}
}

func TestEndOfTheWorkerIsNoCancel(t *testing.T) {
	d := newDeps(t)
	newChannel(t, d)
	original := sendMessage
	t.Cleanup(func() { sendMessage = original })
	started := make(chan struct{})
	sendMessage = func(ctx context.Context, _ string, _ notify.Config, _ notify.Message) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	if err := RaiseAlert(t.Context(), d, Alert{Key: "k", Severity: "critical", Title: "Trouble"}); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- (&Worker{Deps: d}).Run(ctx, nil) }()
	<-started
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if failed := jobsIn(t, d, "failed"); len(failed) != 1 || failed[0].Error != interruptedText {
		t.Errorf("%+v", failed)
	}
	if again := jobsIn(t, d, "queued"); len(again) != 1 || again[0].Kind != "alert.notify" || again[0].RunAfter != 0 {
		t.Errorf("the message is lost: %+v", again)
	}
	if c, err := d.Store.ListChannels(t.Context()); err != nil || c[0].LastError != "" {
		t.Errorf("%v: the channel is blamed: %q", err, c[0].LastError)
	}
}

func TestAlertWithoutItsMessageIsNotStored(t *testing.T) {
	d := newDeps(t)
	newChannel(t, d)
	raise := func() error {
		return RaiseAlert(t.Context(), d, Alert{Key: "k", Severity: "critical", Title: "Trouble"})
	}
	free := diskFull(t, d, "INSERT ON jobs", "TRUE")
	if raise() == nil || len(unresolved(t, d)) != 0 {
		t.Fatal("open, but nobody was told")
	}
	free()
	if err := raise(); err != nil || len(jobsIn(t, d, "queued")) != 1 {
		t.Fatalf("the next one is not sent either: %v", err)
	}
	execSQL(t, d, "UPDATE alerts SET notified = 1")
	free = diskFull(t, d, "INSERT ON jobs", "TRUE")
	if ClearAlert(t.Context(), d, "k") == nil || len(unresolved(t, d)) != 1 {
		t.Fatal("closed, but nobody was told")
	}
	free()
	if err := ClearAlert(t.Context(), d, "k"); err != nil || len(jobsIn(t, d, "queued")) != 2 {
		t.Fatal(err)
	}
}

func TestFinishedJobIsStoredLater(t *testing.T) {
	d := newDeps(t)
	Handle("test.done", func(context.Context, *Run, struct{}) error { return nil })
	t.Cleanup(func() { delete(handlers, "test.done") })
	add := func() {
		if _, err := Enqueue(t.Context(), d.Store.Queries, d.Box, Spec{Kind: "test.done", Lock: "a", Args: struct{}{}}); err != nil {
			t.Fatal(err)
		}
	}
	add()
	add()
	w := &Worker{Deps: d}
	job, err := d.Store.ClaimJob(t.Context(), time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	free := diskFull(t, d, "UPDATE OF state ON jobs", "NEW.state = 'done'")
	w.execute(t.Context(), job)
	w.finishLate()
	free()
	if n := len(jobsIn(t, d, "running")); n != 1 {
		t.Fatalf("%d running", n)
	}
	w.finishLate()
	if _, err := d.Store.ClaimJob(t.Context(), time.Now().Unix()); err != nil || len(w.unfinished) != 0 {
		t.Fatalf("the lock is still held: %v", err)
	}
}

func TestLocksAndDelays(t *testing.T) {
	r, _ := newRun(t)
	now, later := time.Now(), time.Now().Add(time.Hour)
	add := func(kind string, after time.Time) int64 {
		return enqueued(t, r, Spec{Kind: kind, Lock: "alerts", After: after, Args: struct{}{}})
	}
	delayed, notice, report := add("alert.notify", later), add("alert.notify", time.Time{}), add("report.send", time.Time{})
	urgent := func(at time.Time) int64 {
		j, _ := r.Store.ClaimUrgentJob(t.Context(), at.Unix())
		return j.ID
	}
	if got := urgent(now); got != notice {
		t.Fatalf("got %d: a message that waits for its time holds up the others", got)
	}
	if j, err := r.Store.ClaimJob(t.Context(), now.Unix()); err == nil {
		t.Fatalf("two with one lock: %+v", j)
	}
	execSQL(t, r.Deps, "UPDATE jobs SET state = 'done' WHERE id = ?", notice)
	if got := urgent(now); got != 0 {
		t.Fatalf("%d is not urgent, or not due", got)
	}
	if j, err := r.Store.ClaimJob(t.Context(), later.Unix()); err != nil || j.ID != delayed {
		t.Fatalf("%v: %d is due first, not %d", err, delayed, j.ID)
	}
	execSQL(t, r.Deps, "UPDATE jobs SET state = 'done' WHERE id = ?", delayed)
	if j, err := r.Store.ClaimJob(t.Context(), now.Unix()); err != nil || j.ID != report {
		t.Fatal(j.ID, err)
	}
}

func TestStackRulesAlert(t *testing.T) {
	r, agent := newRun(t)
	if err := setLoadedRules(t.Context(), r.Store.Queries, settingFirewallKept, &LoadedRules{}); err != nil {
		t.Fatal(err)
	}
	agent.on("firewall.apply", func(map[string]any) (any, error) { return nil, errors.New("nft failed") })
	stackRulesChanged(t.Context(), r)
	if open := unresolved(t, r.Deps); len(open) != 1 || open[0].Key != StackRulesAlert || !strings.Contains(open[0].Detail, "nft failed") {
		t.Fatalf("%+v", open)
	}
	agent.on("firewall.apply", nil)
	stackRulesChanged(t.Context(), r)
	if open := unresolved(t, r.Deps); len(open) != 0 {
		t.Fatalf("%+v", open)
	}
}

// Planned backups leave out a stack that stays pending, so it must not wait for somebody who notices.
func TestStacksAfterAKill(t *testing.T) {
	r, _ := newRun(t)
	updated, first, deleted := newStack(t, r, "updated", StackActive), newStack(t, r, "first", StackPending), newStack(t, r, "deleted", StackDeleting)
	before := stackNow(t, r, updated.ID)
	before.Compose = "old"
	execSQL(t, r.Deps, "UPDATE stacks SET compose = 'new', state = 'pending' WHERE id = ?", updated.ID)
	enqueued(t, r, Spec{Kind: "stack.apply", StackID: &updated.ID, Args: StackArgs{StackID: updated.ID, Previous: &before}})
	enqueued(t, r, Spec{Kind: "stack.apply", StackID: &first.ID, Args: StackArgs{StackID: first.ID}})
	enqueued(t, r, Spec{Kind: "stack.delete", StackID: &deleted.ID, Args: StackArgs{StackID: deleted.ID}})
	execSQL(t, r.Deps, "UPDATE jobs SET state = 'running'")
	if err := pickUpInterrupted(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{updated.ID, first.ID, deleted.ID} {
		if s := stackNow(t, r, id); s.State != StackFailed || s.LastError == "" {
			t.Errorf("%s: %s %q", s.Name, s.State, s.LastError)
		}
	}
	if s := stackNow(t, r, updated.ID); s.Compose != "old" {
		t.Errorf("the settings from before are gone: %q", s.Compose)
	}
}

func stackNow(t *testing.T, r *Run, id int64) db.Stack {
	t.Helper()
	s, err := r.Store.GetStack(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
