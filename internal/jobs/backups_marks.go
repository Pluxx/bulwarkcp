package jobs

import (
	"context"
	"errors"
	"fmt"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

// MaxKept is how many backups of a site may be kept for good at one target. They all take up storage.
const MaxKept = 50

// KeepArgs marks one backup to be kept for good, or lifts that.
type KeepArgs struct {
	SiteID int64  `json:"site_id"`
	Place  string `json:"place,omitempty"` // FirstPlace if empty
	Backup string `json:"backup"`
	Keep   bool   `json:"keep"`
}

func backupMarks(ctx context.Context, q *db.Queries, siteID, targetID int64) (map[string]db.BackupMark, error) {
	rows, err := q.ListBackupMarks(ctx, db.ListBackupMarksParams{SiteID: siteID, TargetID: targetID})
	marks := map[string]db.BackupMark{}
	for _, row := range rows {
		marks[row.BackupID] = row
	}
	return marks, err
}

// HasSiteBackup says whether the site has this backup here. It also keeps out those of a deleted site with the same name.
func (p *BackupPlace) HasSiteBackup(ctx context.Context, d *Deps, site db.Site, format, id string) (SavedBackup, error) {
	list, err := p.List(ctx, d, site, format)
	if err != nil {
		return SavedBackup{}, err
	}
	return findBackup(list, id)
}

// Browse returns a part of one folder of the site's files in a snapshot. The agent checks that the snapshot is the site's.
func (p *BackupPlace) Browse(ctx context.Context, d *Deps, site db.Site, snapshot, path string, offset int) (ops.BackupBrowseOut, error) {
	if err := p.ready(ctx, d, FormatSnapshots); err != nil {
		return ops.BackupBrowseOut{}, err
	}
	out, err := d.Agent.BackupBrowse(ctx, ops.BackupBrowseIn{
		Site: site.Name, Repository: p.Target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud, Snapshot: snapshot, Path: path, Offset: offset,
	})
	return out, p.settle(ctx, d, out.Token, err)
}

func keepBackup(ctx context.Context, r *Run, a KeepArgs) error {
	site, err := liveSite(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	plan, place, err := OpenBackup(ctx, r.Store.Queries, r.Box, site.ID, a.Place)
	if err != nil {
		return err
	}
	list, err := place.List(ctx, r.Deps, site, plan.Format)
	if err != nil {
		return err
	}
	backup, err := findBackup(list, a.Backup)
	if err != nil {
		return err
	}
	if a.Keep && !backup.Kept && keptCount(list) >= MaxKept {
		return fmt.Errorf("%d backups are kept already; let one of them go first", MaxKept)
	}
	id := backup.ID
	if backup.Zip == nil {
		if id, err = tagSnapshot(ctx, r, site, place, id, a.Keep); err != nil {
			return err
		}
	}
	err = r.Store.SetBackupKeep(context.WithoutCancel(ctx), db.SetBackupKeepParams{SiteID: site.ID, TargetID: place.Target.ID, BackupID: id, Keep: flag(a.Keep)})
	if err != nil {
		return err
	}
	if a.Keep {
		r.Result = "The backup is kept for good"
	} else {
		r.Result = "The plan may remove the backup again"
	}
	return nil
}

func flag(on bool) int64 {
	if on {
		return 1
	}
	return 0
}

func keptCount(list []SavedBackup) (n int) {
	for _, b := range list {
		if b.Kept {
			n++
		}
	}
	return n
}

// tagSnapshot returns the new ID of the snapshot and moves what the panel knows about the old one along.
func tagSnapshot(ctx context.Context, r *Run, site db.Site, place *BackupPlace, snapshot string, keep bool) (string, error) {
	if err := place.ready(ctx, r.Deps, FormatSnapshots); err != nil {
		return "", err
	}
	out, err := r.Agent.BackupKeep(ctx, ops.BackupKeepIn{
		Site: site.Name, Repository: place.Target.Repository, Password: place.Password, Env: place.Env, Cloud: place.Cloud, Snapshot: snapshot, Keep: keep,
	})
	if err = place.settle(ctx, r.Deps, out.Token, err); err != nil {
		return "", err
	}
	if out.Snapshot == snapshot {
		return snapshot, nil
	}
	ctx = context.WithoutCancel(ctx)
	moved := r.Store.MoveBackupMark(ctx, db.MoveBackupMarkParams{ToID: out.Snapshot, SiteID: site.ID, TargetID: place.Target.ID, FromID: snapshot})
	notes, err := readNotes(ctx, r.Store, site.ID)
	if err != nil {
		return out.Snapshot, errors.Join(moved, err)
	}
	if dumps, ok := notes.Dumps[snapshot]; ok {
		notes.Dumps[out.Snapshot] = dumps
		delete(notes.Dumps, snapshot)
	}
	if target, ok := notes.Places[snapshot]; ok {
		notes.Places[out.Snapshot] = target
		delete(notes.Places, snapshot)
	}
	return out.Snapshot, errors.Join(moved, writeNotes(ctx, r, site.ID, notes))
}

func init() { Handle("backup.keep", keepBackup) }
