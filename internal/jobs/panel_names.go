package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	settingFormerNames  = "panel_former_names" // newest first
	settingOwnerUploads = "owner_certificates" // certificates whose content an owner uploaded

	maxFormerNames = 10
)

func namesIn(ctx context.Context, s *store.Store, key string) (names []string, err error) {
	text, err := s.Setting(ctx, key)
	if err != nil || text == "" {
		return nil, err
	}
	if err := json.Unmarshal([]byte(text), &names); err != nil {
		return nil, fmt.Errorf("setting %s: %w", key, err)
	}
	return names, nil
}

func saveNames(ctx context.Context, q *db.Queries, key string, names []string) error {
	text, err := json.Marshal(names)
	if err != nil {
		return err
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: string(text)})
}

// FormerPanelName returns a former name of the panel that this domain or wildcard covers, or "". Tabs, bookmarks and tools may still send
// passwords and cookies there.
func FormerPanelName(ctx context.Context, q *db.Queries, domain string) (string, error) {
	names, err := namesIn(ctx, &store.Store{Queries: q}, settingFormerNames)
	if i := slices.IndexFunc(names, func(n string) bool { return validate.DomainsOverlap(domain, n) }); i >= 0 {
		return names[i], nil
	}
	return "", err
}

// ReleasePanelNames lets sites use the former names that this domain or wildcard covers.
func ReleasePanelNames(ctx context.Context, q *db.Queries, domain string) error {
	names, err := namesIn(ctx, &store.Store{Queries: q}, settingFormerNames)
	if err != nil {
		return err
	}
	return saveNames(ctx, q, settingFormerNames, slices.DeleteFunc(names, func(n string) bool { return validate.DomainsOverlap(domain, n) }))
}

// leavePanelName ends all sessions when the panel moves, because an open tab may send its cookie to whoever gets the former name.
func leavePanelName(ctx context.Context, q *db.Queries, next string) error {
	s := &store.Store{Queries: q}
	former, err := s.Setting(ctx, SettingHostname)
	if err != nil || former == next {
		return err
	}
	names, err := namesIn(ctx, s, settingFormerNames)
	if err != nil {
		return err
	}
	names = slices.DeleteFunc(names, func(n string) bool { return n == former || n == next })
	if former != "" && !acme.IsAddress(former) { // no site can have an address
		names = slices.Insert(names, 0, former)
	}
	if err := saveNames(ctx, q, settingFormerNames, names[:min(len(names), maxFormerNames)]); err != nil {
		return err
	}
	return q.DeleteOldSessions(ctx, db.DeleteOldSessionsParams{SeenAt: math.MaxInt64, CreatedAt: math.MaxInt64})
}
