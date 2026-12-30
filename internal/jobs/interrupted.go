package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/store/db"
)

// pickUpInterrupted runs before the worker marks the jobs of a killed predecessor as failed, because that wipes their arguments. Some
// go on by themselves; what others left behind gets a state from which people can repair it.
func pickUpInterrupted(ctx context.Context, d *Deps) error {
	running, err := d.Store.ListJobs(ctx, db.ListJobsParams{State: new("running")})
	if err != nil {
		return err
	}
	problems := []error{failHalfMadeDatabases(ctx, d), d.Store.FailRunningRebuildItems(ctx, interruptedRebuild)}
	for _, job := range running {
		if err := pickUp(ctx, d, job); err != nil {
			problems = append(problems, fmt.Errorf("job %d: %w", job.ID, err))
		}
	}
	return errors.Join(problems...)
}

func pickUp(ctx context.Context, d *Deps, job db.Job) error {
	if job.Kind == FetchKind {
		return dropInterruptedFetch(ctx, d, job)
	}
	if job.Kind == DriveCopyKind {
		return dropInterruptedCopy(ctx, d, job)
	}
	if mine, err := pickUpApp(ctx, d, job); mine {
		return err
	}
	if job.SiteID != nil {
		if job.Kind == "backup.restore" {
			var a RestoreArgs
			if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &a); err != nil || !a.InPlace || !a.Files {
				return err
			}
		}
		return failHalfDoneSite(ctx, d, *job.SiteID, job.Kind)
	}
	if job.StackID != nil {
		return pickUpStack(ctx, d, job)
	}
	if job.Kind == workspaceKind {
		return failWorkspace(ctx, d, job)
	}
	if job.Kind == "firewall.block" { // canceled or not: the server may have the new ones already
		return reloadBlocks(ctx, d, time.Time{})
	}
	if job.Cancel != 0 {
		return nil
	}
	switch job.Kind {
	case phpCheckKind:
		var a phpCheckArgs
		if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &a); err != nil {
			return err
		}
		return repeatPHPCheck(ctx, d, a, interruptedText)
	case "php.rollback":
		var a phpRollbackArgs
		if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &a); err != nil {
			return err
		}
		return alertPHPStays(ctx, d, a, interruptedText)
	case panelBackup:
		return alertInterruptedPanelBackup(ctx, d)
	case backupCheck:
		var a backupCheckArgs
		if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &a); err != nil {
			return err
		}
		return checkTonight(ctx, d, a.TargetID)
	case "alert.notify":
		var a noticeArgs
		if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &a); err != nil {
			return err
		}
		return repeatNotice(ctx, d, a)
	}
	return nil
}

// repeatNotice counts as an attempt, in case the message itself is what kills the worker.
func repeatNotice(ctx context.Context, d *Deps, a noticeArgs) error {
	if a.Attempt >= len(noticeDelays) {
		return nil
	}
	a.Attempt++
	alert, err := d.Store.GetAlert(ctx, a.AlertID)
	if err != nil {
		return err
	}
	return enqueueNotice(ctx, d.Store.Queries, d.Box, alert.Severity, alert.Title, a, time.Time{})
}

// failHalfDoneSite: applying the settings of a failed site again brings it back with its scheduled commands.
func failHalfDoneSite(ctx context.Context, d *Deps, id int64, kind string) error {
	site, err := d.Store.GetSite(ctx, id)
	if err != nil {
		return err
	}
	pending := site.State == "pending"
	switch {
	case kind == "site.push" && site.State != "trashed":
		failSite(ctx, d, id, errors.New("the panel restarted while the staging files were copied to this site. It may be offline, with old and new files mixed. Push again, or put the previous files back from its newest folder .before-clone and apply its settings again"))
	case kind == "backup.restore" && site.State != "trashed" && !isOffline(site):
		failSite(ctx, d, id, errors.New("the panel restarted while a backup replaced the files of this site. It may be offline, with old and new files mixed. Restore the backup again"))
	case kind == "site.clone" && pending:
		failSite(ctx, d, id, errors.New("the panel restarted while this copy was made, so it is incomplete. Delete it and make a new one"))
	case kind == "site.create" && pending:
		failSite(ctx, d, id, errors.New("the panel restarted while it created this site. Apply its settings again, then add by hand what was to follow, such as its certificate, database or app"))
	case slices.Contains([]string{"site.apply", "site.suspend", "site.resume"}, kind) && site.State != "trashed":
		failSite(ctx, d, id, errors.New("the panel restarted while it changed this site, so the server may still have the previous settings. Apply its settings again"))
	case pending:
		failSite(ctx, d, id, errors.New("the panel restarted before this site was ready. Apply its settings again"))
	}
	return nil
}

// failHalfMadeDatabases: nothing creates one while the worker starts.
func failHalfMadeDatabases(ctx context.Context, d *Deps) error {
	rows, err := d.Store.ListDatabases(ctx)
	if err != nil {
		return err
	}
	r := &Run{Deps: d}
	for _, row := range rows {
		if row.State == DatabaseCreating {
			if err := setDatabaseState(ctx, r, row, DatabaseFailed); err != nil {
				return err
			}
		}
	}
	return nil
}
