package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

const (
	stackBackup   = "stack.backup"
	stackRestore  = "stack.restore"
	stackModule   = "stack.module"
	stackUpgrade  = "stack.upgrade"
	stackSave     = "stack.savegame"
	stackSavePack = "stack.savepack"
)

// Why a snapshot of a stack was made, besides planned and manual ones.
const (
	beforeRestore = "restore"
	beforeModule  = "module" // and an update of the app; the database allows no other word
)

type StackBackupArgs struct {
	StackID int64 `json:"stack_id"`
}

func StackBackupSpec(stack db.Stack) Spec {
	return Spec{Kind: stackBackup, Title: "Back up stack " + stack.Name, Lock: StackLock(stack.ID), StackID: &stack.ID, Args: StackBackupArgs{StackID: stack.ID}}
}

// StackPlace is the backup plan of a stack with its target.
type StackPlace struct {
	*BackupPlace
	Plan db.StackBackupPlan
}

// OpenStackPlace returns sql.ErrNoRows for a stack without a plan.
func OpenStackPlace(ctx context.Context, q *db.Queries, box *secrets.Box, stackID int64) (*StackPlace, error) {
	plan, err := q.GetStackBackupPlan(ctx, stackID)
	if err != nil {
		return nil, err
	}
	target, err := q.GetBackupTarget(ctx, plan.TargetID)
	if err != nil {
		return nil, err
	}
	place, err := OpenTarget(box, target)
	return &StackPlace{place, plan}, err
}

// StackBackupWorks says whether the stack has an active plan whose target takes a backup right now.
func StackBackupWorks(ctx context.Context, q *db.Queries, stackID int64) (bool, error) {
	plan, err := q.GetStackBackupPlan(ctx, stackID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || plan.Enabled == 0 {
		return false, err
	}
	target, err := q.GetBackupTarget(ctx, plan.TargetID)
	if err != nil {
		return false, err
	}
	return target.SignedOut == 0 && (!NeedsCloud(target.Repository, FormatSnapshots) || features.EnabledIn(ctx, q, "cloud")), nil
}

// StackSnapshot is a snapshot at the target with what the panel noted about it. Settings is nil if it noted nothing.
type StackSnapshot struct {
	ops.Snapshot
	Settings *db.StackBackup
}

// Snapshots lists those of a stack, newest first, also those of a stack of this name on a lost server.
func (p *StackPlace) Snapshots(ctx context.Context, d *Deps, stack db.Stack) ([]StackSnapshot, error) {
	if err := p.ready(ctx, d, FormatSnapshots); err != nil {
		return nil, err
	}
	out, err := d.Agent.StackBackupList(ctx, ops.StackBackupListIn{Name: stack.Name, Repository: p.Target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud})
	if err = p.settle(ctx, d, out.Token, err); err != nil {
		return nil, err
	}
	notes, err := d.Store.ListStackBackups(ctx, db.ListStackBackupsParams{StackID: stack.ID, TargetID: p.Target.ID})
	if err != nil {
		return nil, err
	}
	list := make([]StackSnapshot, 0, len(out.Snapshots))
	for _, s := range out.Snapshots {
		found := StackSnapshot{Snapshot: s}
		if i := slices.IndexFunc(notes, func(n db.StackBackup) bool { return n.Snapshot == s.ID }); i >= 0 {
			found.Settings = &notes[i]
		}
		list = append(list, found)
	}
	slices.SortStableFunc(list, func(a, b StackSnapshot) int {
		return SavedBackup{Time: b.Time}.at().Compare(SavedBackup{Time: a.Time}.at())
	})
	return list, nil
}

// save makes a snapshot and notes the version of the stack that it belongs to. A reason marks a safety copy, which pushes out no other.
func (p *StackPlace) save(ctx context.Context, r *Run, stack db.Stack, reason string) (ops.StackBackupOut, error) {
	if err := p.ready(ctx, r.Deps, FormatSnapshots); err != nil {
		return ops.StackBackupOut{}, err
	}
	if err := installRestic(ctx, r); err != nil {
		return ops.StackBackupOut{}, err
	}
	host, err := r.Store.Setting(ctx, settingBackupHost)
	if err != nil {
		return ops.StackBackupOut{}, err
	}
	if err := beforeAppBackup(ctx, r, stack); err != nil {
		return ops.StackBackupOut{}, err
	}
	out, err := r.Agent.StackBackup(ctx, ops.StackBackupIn{
		Name: stack.Name, Repository: p.Target.Repository, Password: p.Password, Env: p.Env, Cloud: p.Cloud, Host: host, KeepAll: reason != "", Stop: p.Plan.Stop != 0,
		KeepDaily: int(p.Plan.KeepDaily), KeepWeekly: int(p.Plan.KeepWeekly), KeepMonthly: int(p.Plan.KeepMonthly),
	})
	if err = p.settle(ctx, r.Deps, out.Token, err); err != nil {
		return out, err
	}
	ports, err := encodePorts(StackPorts(stack.Ports))
	if err != nil {
		return out, err
	}
	err = r.Store.AddStackBackup(context.WithoutCancel(ctx), db.AddStackBackupParams{
		Snapshot: out.Snapshot, TargetID: p.Target.ID, StackID: stack.ID, Reason: reason, Recipe: stack.Recipe, Compose: stack.Compose, FieldsEnc: stack.FieldsEnc,
		EnvEnc: stack.EnvEnc, Limits: stack.Limits, Ports: ports, Modules: stack.Modules, CreatedAt: time.Now().Unix(),
	})
	if err != nil {
		return out, fmt.Errorf("the snapshot is stored, but not the settings that belong to it: %w", err)
	}
	return out, nil
}

// forgetGone removes the notes about snapshots that the target no longer has. made has just been stored: a list without it can't be right.
func (p *StackPlace) forgetGone(ctx context.Context, r *Run, stack db.Stack, made string) error {
	list, err := p.Snapshots(ctx, r.Deps, stack)
	if err != nil {
		return err
	}
	there := map[string]bool{}
	for _, s := range list {
		there[s.ID] = true
	}
	if !there[made] {
		return errors.New("the new snapshot is not in the list")
	}
	notes, err := r.Store.ListStackBackups(ctx, db.ListStackBackupsParams{StackID: stack.ID, TargetID: p.Target.ID})
	if err != nil {
		return err
	}
	for _, n := range notes {
		if there[n.Snapshot] {
			continue
		}
		if err := r.Store.DeleteStackBackup(ctx, db.DeleteStackBackupParams{TargetID: p.Target.ID, Snapshot: n.Snapshot}); err != nil {
			return err
		}
	}
	return nil
}

var errNoStackPlan = errors.New("this stack has no backup plan; make one first")

func backUpStack(ctx context.Context, r *Run, a StackBackupArgs) error {
	stack, err := r.Store.GetStack(ctx, a.StackID)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("the stack was deleted meanwhile")
	}
	if err != nil {
		return err
	}
	if !hasData(stack) {
		return fmt.Errorf("the stack %s was never set up, or is being deleted", stack.Name)
	}
	ctx, scrub, err := stackSession(ctx, r, stack)
	if err != nil {
		return err
	}
	place, err := OpenStackPlace(ctx, r.Store.Queries, r.Box, stack.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return errNoStackPlan
	}
	if err == nil {
		err = saveOnPlan(ctx, r, stack, place)
	}
	if err != nil {
		err = errors.New(scrub(err.Error()))
	}
	clean := context.WithoutCancel(ctx)
	if err != nil && ctx.Err() != nil {
		return errors.Join(err, stackBackupStopped(clean, r, stack))
	}
	return errors.Join(err, reportStackBackup(clean, r.Deps, stack, err))
}

// hasData: a failed stack may have been set up before, and the agent says so if it wasn't.
func hasData(stack db.Stack) bool {
	return stack.State == StackActive || stack.State == StackStopped || stack.State == StackFailed
}

func saveOnPlan(ctx context.Context, r *Run, stack db.Stack, place *StackPlace) error {
	start := time.Now()
	if err := r.Store.SetStackBackupStarted(ctx, db.SetStackBackupStartedParams{LastRunAt: start.Unix(), StackID: stack.ID}); err != nil {
		return err
	}
	out, err := place.save(ctx, r, stack, "")
	if err != nil {
		return err
	}
	stored := out.Stored
	if stored < 0 {
		stored = place.Plan.StoredBytes
	}
	if err := r.Store.SetStackBackupOk(context.WithoutCancel(ctx), db.SetStackBackupOkParams{LastOkAt: time.Now().Unix(), StoredBytes: stored, StackID: stack.ID}); err != nil {
		return err
	}
	r.Result = fmt.Sprintf("Snapshot %.8s, %.1f MB, %s, not verified", out.Snapshot, float64(out.Size)/(1<<20), time.Since(start).Round(time.Second))
	if err := place.forgetGone(ctx, r, stack, out.Snapshot); err != nil {
		r.Printf("Notes about old backups could not be removed: %v", err)
	}
	return nil
}

func stackBackupAlertKey(stackID int64) string { return fmt.Sprintf("stack-backup:%d", stackID) }

// ForgetStackBackupAlert is for a stack or plan that is gone.
func ForgetStackBackupAlert(ctx context.Context, d *Deps, stackID int64) error {
	return ClearAlert(ctx, d, stackBackupAlertKey(stackID))
}

func reportStackBackup(ctx context.Context, d *Deps, stack db.Stack, failure error) error {
	if failure == nil {
		return ForgetStackBackupAlert(ctx, d, stack.ID)
	}
	// The reason stays in the job: it can name the repository, and alerts leave the server.
	return raiseStackBackupAlert(ctx, d, stack, "Backup of the Docker stack "+stack.Name+" failed", "Open the job list to see why. The panel tries again at the next scheduled time.")
}

func raiseStackBackupAlert(ctx context.Context, d *Deps, stack db.Stack, title, detail string) error {
	return RaiseAlert(ctx, d, Alert{Key: stackBackupAlertKey(stack.ID), Severity: "critical", Title: title, Detail: detail})
}

func alertInterruptedStackBackup(ctx context.Context, d *Deps, stack db.Stack) error {
	return raiseStackBackupAlert(ctx, d, stack, "Backup of the Docker stack "+stack.Name+" was interrupted", "The panel restarted while it ran. Start it again on the page of the stack.")
}

// stackBackupStopped tells a person's cancel, which needs no alert, from the worker shutting down.
func stackBackupStopped(ctx context.Context, r *Run, stack db.Stack) error {
	job, err := r.Store.GetJob(ctx, r.Job.ID)
	if err == nil && job.Cancel != 0 {
		return nil
	}
	return alertInterruptedStackBackup(ctx, r.Deps, stack)
}

// enqueueDueStackBackups adds one at a time: each may stop its stack, and a night full of them must not keep people's jobs waiting.
func enqueueDueStackBackups(ctx context.Context, d *Deps, now time.Time) error {
	if !features.Enabled(ctx, d.Store, "docker") {
		return nil
	}
	rows, err := d.Store.ListActiveStackBackupPlans(ctx)
	if err != nil {
		return err
	}
	rows = slices.DeleteFunc(rows, func(row db.ListActiveStackBackupPlansRow) bool {
		return !dueSince(row.StackBackupPlan.Hour, max(row.StackBackupPlan.LastRunAt, row.StackBackupPlan.ChangedAt), now)
	})
	if len(rows) == 0 {
		return nil
	}
	if open, err := d.Store.OpenStackBackupJobs(ctx); err != nil || open > 0 {
		return err
	}
	if soon, err := restartsSoon(ctx, d, now); err != nil || soon { // they run after the restart
		return err
	}
	slices.SortStableFunc(rows, func(a, b db.ListActiveStackBackupPlansRow) int {
		return int(a.StackBackupPlan.LastRunAt - b.StackBackupPlan.LastRunAt)
	})
	next := rows[0]
	err = d.Store.Tx(ctx, func(q *db.Queries) error {
		id := next.StackBackupPlan.StackID
		if err := q.SetStackBackupStarted(ctx, db.SetStackBackupStartedParams{LastRunAt: now.Unix(), StackID: id}); err != nil {
			return err
		}
		spec := StackBackupSpec(db.Stack{ID: id, Name: next.Name})
		spec.Actor = "system"
		_, err := Enqueue(ctx, q, d.Box, spec)
		return err
	})
	if err != nil {
		return err
	}
	Wake()
	return nil
}

// pickUpStack is for jobs that the end of the worker cut off. A stack that a change left as pending may have containers and data of
// either version. Except for stack.apply, the database still has the settings from before.
func pickUpStack(ctx context.Context, d *Deps, job db.Job) error {
	if !slices.Contains([]string{stackBackup, stackRestore, stackModule, stackUpgrade, stackSave, "stack.apply", "stack.delete"}, job.Kind) {
		return nil
	}
	stack, err := d.Store.GetStack(ctx, *job.StackID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if job.Kind == stackBackup {
		if job.Cancel != 0 {
			return nil
		}
		return alertInterruptedStackBackup(ctx, d, stack)
	}
	if job.Kind == "stack.delete" {
		if stack.State != StackDeleting {
			return nil
		}
		return SetStackState(ctx, d, stack.ID, StackFailed, "The panel restarted while this stack was deleted. Delete it again.")
	}
	if job.Kind == "stack.apply" && stack.State == StackPending { // only this job knows the settings from before
		var a StackArgs
		if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &a); err != nil {
			return err
		}
		if a.Previous == nil {
			return SetStackState(ctx, d, stack.ID, StackFailed, "The panel restarted while this stack was started for the first time. Start it again.")
		}
		stack = *a.Previous
		stack.State = StackPending
	}
	if stack.Ports, err = encodePorts(StackPorts(stack.Ports)); err != nil {
		return err
	}
	if stack.State == StackPending {
		safety, err := d.Store.LastSafetyBackup(ctx, stack.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if safety.CreatedAt < job.StartedAt {
			safety.Snapshot = ""
		}
		if job.Kind == stackSave {
			if _, err := d.Agent.StackSaveEnd(ctx, ops.StackSaveEndIn{Name: stack.Name}); err != nil {
				d.Log.Warn("bring back the world from before", "stack", stack.Name, "error", err)
			}
		}
		stack.State = StackFailed
		stack.LastError = "The panel restarted while this stack was changed. Its settings are those from before. Start it to go on with them." + safetyText(safety.Snapshot)
	}
	if err := storeStackAlone(ctx, d, stack); err != nil {
		return err
	}
	return publishStack(ctx, d, stack.ID, stack.State)
}

// safetyText is a sentence to add to a message, or nothing without a snapshot.
func safetyText(snapshot string) string {
	if snapshot == "" {
		return ""
	}
	return fmt.Sprintf(" The data from before is in snapshot %.8s; you can restore it under Backups.", snapshot)
}

func findStackSnapshot(list []StackSnapshot, prefix string) (StackSnapshot, error) {
	found := slices.DeleteFunc(slices.Clone(list), func(s StackSnapshot) bool { return !strings.HasPrefix(s.ID, prefix) })
	if len(found) != 1 {
		return StackSnapshot{}, fmt.Errorf("this stack has no single backup %s; reload the list", prefix)
	}
	return found[0], nil
}

// FindStackBackup returns the note about a snapshot, whose ID may be shortened, or sql.ErrNoRows if there is no single one.
func FindStackBackup(ctx context.Context, q *db.Queries, stackID, targetID int64, prefix string) (db.StackBackup, error) {
	notes, err := q.ListStackBackups(ctx, db.ListStackBackupsParams{StackID: stackID, TargetID: targetID})
	if err != nil {
		return db.StackBackup{}, err
	}
	notes = slices.DeleteFunc(notes, func(n db.StackBackup) bool { return !strings.HasPrefix(n.Snapshot, prefix) })
	if len(notes) != 1 {
		return db.StackBackup{}, sql.ErrNoRows
	}
	return notes[0], nil
}

func init() {
	Handle(stackBackup, backUpStack)
	Every("stack backups", 10*time.Minute, func(ctx context.Context, d *Deps) error { return enqueueDueStackBackups(ctx, d, clock.Now()) })
}
