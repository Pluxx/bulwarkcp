package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

type testArgs struct{ Secret string }

func newDeps(t *testing.T) *Deps {
	t.Helper()
	st, box := openPanel(t, "panel.db", 7)
	return &Deps{Store: st, Box: box, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// openPanel makes an empty database of a panel, and a key of 32 times the byte.
func openPanel(t *testing.T, file string, key byte) (*store.Store, *secrets.Box) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), file))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New(bytes.Repeat([]byte{key}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return st, box
}

func TestWorker(t *testing.T) {
	d := newDeps(t)
	block := make(chan struct{})
	started := make(chan string, 10)
	Handle("test.ok", func(_ context.Context, r *Run, a testArgs) error {
		started <- a.Secret
		<-block
		r.Printf("working")
		r.Result = "fine"
		return nil
	})
	Handle("test.fail", func(context.Context, *Run, testArgs) error { return errors.New("no space") })
	Handle("test.panic", func(context.Context, *Run, testArgs) error { panic("bug") })
	Handle("test.wait", func(ctx context.Context, _ *Run, _ testArgs) error {
		started <- "wait"
		<-ctx.Done()
		return ctx.Err()
	})
	t.Cleanup(func() {
		for _, k := range []string{"test.ok", "test.fail", "test.panic", "test.wait"} {
			delete(handlers, k)
		}
	})
	add := func(kind, lock string) int64 {
		id, err := Enqueue(t.Context(), d.Store.Queries, d.Box, Spec{Kind: kind, Title: kind, Lock: lock, Actor: "test", Args: testArgs{Secret: "s3cret"}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second := add("test.ok", "site:1"), add("test.ok", "site:1")
	failed, panicked, waiting := add("test.fail", "a"), add("test.panic", "b"), add("test.wait", "c")

	var stored []byte
	if err := d.Store.DB.QueryRowContext(t.Context(), "SELECT args_enc FROM jobs WHERE id = ?", first).Scan(&stored); err != nil || bytes.Contains(stored, []byte("s3cret")) {
		t.Fatalf("arguments are stored readable: %v", err)
	}

	ctx, stop := context.WithCancel(t.Context())
	wakeups, done := make(chan struct{}, 1), make(chan error, 1)
	go func() { done <- (&Worker{Deps: d}).Run(ctx, wakeups) }()

	state := func(id int64) string {
		j, err := d.Store.GetJob(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return j.State
	}
	until := func(id int64, want string) {
		t.Helper()
		for range 500 {
			if state(id) == want {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("job %d is %s, want %s", id, state(id), want)
	}
	if got := <-started; got != "s3cret" && got != "wait" {
		t.Fatalf("arguments: %q", got)
	}
	until(failed, "failed")
	until(panicked, "failed")
	until(waiting, "running")
	if got := state(second); got != "queued" {
		t.Fatalf("two jobs of one site at the same time: %s", got)
	}
	if err := d.Store.RequestJobCancel(t.Context(), waiting); err != nil {
		t.Fatal(err)
	}
	wakeups <- struct{}{}
	until(waiting, "canceled")
	close(block)
	until(first, "done")
	until(second, "done")
	lines, err := d.Store.JobLog(t.Context(), first)
	if err != nil || len(lines) != 1 || lines[0] != "working" {
		t.Fatalf("log: %v %v", lines, err)
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestOneBackupAtATime(t *testing.T) {
	d := newDeps(t)
	for _, s := range []Spec{{Kind: "backup.run", Lock: "site:1"}, {Kind: "stack.backup", Lock: "stack:2"}, {Kind: "site.apply", Lock: "site:3"}} {
		if _, err := Enqueue(t.Context(), d.Store.Queries, d.Box, s); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"site:1", "site:3"} {
		if j, err := d.Store.ClaimJob(t.Context(), time.Now().Unix()); err != nil || j.LockKey != want {
			t.Fatalf("got %q %v, want %s", j.LockKey, err, want)
		}
	}
	if j, err := d.Store.ClaimJob(t.Context(), time.Now().Unix()); err == nil {
		t.Fatalf("a second backup started: %+v", j)
	}
}

// Many short jobs in a row must not keep the worker from stopping.
func TestWorkerStopsAfterABurst(t *testing.T) {
	d := newDeps(t)
	Handle("test.quick", func(context.Context, *Run, testArgs) error { return nil })
	t.Cleanup(func() { delete(handlers, "test.quick") })
	for i := range 40 {
		if _, err := Enqueue(t.Context(), d.Store.Queries, d.Box, Spec{Kind: "test.quick", Title: "x", Lock: fmt.Sprint(i), Actor: "test", Args: testArgs{}}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- (&Worker{Deps: d}).Run(ctx, nil) }()
	for {
		left, err := d.Store.ListJobs(t.Context(), db.ListJobsParams{State: new("queued")})
		if err != nil {
			t.Fatal(err)
		}
		if len(left) == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker doesn't stop")
	}
}
