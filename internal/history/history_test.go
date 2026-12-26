package history

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

type fixture struct {
	*store.Store
	t   *testing.T
	box *secrets.Box
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return fixture{st, t, box}
}

func state(t *testing.T, v any) *State {
	t.Helper()
	s, err := Of(v)
	if err != nil {
		t.Fatal(err)
	}
	return &s
}

// record returns the number of the newest change.
func (f fixture) record(ctx context.Context, before, after *State) int64 {
	f.t.Helper()
	if err := Record(ctx, f.Queries, f.box, Change{Kind: Stack, ObjectID: 1, Name: "x", Before: before, After: after}); err != nil {
		f.t.Fatal(err)
	}
	last, err := f.LastRevision(f.t.Context(), db.LastRevisionParams{Kind: Stack, ObjectID: 1})
	if err != nil {
		f.t.Fatal(err)
	}
	return last.ID
}

func (f fixture) undoneBy(id int64) int64 {
	f.t.Helper()
	r, err := f.GetRevision(f.t.Context(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return r.UndoneBy
}

func TestStateGoesBackIntoItsForm(t *testing.T) {
	type inner struct {
		Memory int64 `json:"memory"`
		Empty  *int  `json:"empty,omitempty"`
	}
	type form struct {
		Name string            `json:"name"`
		Big  int64             `json:"big"`
		PHP  inner             `json:"php"`
		List []string          `json:"list"`
		Any  map[string]string `json:"any"`
	}
	in := form{Name: "<a> \u2028", Big: 1<<62 + 1, PHP: inner{Memory: 3}, List: []string{}, Any: map[string]string{"k": "v"}}
	var out form
	if err := state(t, in).Into(&out); err != nil || !reflect.DeepEqual(in, out) {
		t.Fatalf("%+v became %+v: %v", in, out, err)
	}
}

func TestOnlyDifferencesAreStored(t *testing.T) {
	f := newFixture(t)
	old := state(t, map[string]any{"same": "SAME-VALUE", "list": nil, "php": map[string]any{"mb": 1}})
	next := state(t, map[string]any{"same": "SAME-VALUE", "list": []string{}, "php": map[string]any{"mb": 2}, "new": true})
	id := f.record(By(t.Context(), "anna"), old, next)
	if again := f.record(t.Context(), next, next); again != id {
		t.Error("a change without a difference was recorded")
	}
	row, err := f.GetRevision(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	before, after, err := Open(f.box, row)
	if err != nil {
		t.Fatal(err)
	}
	if got := append(before.Paths(), after.Paths()...); !reflect.DeepEqual(got, []string{"php.mb", "new", "php.mb"}) {
		t.Errorf("stored %q", got)
	}
	if row.Actor != "anna" || !strings.Contains(row.Before, `"fields":["new","php.mb"]`) {
		t.Errorf("stored %+v", row)
	}
	row.ObjectID = 2
	if _, _, err := Open(f.box, row); err == nil {
		t.Error("the settings of one object opened as those of another")
	}
}

func TestSecretsAreNeverStored(t *testing.T) {
	f := newFixture(t)
	secret := func(value string) *State {
		s := state(t, map[string]any{"memory": 1})
		if err := s.AddSecret(f.box, "env.PASSWORD", value); err != nil {
			t.Fatal(err)
		}
		return s
	}
	id := f.record(t.Context(), secret("hunter2"), secret("hunter3"))
	row, err := f.GetRevision(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for part, text := range map[string]string{"before": row.Before, "after": row.After} {
		s, err := open(f.box, row, part, text)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(toText(t, s), "hunter") {
			t.Error("a secret was stored")
		}
	}
	if !strings.Contains(row.Before, `"lost":true`) {
		t.Error("nobody can go back to a value that isn't stored")
	}
}

func toText(t *testing.T, s *State) string {
	t.Helper()
	out := ""
	for _, path := range s.Paths() {
		text, err := s.Text(path)
		if err != nil {
			t.Fatal(err)
		}
		out += path + "=" + text + string(s.Values[path]) + s.Secrets[path] + "\n"
	}
	return out
}

func TestOppositeChangeUndoes(t *testing.T) {
	f := newFixture(t)
	a, b := state(t, map[string]any{"v": 1}), state(t, map[string]any{"v": 2})
	first := f.record(t.Context(), a, b)
	back := f.record(t.Context(), b, a)
	if f.undoneBy(first) != back {
		t.Error("the opposite change doesn't count as going back")
	}
	again := f.record(t.Context(), a, b) // as after an undo that the server refused
	if f.undoneBy(back) != again || f.undoneBy(first) != 0 {
		t.Error("the first change is in effect again, but still counts as undone")
	}
	f.record(t.Context(), b, state(t, map[string]any{"v": 3}))
	if chosen := f.record(Undo(t.Context(), first), b, a); f.undoneBy(first) != chosen {
		t.Error("the change that a person chose isn't linked")
	}
}

func TestTextHidesPasswordsAndKeepsAddresses(t *testing.T) {
	s := state(t, map[string]any{
		"snippet": "allow 203.0.113.7;\nproxy_set_header Authorization \"Bearer abcdef0123456789abcdef0123456789\";",
		"command": []string{"mysqldump", "--password=Tr0ub4dor&3x", "--host=198.51.100.4"},
		"rules":   []any{map[string]any{"port": 22, "sources": []string{"203.0.113.0/24"}, "comment": "<a>"}},
		"api_key": "plain", "on": true, "mail": "ops@example.com",
	})
	for path, want := range map[string]struct{ has, lacks string }{
		"snippet": {"allow 203.0.113.7;", "abcdef0123456789"}, "command": {"198.51.100.4", "Tr0ub4dor"},
		"rules": {`{"comment":"<a>","port":22,"sources":["203.0.113.0/24"]}`, `\u003c`}, "api_key": {"[secret]", "plain"}, "on": {"true", "secret"},
		"mail": {"ops@example.com", "[email"}, "missing": {"", "secret"},
	} {
		text, err := s.Text(path)
		if err != nil || !strings.Contains(text, want.has) || strings.Contains(text, want.lacks) {
			t.Errorf("%s: %q, %v", path, text, err)
		}
	}
}

func (f fixture) left() (n, oldest, bytes int) {
	f.t.Helper()
	err := f.DB.QueryRow("SELECT count(*), min(id), sum(octet_length(before) + octet_length(after)) FROM revisions").Scan(&n, &oldest, &bytes)
	if err != nil {
		f.t.Fatal(err)
	}
	return n, oldest, bytes
}

func TestLimits(t *testing.T) {
	f := newFixture(t)
	for i := range 205 {
		f.record(t.Context(), state(t, map[string]any{"v": i}), state(t, map[string]any{"v": i + 1}))
	}
	if n, oldest, _ := f.left(); n != 200 || oldest != 6 {
		t.Errorf("%d left from %d on", n, oldest)
	}
	if _, err := f.DB.Exec("UPDATE revisions SET at = 5 WHERE id = 100"); err != nil {
		t.Fatal(err)
	}
	if err := f.DeleteOldRevisions(t.Context(), 10); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := f.left(); n != 199 {
		t.Errorf("%d left after the cleanup", n)
	}
}

// Every object is a new one here, as when somebody adds and deletes commands all day.
func TestNobodyFillsTheDisk(t *testing.T) {
	f := newFixture(t)
	if _, err := f.DB.Exec("INSERT INTO sites (id, name, config, state, created_at) VALUES (1, 'a', '{}', 'active', 1), (2, 'b', '{}', 'active', 1)"); err != nil {
		t.Fatal(err)
	}
	add := func(kind string, id int64, site *int64, size int) {
		t.Helper()
		s := state(t, map[string]any{"v": strings.Repeat("x", size)})
		if err := Record(t.Context(), f.Queries, f.box, Change{Kind: kind, ObjectID: id, Name: "x", SiteID: site, After: s}); err != nil {
			t.Fatal(err)
		}
	}
	add(Site, 1, new(int64(1)), 10)
	add(Cron, 1000, new(int64(2)), 10)
	for i := range int64(150) {
		add(Cron, i+1, new(int64(1)), 60_000)
		add(Stack, i+1, nil, 60_000)
	}
	n, oldest, bytes := f.left()
	if bytes > 2*8<<20+1000 || n < 100 {
		t.Errorf("%d changes take %d bytes", n, bytes)
	}
	if oldest != 1 || f.undoneBy(2) != 0 {
		t.Error("the flood pushed out other settings or those of another site")
	}
	if _, err := f.DB.Exec(`DELETE FROM revisions; WITH RECURSIVE ids (id) AS (SELECT 1 UNION ALL SELECT id + 1 FROM ids WHERE id < 1005)
		INSERT INTO revisions (at, actor, kind, object_id, name, site_id) SELECT 1, 'x', 'cron', id, 'x', 1 FROM ids`); err != nil {
		t.Fatal(err)
	}
	add(Cron, 2000, new(int64(1)), 1)
	if n, _, _ := f.left(); n != 1000 {
		t.Errorf("%d small changes", n)
	}
}

func TestLargeValuesAreOnlyCompared(t *testing.T) {
	f := newFixture(t)
	snippet := strings.Repeat("add_header X-Test \"1\";\n", 32<<10/24)
	huge := strings.Repeat("y", maxState+1)
	normal, large := state(t, map[string]any{"v": snippet, "w": 1}), state(t, map[string]any{"v": huge, "w": 2})
	open := func(id int64) (row db.Revision, before, after *State) {
		t.Helper()
		row, err := f.GetRevision(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if before, after, err = Open(f.box, row); err != nil {
			t.Fatal(err)
		}
		return row, before, after
	}
	first := f.record(t.Context(), normal, large)
	row, before, after := open(first)
	if strings.Contains(row.Before, `"large":true`) || !before.Same("v", *normal) {
		t.Error("nobody can go back to the largest snippet")
	}
	if text, err := after.Text("v"); text != tooLarge || err != nil || len(row.After) > 1000 || len(after.Values) != 1 {
		t.Errorf("stored %d bytes, shown as %q", len(row.After), text)
	}
	now, err := large.Like(f.box, *after)
	if err != nil || !now.Same("v", *after) || len(large.Large) != 0 {
		t.Errorf("the same value counts as another one: %v", err)
	}
	other, err := state(t, map[string]any{"v": huge + "y"}).Like(f.box, *after)
	if err != nil || other.Same("v", *after) {
		t.Errorf("another value counts as the same: %v", err)
	}
	back := f.record(t.Context(), large, normal)
	if row, _, _ := open(back); f.undoneBy(first) != back || !strings.Contains(row.Before, `"large":true`) {
		t.Error("the way back isn't linked, or claims that it can be undone")
	}
}

func TestOnlyOneUndo(t *testing.T) {
	f := newFixture(t)
	a, b := state(t, map[string]any{"v": 1}), state(t, map[string]any{"v": 2})
	first := f.record(t.Context(), a, nil)
	f.record(Undo(t.Context(), first), nil, a)
	again := Change{Kind: Stack, ObjectID: 2, Name: "x", After: b}
	if err := Record(Undo(t.Context(), first), f.Queries, f.box, again); !errors.Is(err, ErrUndone) {
		t.Errorf("undone twice: %v", err)
	}
	if f.record(t.Context(), a, nil); f.undoneBy(first) == 0 {
		t.Error("both deletions of the same thing can be undone")
	}
}
