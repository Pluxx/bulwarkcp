// Package history keeps the settings before and after each change, so that people can look at them and go back.
package history

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

// The kinds of objects, as the database knows them.
const (
	Site     = "site"
	Cron     = "cron"
	Firewall = "firewall"
	Stack    = "stack"
	Settings = "settings"
)

const (
	// Keep is how long a change can be looked at. TrimRevisions limits their number and size.
	Keep = 180 * 24 * time.Hour
	// maxState is far above usual Compose files and nginx snippets, which stop at 32 KB.
	maxState = 64 << 10
)

// ErrUndone refuses to go back a second time.
var ErrUndone = errors.New("this change was already undone")

type (
	actorKey struct{}
	undoKey  struct{}
)

// By says who makes the changes that are recorded with ctx. Without it, the panel itself does.
func By(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

func actor(ctx context.Context) string {
	if name, _ := ctx.Value(actorKey{}).(string); name != "" {
		return name
	}
	return "system"
}

// Undo marks the change that is recorded with ctx as the way back from an earlier one.
func Undo(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, undoKey{}, id)
}

// Undone is the earlier change, or 0. For work that a job finishes.
func Undone(ctx context.Context) int64 {
	id, _ := ctx.Value(undoKey{}).(int64)
	return id
}

// Change is one change of an object. Before is nil for a new one, After for one that is gone.
type Change struct {
	Kind          string
	ObjectID      int64
	Name          string
	SiteID        *int64
	Before, After *State
}

// Head is what lists show of a change. It is stored unsealed.
type Head struct {
	Fields []string `json:"fields"`
	// Lost: a secret had another value before, which nobody can bring back.
	Lost bool `json:"lost,omitempty"`
	// Large: neither can a value that took too much space.
	Large bool `json:"large,omitempty"`
}

type side struct {
	Head *Head  `json:"head,omitempty"`
	Data string `json:"data"`
}

// Record stores what is different, in the transaction of the change. Nothing is stored without a difference.
//
// Texts such as a Compose file or an nginx snippet may hold a password that somebody typed there, so the settings are sealed.
func Record(ctx context.Context, q *db.Queries, box *secrets.Box, c Change) error {
	if c.Before == nil && c.After == nil {
		return nil
	}
	head := Head{Fields: []string{}}
	if c.Before != nil && c.After != nil {
		if head.Fields = changed(*c.Before, *c.After); len(head.Fields) == 0 {
			return nil
		}
		before, after := none().With(head.Fields, *c.Before), none().With(head.Fields, *c.After)
		c.Before, c.After, head.Lost = &before, &after, len(before.Secrets) > 0
	}
	if err := errors.Join(c.Before.shrink(box), c.After.shrink(box)); err != nil {
		return fmt.Errorf("history of %s %s: %w", c.Kind, c.Name, err)
	}
	head.Large = c.Before != nil && len(c.Before.Large) > 0
	undone, err := undoes(ctx, q, box, c)
	if err != nil {
		return fmt.Errorf("history of %s %s: %w", c.Kind, c.Name, err)
	}
	row := db.AddRevisionParams{At: time.Now().Unix(), Actor: actor(ctx), Kind: c.Kind, ObjectID: c.ObjectID, Name: c.Name, SiteID: c.SiteID}
	if row.Before, err = seal(box, c, "before", c.Before, &head); err != nil {
		return err
	}
	if row.After, err = seal(box, c, "after", c.After, nil); err != nil {
		return err
	}
	id, err := q.AddRevision(ctx, row)
	if err != nil {
		return fmt.Errorf("store the history of %s %s: %w", c.Kind, c.Name, err)
	}
	if err := link(ctx, q, c, undone, id); err != nil {
		return err
	}
	if err := q.TrimRevisions(ctx, db.TrimRevisionsParams{Kind: c.Kind, SiteID: c.SiteID}); err != nil {
		return fmt.Errorf("shorten the history of %s %s: %w", c.Kind, c.Name, err)
	}
	return nil
}

// link marks a change as undone by the new one.
func link(ctx context.Context, q *db.Queries, c Change, undone, by int64) error {
	if undone == 0 {
		return nil
	}
	n, err := q.SetRevisionUndone(ctx, db.SetRevisionUndoneParams{UndoneBy: by, ID: undone})
	if err != nil {
		return fmt.Errorf("mark a change of %s %s as undone: %w", c.Kind, c.Name, err)
	}
	if n == 0 && Undone(ctx) != 0 {
		return ErrUndone
	}
	if c.After == nil { // deleted again: this deletion can be undone, not the earlier one as well
		return nil
	}
	return q.ReviveRevisions(ctx, undone)
}

// undoes finds the change that this one takes back: the one that a person chose, or the last one if this is its exact opposite. That
// is how a change ends that the server refused.
func undoes(ctx context.Context, q *db.Queries, box *secrets.Box, c Change) (int64, error) {
	if id := Undone(ctx); id != 0 {
		return id, nil
	}
	last, err := q.LastRevision(ctx, db.LastRevisionParams{Kind: c.Kind, ObjectID: c.ObjectID})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	before, after, err := Open(box, last)
	if err != nil || !equal(before, c.After) || !equal(after, c.Before) {
		return 0, err
	}
	return last.ID, nil
}

func equal(a, b *State) bool {
	if a == nil || b == nil {
		return a == b
	}
	return len(changed(*a, *b)) == 0
}

func label(kind string, objectID int64, part string) string {
	return fmt.Sprintf("revisions:%s:%d:%s", kind, objectID, part)
}

func seal(box *secrets.Box, c Change, part string, s *State, head *Head) (string, error) {
	if s == nil {
		return "", nil
	}
	sealed, err := box.SealJSON(label(c.Kind, c.ObjectID, part), s)
	if err != nil {
		return "", fmt.Errorf("seal the settings of %s %s: %w", c.Kind, c.Name, err)
	}
	raw, err := json.Marshal(side{Head: head, Data: base64.StdEncoding.EncodeToString(sealed)})
	return string(raw), err
}

// Open returns the settings of a stored change. One side is nil for something new or deleted.
func Open(box *secrets.Box, r db.Revision) (before, after *State, err error) {
	if before, err = open(box, r, "before", r.Before); err != nil {
		return nil, nil, err
	}
	after, err = open(box, r, "after", r.After)
	return before, after, err
}

func open(box *secrets.Box, r db.Revision, part, stored string) (*State, error) {
	if stored == "" {
		return nil, nil
	}
	var s side
	if err := json.Unmarshal([]byte(stored), &s); err != nil {
		return nil, fmt.Errorf("read revision %d: %w", r.ID, err)
	}
	sealed, err := base64.StdEncoding.DecodeString(s.Data)
	if err != nil {
		return nil, fmt.Errorf("read revision %d: %w", r.ID, err)
	}
	out := none()
	if err := box.OpenJSON(label(r.Kind, r.ObjectID, part), sealed, &out); err != nil {
		return nil, fmt.Errorf("open revision %d: %w", r.ID, err)
	}
	return &out, nil
}
