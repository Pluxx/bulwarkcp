package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

const (
	panelBackup         = "panel.backup"
	panelBackupAlertKey = "panel-backup"
	// panelBackupLate leaves room for one night that failed and for a queue full of other backups.
	panelBackupLate = 50 * time.Hour
	// panelBackupTime is how long one may wait and run before its absence counts.
	panelBackupTime = 2 * time.Hour

	panelPasswordLabel = "panel-backup:password"
)

func PanelBackupSpec() Spec {
	return Spec{Kind: panelBackup, Title: "Back up the panel", Lock: panelBackup, Args: struct{}{}}
}

// OpenPanelPlace returns sql.ErrNoRows without a plan.
func OpenPanelPlace(ctx context.Context, q *db.Queries, box *secrets.Box) (plan db.PanelBackupPlan, p *BackupPlace, err error) {
	if plan, err = q.GetPanelBackupPlan(ctx); err != nil {
		return plan, nil, err
	}
	target, err := q.GetBackupTarget(ctx, plan.TargetID)
	if err != nil {
		return plan, nil, err
	}
	if p, err = OpenTarget(box, target); err != nil {
		return plan, nil, err
	}
	password, err := box.Open(panelPasswordLabel, plan.PasswordEnc)
	p.Password = string(password) // the admin who created the target knows the other one
	return plan, p, err
}

func SealPanelPassword(box *secrets.Box, password string) []byte {
	return box.Seal(panelPasswordLabel, []byte(password))
}

// ChangePanelPassword makes the panel's repository at a target accept a new password, if there is one already.
func ChangePanelPassword(ctx context.Context, d *Deps, plan db.PanelBackupPlan, targetID int64, next string) error {
	before, err := d.Box.Open(panelPasswordLabel, plan.PasswordEnc)
	if err != nil {
		return err
	}
	target, err := d.Store.GetBackupTarget(ctx, targetID)
	if err != nil {
		return err
	}
	p, err := OpenTarget(d.Box, target)
	if err != nil {
		return err
	}
	if err := p.ready(ctx, d, FormatSnapshots); err != nil {
		return err
	}
	out, err := d.Agent.PanelBackupPassword(ctx, ops.PanelBackupPasswordIn{Repository: target.Repository, Password: string(before), NewPassword: next, Env: p.Env, Cloud: p.Cloud})
	if plan.LastRunAt == 0 && ops.ErrorCode(err) == ops.ResticMissing { // the first backup installs it
		err = nil
	}
	return p.settle(ctx, d, out.Token, err)
}

// PanelSnapshots lists the backups of the panel at this place.
func (p *BackupPlace) PanelSnapshots(ctx context.Context, d *Deps) ([]ops.Snapshot, error) {
	if err := p.ready(ctx, d, FormatSnapshots); err != nil {
		return nil, err
	}
	out, err := d.Agent.PanelBackupList(ctx, ops.PanelBackupListIn{Repository: p.Target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud})
	return out.Snapshots, p.settle(ctx, d, out.Token, err)
}

func backUpPanel(ctx context.Context, r *Run, _ struct{}) error {
	err := savePanel(ctx, r)
	clean := context.WithoutCancel(ctx)
	if err != nil && ctx.Err() != nil {
		job, lookErr := r.Store.GetJob(clean, r.Job.ID)
		if lookErr == nil && job.Cancel != 0 {
			return err
		}
		return errors.Join(err, alertInterruptedPanelBackup(clean, r.Deps))
	}
	if err != nil {
		// The reason stays in the job: it can name the repository, and alerts leave the server.
		return errors.Join(err, raisePanelBackupAlert(clean, r.Deps, "The backup of the panel failed", "Open the job list to see why. The panel tries again at the next scheduled time."))
	}
	return ForgetPanelBackupAlert(clean, r.Deps)
}

func savePanel(ctx context.Context, r *Run) error {
	start := time.Now()
	if err := r.Store.SetPanelBackupStarted(ctx, start.Unix()); err != nil {
		return err
	}
	plan, place, err := OpenPanelPlace(ctx, r.Store.Queries, r.Box)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("the panel has no backup target; choose one first")
	}
	if err != nil {
		return err
	}
	if err := place.ready(ctx, r.Deps, FormatSnapshots); err != nil {
		return err
	}
	if err := installRestic(ctx, r); err != nil {
		return err
	}
	host, err := r.Store.Setting(ctx, settingBackupHost)
	if err != nil {
		return err
	}
	out, err := r.Agent.PanelBackup(ctx, ops.PanelBackupIn{
		Repository: place.Target.Repository, Password: place.Password, Env: place.Env, Cloud: place.Cloud, Host: host,
		KeepDaily: int(plan.KeepDaily), KeepWeekly: int(plan.KeepWeekly), KeepMonthly: int(plan.KeepMonthly),
	})
	if err = place.settle(ctx, r.Deps, out.Token, err); err != nil {
		return err
	}
	stored := out.Stored
	if stored < 0 {
		stored = plan.StoredBytes
	}
	r.Result = fmt.Sprintf("Snapshot %.8s, %s, not verified", out.Snapshot, time.Since(start).Round(time.Second))
	return r.Store.SetPanelBackupOk(context.WithoutCancel(ctx), db.SetPanelBackupOkParams{LastOkAt: time.Now().Unix(), StoredBytes: stored, TargetID: plan.TargetID})
}

// ForgetPanelBackupAlert is for a backup that works again, or a plan that is switched off.
func ForgetPanelBackupAlert(ctx context.Context, d *Deps) error {
	return ClearAlert(ctx, d, panelBackupAlertKey)
}

func raisePanelBackupAlert(ctx context.Context, d *Deps, title, detail string) error {
	return RaiseAlert(ctx, d, Alert{Key: panelBackupAlertKey, Severity: "critical", Title: title, Detail: detail})
}

func alertInterruptedPanelBackup(ctx context.Context, d *Deps) error {
	return raisePanelBackupAlert(ctx, d, "The backup of the panel was interrupted", "The panel restarted while it ran. Start it again under Backups.")
}

func enqueueDuePanelBackup(ctx context.Context, d *Deps, now time.Time) error {
	plan, err := d.Store.GetPanelBackupPlan(ctx)
	if errors.Is(err, sql.ErrNoRows) || err == nil && plan.Enabled == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	if !dueSince(plan.Hour, plan.LastRunAt, now) {
		return warnOfLatePanelBackup(ctx, d, plan, now)
	}
	if open, err := d.Store.CountOpenJobsOfKind(ctx, panelBackup); err != nil || open > 0 {
		return err
	}
	if soon, err := restartsSoon(ctx, d, now); err != nil || soon { // it runs after the restart
		return err
	}
	err = d.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetPanelBackupStarted(ctx, now.Unix()); err != nil {
			return err
		}
		spec := PanelBackupSpec()
		spec.Actor = "system"
		_, err := Enqueue(ctx, q, d.Box, spec)
		return err
	})
	if err == nil {
		Wake()
	}
	return err
}

// warnOfLatePanelBackup is for backups that never fail because they never get to run.
func warnOfLatePanelBackup(ctx context.Context, d *Deps, plan db.PanelBackupPlan, now time.Time) error {
	if !panelBackupIsLate(plan, now) {
		return nil
	}
	return raisePanelBackupAlert(ctx, d, "The panel has had no backup for more than two days", "Look at the job list for what keeps it from running, then start it under Backups.")
}

func panelBackupIsLate(p db.PanelBackupPlan, now time.Time) bool {
	return p.LastOkAt > 0 && now.Sub(time.Unix(p.LastOkAt, 0)) > panelBackupLate && now.Sub(time.Unix(p.LastRunAt, 0)) > panelBackupTime
}

func init() {
	Handle(panelBackup, backUpPanel)
	Every("panel backup", 10*time.Minute, func(ctx context.Context, d *Deps) error { return enqueueDuePanelBackup(ctx, d, clock.Now()) })
}
