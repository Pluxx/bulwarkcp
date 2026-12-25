package metrics

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return st
}

func fill(t *testing.T, st *store.Store, from, to time.Time, sample func(i int) string) {
	t.Helper()
	err := st.Tx(t.Context(), func(q *db.Queries) error {
		for i := 0; from.Before(to); i++ {
			if err := q.AddSample(context.Background(), db.AddSampleParams{At: from.Unix(), Sample: sample(i)}); err != nil {
				return err
			}
			from = from.Add(time.Minute)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestHistory(t *testing.T) {
	st := newStore(t)
	now := time.Unix(1_800_000_000, 0)
	fill(t, st, now.Add(-24*time.Hour), now, func(i int) string {
		if i%3 == 0 {
			return `{"a":3}`
		}
		return fmt.Sprintf(`{"a":0,"b":%d}`, i)
	})
	h, err := History(t.Context(), st, now, 24, []string{"a", "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if h.Step != 180 || len(h.At) < 479 || len(h.At) > MaxPoints || len(h.Values["a"]) != len(h.At) || len(h.Values) != 2 {
		t.Fatalf("step %d, %d points", h.Step, len(h.At))
	}
	if v := h.Values["a"][100]; v == nil || *v != 1 {
		t.Errorf("mean: %v", v)
	}
	if h.Values["gone"][100] != nil {
		t.Error("a metric without values must be null")
	}
	for hours := 1; hours <= 720; hours++ {
		if points := int64(hours)*3600/Step(hours) + 1; points > MaxPoints+1 {
			t.Fatalf("%d hours give %d points", hours, points)
		}
	}
}

func TestCompact(t *testing.T) {
	st := newStore(t)
	now := time.Unix(1_800_000_000, 0)
	fill(t, st, now.Add(-50*time.Hour), now, func(i int) string { return fmt.Sprintf(`{"a":%d}`, i%10) })
	fill(t, st, now.AddDate(0, 0, -31), now.AddDate(0, 0, -31).Add(time.Hour), func(int) string { return `{"a":1}` })
	for range 2 { // running it again changes nothing
		if err := Compact(t.Context(), st, now); err != nil {
			t.Fatal(err)
		}
		var rows int
		var sample string
		if err := st.DB.QueryRowContext(t.Context(), "SELECT count(*), (SELECT sample FROM metrics ORDER BY at LIMIT 1) FROM metrics").Scan(&rows, &sample); err != nil {
			t.Fatal(err)
		}
		if rows != 48*60+12 || sample != `{"a":4.5}` {
			t.Fatalf("%d rows, first %s", rows, sample)
		}
	}
}
