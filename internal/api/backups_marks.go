package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const (
	maxBackupNote = 200
	maxMarks      = 500 // notes and kept backups of one site
)

// snapshotPlace finds the site's plan and target, for work on one backup. No plan means no backups.
func (s *Server) snapshotPlace(ctx context.Context, siteID int64, place string) (db.Site, db.BackupPlan, *jobs.BackupPlace, error) {
	site, err := s.site(ctx, siteID, false)
	if err != nil {
		return site, db.BackupPlan{}, nil, err
	}
	plan, p, err := s.backupPlace(ctx, siteID, place)
	if errors.Is(err, sql.ErrNoRows) {
		err = errNotFound
	}
	return site, plan, p, err
}

// knownBackupID takes a snapshot ID, or the SHA-256 of a ZIP, which has the same shape.
func knownBackupID(id string) error {
	if validate.SnapshotID(id) != nil {
		return badInput("id", "Choose a backup from the list.")
	}
	return nil
}

// BrowseBackup lists one folder of the site's files in a snapshot. A ZIP can't be read in parts.
func (s *Server) BrowseBackup(ctx context.Context, in apigen.BrowseBackupRequestObject) (apigen.BrowseBackupResponseObject, error) {
	p := in.Params
	if err := errors.Join(knownBackupID(p.Snapshot), relPath("path", p.Path)); err != nil {
		return nil, err
	}
	offset := deref(p.Offset)
	if offset < 0 || offset > 1_000_000 {
		return nil, badInput("offset", "The offset is out of range.")
	}
	site, plan, place, err := s.snapshotPlace(ctx, in.SiteID, string(deref(p.Place)))
	if err != nil {
		return nil, err
	}
	// A deleted site with the same name shares the tag, and its snapshots are not this site's: only then the list has to be read.
	reused, err := s.Store.IsRetiredName(ctx, site.Name)
	if err != nil {
		return nil, err
	}
	if reused != 0 {
		if _, err := place.HasSiteBackup(ctx, s.deps(), site, plan.Format, p.Snapshot); err != nil {
			return nil, errNotFound
		}
	}
	found, err := place.Browse(ctx, s.deps(), site, p.Snapshot, p.Path, offset)
	if err != nil && who(ctx).Customer != nil { // the message may name where backups go
		return nil, problem(http.StatusBadGateway, "failed", "The backup can't be read at the moment. Ask your administrator.")
	}
	if errors.Is(err, jobs.ErrCloudOff) {
		return nil, errCloudOff
	}
	if err != nil {
		return nil, err
	}
	out := apigen.BrowseBackup200JSONResponse{Next: found.Next, Entries: []apigen.BackupEntry{}}
	for _, e := range found.Entries {
		out.Entries = append(out.Entries, apigen.BackupEntry{Name: e.Name, Dir: e.Dir, Link: e.Link, Size: e.Size, Modified: e.Modified})
	}
	return out, nil
}

// cleanNote keeps a note to one line.
func cleanNote(text string) (string, error) {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > maxBackupNote || !utf8.ValidString(text) || strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) {
		return "", badInput("note", "Enter one line of up to %d characters.", maxBackupNote)
	}
	return text, nil
}

// roomForMark stops a site from filling the database with notes.
func (s *Server) roomForMark(ctx context.Context, siteID int64) error {
	n, err := s.Store.CountBackupMarks(ctx, siteID)
	if err == nil && n >= maxMarks {
		return problem(http.StatusConflict, "limit", "This site has too many notes and kept backups. Remove some first.")
	}
	return err
}

// SetBackupNote takes a note for any ID of the site's own list; one that does not exist is never shown.
func (s *Server) SetBackupNote(ctx context.Context, in apigen.SetBackupNoteRequestObject) (apigen.SetBackupNoteResponseObject, error) {
	text, err := cleanNote(in.Body.Note)
	if err := errors.Join(knownBackupID(in.Body.ID), err); err != nil {
		return nil, err
	}
	_, _, place, err := s.snapshotPlace(ctx, in.SiteID, string(deref(in.Body.Place)))
	if err != nil {
		return nil, err
	}
	note(ctx, "backup", in.Body.ID)
	if text == "" {
		return apigen.SetBackupNote204Response{}, s.Store.ClearBackupNote(ctx, db.ClearBackupNoteParams{SiteID: in.SiteID, TargetID: place.Target.ID, BackupID: in.Body.ID})
	}
	if err := s.roomForMark(ctx, in.SiteID); err != nil {
		return nil, err
	}
	return apigen.SetBackupNote204Response{}, s.Store.SetBackupNote(ctx, db.SetBackupNoteParams{SiteID: in.SiteID, TargetID: place.Target.ID, BackupID: in.Body.ID, Note: text})
}

// SetBackupKeep runs as a job, because restic has to rewrite the snapshot. Lifting it lets the backup go again, so it asks like a
// shorter plan does.
func (s *Server) SetBackupKeep(ctx context.Context, in apigen.SetBackupKeepRequestObject) (apigen.SetBackupKeepResponseObject, error) {
	if err := knownBackupID(in.Body.ID); err != nil {
		return nil, err
	}
	place := string(deref(in.Body.Place))
	if _, _, _, err := s.snapshotPlace(ctx, in.SiteID, place); err != nil {
		return nil, err
	}
	if !in.Body.Keep {
		if err := s.recentlyConfirmed(ctx, who(ctx)); err != nil {
			return nil, err
		}
	} else if err := s.roomForMark(ctx, in.SiteID); err != nil {
		return nil, err
	}
	note(ctx, "backup", in.Body.ID)
	note(ctx, "keep", in.Body.Keep)
	title := "Keep a backup of"
	if !in.Body.Keep {
		title = "Release a kept backup of"
	}
	ref, err := s.backupJob(ctx, in.SiteID, "backup.keep", title, jobs.KeepArgs{SiteID: in.SiteID, Place: place, Backup: in.Body.ID, Keep: in.Body.Keep})
	return apigen.SetBackupKeep202JSONResponse(ref), err
}
