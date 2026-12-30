package jobs

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// After its return from a backup, a panel shares the targets with the one that made the backup. Each deletes only what it made itself.
const (
	settingBackupHost = "backup_host" // the host of its snapshots, empty for firstBackupHost
	settingReturnedAt = "panel_returned_at"

	firstBackupHost = "bulwarkcp"
)

func newBackupHost() string {
	raw := make([]byte, 4)
	_, _ = rand.Read(raw)
	return firstBackupHost + "-" + hex.EncodeToString(raw)
}

// ownFiles are those that this panel made since its return.
func ownFiles(ctx context.Context, st *store.Store, files []db.BackupFile) ([]db.BackupFile, error) {
	text, err := st.Setting(ctx, settingReturnedAt)
	if err != nil || text == "" {
		return files, err
	}
	returned, err := strconv.ParseInt(text, 10, 64)
	return slices.DeleteFunc(slices.Clone(files), func(f db.BackupFile) bool { return f.CreatedAt < returned }), err
}

// rebuildSource is which backup of a site or stack a rebuild takes.
type rebuildSource struct {
	from string // the host that made the backups of the item before the return
	own  string // what this panel saved since then can be half of the data
}

func (n rebuildNotes) source(ctx context.Context, st *store.Store, kind, name string) (s rebuildSource, err error) {
	own, err := st.Setting(ctx, settingBackupHost)
	return rebuildSource{from: cmp.Or(n.Hosts[kind+" "+name], firstBackupHost), own: cmp.Or(own, firstBackupHost)}, err
}

// newest expects the newest first. Another panel that uses the target may know an item of the same name, so its snapshots come last.
func newest[T any](s rebuildSource, list []T, host func(T) string) (found T, ok bool) {
	i := slices.IndexFunc(list, func(x T) bool { return host(x) == s.from })
	if i < 0 {
		i = slices.IndexFunc(list, func(x T) bool { return host(x) != s.own })
	}
	if i < 0 {
		return found, false
	}
	return list[i], true
}

// keepNames: sessions and passwords may still be sent to the names of both panels, so no site may get one of them.
func (m *Move) keepNames(ctx context.Context) error {
	here, err := namesIn(ctx, m.Here.Store, settingFormerNames)
	if err != nil {
		return err
	}
	current, err := m.Here.Setting(ctx, SettingHostname)
	if err != nil {
		return err
	}
	names := append(slices.Clone(here), m.names...)
	var kept []string
	for _, name := range names {
		if name != "" && name != current && !acme.IsAddress(name) && !slices.Contains(kept, name) {
			kept = append(kept, name)
		}
	}
	return saveNames(ctx, m.q, settingFormerNames, append([]string{}, kept[:min(len(kept), maxFormerNames)]...))
}

// readFormer keeps what the next steps replace.
func (m *Move) readFormer(ctx context.Context) (err error) {
	if m.former, err = readRebuildNotes(ctx, m.From.Store); err != nil {
		return err
	}
	if m.names, err = namesIn(ctx, m.From.Store, settingFormerNames); err != nil {
		return err
	}
	hostname, err := m.From.Setting(ctx, SettingHostname)
	if err != nil {
		return err
	}
	m.names = append([]string{hostname}, m.names...)
	host, err := m.From.Setting(ctx, settingBackupHost)
	if err != nil {
		return err
	}
	m.host = cmp.Or(host, firstBackupHost)
	for _, side := range []struct {
		of   *PanelCopy
		open *map[string]bool
	}{{&m.From, &m.unfinishedThere}, {&m.Here, &m.unfinishedHere}} {
		if *side.open, err = openRebuildItems(ctx, side.of.Queries); err != nil {
			return err
		}
	}
	return nil
}

func openRebuildItems(ctx context.Context, q *db.Queries) (map[string]bool, error) {
	items, err := q.ListRebuildItems(ctx)
	open := map[string]bool{}
	for _, i := range items {
		if i.State != RebuildDone && i.State != RebuildSkipped {
			open[i.Kind+" "+i.Name] = true
		}
	}
	return open, err
}

// isHere is false also for what an earlier return left half set up.
func (m *Move) isHere(kind, name string, present []string) bool {
	return slices.Contains(present, name) && !m.unfinishedThere[kind+" "+name] && !m.unfinishedHere[kind+" "+name]
}

// noteHost remembers where the last good backups of an item are: not at a panel that never finished setting it up.
func (m *Move) noteHost(kind, name string) {
	host := m.host
	if m.unfinishedThere[kind+" "+name] {
		host = cmp.Or(m.former.Hosts[kind+" "+name], firstBackupHost)
	}
	m.notes.Hosts[kind+" "+name] = host
}

// shareTargets makes the panel leave the backups of the other one alone.
func (m *Move) shareTargets(ctx context.Context) error {
	return errors.Join(
		m.q.SetSetting(ctx, db.SetSettingParams{Key: settingBackupHost, Value: newBackupHost()}),
		m.q.SetSetting(ctx, db.SetSettingParams{Key: settingReturnedAt, Value: strconv.FormatInt(m.at.Unix(), 10)}),
	)
}

// takenOver names the sites and stacks of this server that the backup knows, too.
func (m *Move) takenOver(ctx context.Context) (names []string, err error) {
	sites, err := m.From.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range sites {
		if !slices.Contains(m.Facts.Sites, s.Name) {
			continue
		}
		name := s.Name
		if s.State == "trashed" { // it came back after the backup
			name += " (in the trash of the backup: restore it from there in the panel, its files are still live)"
		}
		names = append(names, name)
	}
	stacks, err := m.From.ListStacks(ctx)
	for _, s := range stacks {
		if slices.Contains(m.Facts.Stacks, s.Name) {
			names = append(names, s.Name)
		}
	}
	return names, err
}
