package jobs

import (
	"context"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

// ZipPassword returns "" for a plan whose files are not encrypted.
func ZipPassword(box *secrets.Box, plan db.BackupPlan) (string, error) {
	if len(plan.ZipPasswordEnc) == 0 {
		return "", nil
	}
	password, err := box.Open(ZipPasswordLabel(plan.SiteID), plan.ZipPasswordEnc)
	return string(password), err
}

// FilePassword is the one the file was made with, whatever the plan says today.
func FilePassword(box *secrets.Box, f db.BackupFile) (string, error) {
	if len(f.PasswordEnc) == 0 {
		return "", nil
	}
	password, err := box.Open(filePasswordLabel(f.TargetID, f.Name), f.PasswordEnc)
	return string(password), err
}

// storeZip sends the packed file to a place.
func (s *backupSource) storeZip(ctx context.Context, p *BackupPlace) error {
	d, zip := s.run.Deps, s.zip
	out, err := d.Agent.BackupZipStore(ctx, ops.BackupZipStoreIn{Site: s.site.Name, Repository: p.Target.Repository, Env: p.Env, Cloud: p.Cloud, Name: zip.Name})
	if err = p.settle(ctx, d, out.Token, err); err != nil {
		return err
	}
	file := db.AddBackupFileParams{SiteID: s.site.ID, TargetID: p.Target.ID, Name: zip.Name, Sha256: zip.Sha256, Size: zip.Size, CreatedAt: s.packed.Unix()}
	if s.password != "" {
		file.PasswordEnc = d.Box.Seal(filePasswordLabel(p.Target.ID, zip.Name), []byte(s.password))
	}
	if err := d.Store.AddBackupFile(context.WithoutCancel(ctx), file); err != nil {
		return fmt.Errorf("the ZIP is stored, but the panel could not note it: %w", err)
	}
	return nil
}

func (s *backupSource) removeOld(ctx context.Context, p *BackupPlace) error {
	d := s.run.Deps
	files, err := d.Store.ListBackupFiles(ctx, db.ListBackupFilesParams{SiteID: s.site.ID, TargetID: p.Target.ID})
	if err != nil {
		return err
	}
	if files, err = ownFiles(ctx, d.Store, files); err != nil {
		return err
	}
	if files, err = withoutKept(ctx, d, s.site.ID, p.Target.ID, files); err != nil {
		return err
	}
	for part := range slices.Chunk(outdatedFiles(files, s.plan), 500) {
		var names []string
		for _, f := range part {
			names = append(names, f.Name)
		}
		out, err := d.Agent.BackupZipDelete(ctx, ops.BackupZipDeleteIn{Site: s.site.Name, Repository: p.Target.Repository, Env: p.Env, Cloud: p.Cloud, Names: names})
		if err = p.settle(ctx, d, out.Token, err); err != nil {
			return err
		}
		for _, f := range part {
			if err := d.Store.DeleteBackupFile(context.WithoutCancel(ctx), f.ID); err != nil {
				return err
			}
			s.removed = append(s.removed, f.Sha256)
		}
		s.run.Printf("%d old ZIP files removed", len(part))
	}
	return nil
}

// withoutKept leaves out the files that somebody keeps for good. The others are counted without them, so they are never more.
func withoutKept(ctx context.Context, d *Deps, siteID, targetID int64, files []db.BackupFile) ([]db.BackupFile, error) {
	marks, err := backupMarks(ctx, d.Store.Queries, siteID, targetID)
	return slices.DeleteFunc(files, func(f db.BackupFile) bool { return marks[f.Sha256].Keep != 0 }), err
}

// outdatedFiles follows the rules of "restic forget" that the agent uses for snapshots: everything of the last two days stays, and
// the newest file of each of the last days, weeks and months that have one. files start with the newest.
func outdatedFiles(files []db.BackupFile, p db.BackupPlan) (outdated []db.BackupFile) {
	if len(files) == 0 {
		return nil
	}
	rules := []*struct {
		left   int64
		period func(time.Time) string
		last   string
	}{
		{left: p.KeepDaily, period: func(t time.Time) string { return t.Format(time.DateOnly) }},
		{left: p.KeepWeekly, period: func(t time.Time) string { y, w := t.ISOWeek(); return fmt.Sprint(y, "-", w) }},
		{left: p.KeepMonthly, period: func(t time.Time) string { return t.Format("2006-01") }},
	}
	recent := time.Unix(files[0].CreatedAt, 0).AddDate(0, 0, -2)
	for _, f := range files {
		at := time.Unix(f.CreatedAt, 0)
		keep := at.After(recent)
		for _, r := range rules {
			if period := r.period(at); r.left > 0 && period != r.last {
				keep, r.last = true, period
				r.left--
			}
		}
		if !keep {
			outdated = append(outdated, f)
		}
	}
	return outdated
}

func (p *BackupPlace) restoreZip(ctx context.Context, d *Deps, site db.Site, f db.BackupFile, inPlace bool, most int64) error {
	if err := p.ready(ctx, d, FormatZip); err != nil {
		return err
	}
	password, err := FilePassword(d.Box, f)
	if err != nil {
		return err
	}
	_, err = d.Agent.BackupZipRestore(ctx, ops.BackupZipRestoreIn{
		Site: site.Name, Repository: p.Target.Repository, Env: p.Env, Cloud: p.Cloud, Name: f.Name, Size: f.Size, Sha256: f.Sha256, Password: password, InPlace: inPlace, MaxBytes: most,
	})
	return p.settle(ctx, d, "", err)
}

// dropZips removes what is packed or fetched on the way, which can be as large as the site.
func dropZips(ctx context.Context, r *Run, site string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	if _, err := r.Agent.BackupZipDrop(ctx, ops.BackupZipDropIn{Site: site}); err != nil {
		r.Printf("The temporary copy of the ZIP could not be deleted: %v", err)
	}
}
