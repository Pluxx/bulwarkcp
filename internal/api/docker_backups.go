package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

var errNoStackPlan = &Problem{Status: http.StatusConflict, Code: "no_backup_plan", Message: "Make a backup plan for this stack first."}

func stackPlanOut(p db.StackBackupPlan) apigen.StackBackupPlan {
	return apigen.StackBackupPlan{
		TargetID: p.TargetID, Hour: int(p.Hour), KeepDaily: int(p.KeepDaily), KeepWeekly: int(p.KeepWeekly), KeepMonthly: int(p.KeepMonthly),
		Stop: p.Stop != 0, Enabled: p.Enabled != 0, LastRunAt: &p.LastRunAt, LastOkAt: &p.LastOkAt, StoredBytes: &p.StoredBytes,
	}
}

func (s *Server) GetStackBackupPlan(ctx context.Context, in apigen.GetStackBackupPlanRequestObject) (apigen.GetStackBackupPlanResponseObject, error) {
	p, err := s.Store.GetStackBackupPlan(ctx, in.ID)
	return apigen.GetStackBackupPlan200JSONResponse(stackPlanOut(p)), notFoundOr(err)
}

// losesStackBackups is losesBackups for a stack.
func losesStackBackups(old db.StackBackupPlan, next db.SetStackBackupPlanParams) bool {
	return next.KeepDaily < old.KeepDaily || next.KeepWeekly < old.KeepWeekly || next.KeepMonthly < old.KeepMonthly ||
		old.Enabled != 0 && next.Enabled == 0
}

// newPlaceHasStackBackups is newPlaceHasBackups for a stack. After its plan was deleted, the snapshots are still there.
func (s *Server) newPlaceHasStackBackups(ctx context.Context, stack db.Stack, targetID int64) bool {
	plan, err := s.Store.GetStackBackupPlan(ctx, stack.ID)
	if err == nil && plan.TargetID == targetID {
		return false
	}
	notes, err := s.Store.ListStackBackups(ctx, db.ListStackBackupsParams{StackID: stack.ID, TargetID: targetID})
	if err != nil || len(notes) > 0 {
		return true
	}
	return s.holdsBackups(ctx, targetID, func(ctx context.Context, place *jobs.BackupPlace) (int, error) {
		list, err := (&jobs.StackPlace{BackupPlace: place}).Snapshots(ctx, s.deps(), stack)
		return len(list), err
	})
}

func (s *Server) SetStackBackupPlan(ctx context.Context, in apigen.SetStackBackupPlanRequestObject) (apigen.SetStackBackupPlanResponseObject, error) {
	b := in.Body
	if err := checkPlan(apigen.BackupPlan{Hour: b.Hour, KeepDaily: b.KeepDaily, KeepWeekly: b.KeepWeekly, KeepMonthly: b.KeepMonthly}); err != nil {
		return nil, err
	}
	next := db.SetStackBackupPlanParams{
		StackID: in.ID, TargetID: b.TargetID, Hour: int64(b.Hour), KeepDaily: int64(b.KeepDaily), KeepWeekly: int64(b.KeepWeekly), KeepMonthly: int64(b.KeepMonthly),
		Stop: flag(b.Stop), Enabled: flag(b.Enabled), ChangedAt: time.Now().Unix(),
	}
	var stored db.StackBackupPlan
	unconfirmed := s.recentlyConfirmed(ctx, who(ctx)) // reads the database, so not within the transaction
	prunes := false
	if unconfirmed != nil {
		stack, err := s.stack(ctx, s.Store.Queries, in.ID)
		if err != nil {
			return nil, err
		}
		prunes = s.newPlaceHasStackBackups(ctx, stack, next.TargetID)
	}
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		stack, err := s.stack(ctx, q, in.ID)
		if err != nil {
			return err
		}
		note(ctx, "name", stack.Name)
		if err := checkPlace(ctx, q, "target_id", next.TargetID, db.SetBackupPlanParams{Format: jobs.FormatSnapshots, Enabled: next.Enabled}); err != nil {
			return err
		}
		old, err := q.GetStackBackupPlan(ctx, stack.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if prunes || err == nil && unconfirmed != nil && losesStackBackups(old, next) {
			return unconfirmed
		}
		if err := q.SetStackBackupPlan(ctx, next); err != nil {
			return err
		}
		stored, err = q.GetStackBackupPlan(ctx, stack.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return apigen.SetStackBackupPlan200JSONResponse(stackPlanOut(stored)), nil
}

func (s *Server) DeleteStackBackupPlan(ctx context.Context, in apigen.DeleteStackBackupPlanRequestObject) (apigen.DeleteStackBackupPlanResponseObject, error) {
	n, err := s.Store.DeleteStackBackupPlan(ctx, in.ID)
	if err == nil && n == 0 {
		err = errNotFound
	}
	if err != nil {
		return nil, err
	}
	return apigen.DeleteStackBackupPlan204Response{}, jobs.ForgetStackBackupAlert(ctx, s.deps(), in.ID)
}

// ListStackBackups reads the repository. A stack without a plan has none.
func (s *Server) ListStackBackups(ctx context.Context, in apigen.ListStackBackupsRequestObject) (apigen.ListStackBackupsResponseObject, error) {
	stack, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	place, err := jobs.OpenStackPlace(ctx, s.Store.Queries, s.Box, stack.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return apigen.ListStackBackups200JSONResponse{}, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := place.Snapshots(ctx, s.deps(), stack)
	if errors.Is(err, jobs.ErrCloudOff) {
		return nil, errCloudOff
	}
	if err != nil {
		return nil, err
	}
	return apigen.ListStackBackups200JSONResponse(mapAll(list, func(x jobs.StackSnapshot) apigen.StackBackup {
		out := apigen.StackBackup{ID: x.ID, Time: x.Time, Size: x.Size, Reason: apigen.StackBackupReasonUnknown}
		if x.Settings != nil {
			out.Settings, out.Reason = true, apigen.StackBackupReason(x.Settings.Reason)
			if out.Reason == "" {
				out.Reason = apigen.StackBackupReasonPlanned
			}
		}
		return out
	})), nil
}

// readyForBackup returns an idle stack that has something to back up or replace, and a plan.
func (s *Server) readyForBackup(ctx context.Context, q *db.Queries, id int64) (db.Stack, db.StackBackupPlan, error) {
	stack, err := s.idleStack(ctx, q, id)
	if err != nil {
		return stack, db.StackBackupPlan{}, err
	}
	note(ctx, "name", stack.Name)
	if stack.State == jobs.StackPending || stack.State == jobs.StackDeleting {
		return stack, db.StackBackupPlan{}, errStackNotStarted
	}
	plan, err := q.GetStackBackupPlan(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		err = errNoStackPlan
	}
	return stack, plan, err
}

func (s *Server) RunStackBackup(ctx context.Context, in apigen.RunStackBackupRequestObject) (apigen.RunStackBackupResponseObject, error) {
	var jobID int64
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		stack, _, err := s.readyForBackup(ctx, q, in.ID)
		if err != nil {
			return err
		}
		if half, err := jobs.HalfSetUpStack(ctx, q, stack.Name); err != nil || half {
			return errors.Join(err, errHalfSetUp)
		}
		jobID, err = s.enqueueIn(ctx, q, jobs.StackBackupSpec(stack))
		return err
	})
	if err != nil {
		return nil, err
	}
	s.announce(ctx, jobID)
	return apigen.RunStackBackup202JSONResponse{JobID: jobID}, nil
}

func (s *Server) RestoreStackBackup(ctx context.Context, in apigen.RestoreStackBackupRequestObject) (apigen.RestoreStackBackupResponseObject, error) {
	if validate.SnapshotID(in.Body.Snapshot) != nil {
		return nil, badInput("snapshot", "Choose a snapshot from the list.")
	}
	note(ctx, "snapshot", in.Body.Snapshot)
	note(ctx, "settings", in.Body.Settings)
	var jobID int64
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		stack, plan, err := s.readyForBackup(ctx, q, in.ID)
		if err != nil {
			return err
		}
		if in.Body.Settings {
			if err := checkDay(ctx, q, stack, plan.TargetID, in.Body.Snapshot); err != nil {
				return err
			}
		}
		jobID, err = s.enqueueIn(ctx, q, jobs.StackRestoreSpec(stack, in.Body.Snapshot, in.Body.Settings))
		return err
	})
	if err != nil {
		return nil, err
	}
	s.announce(ctx, jobID)
	return apigen.RestoreStackBackup202JSONResponse{JobID: jobID}, nil
}

// checkDay tells people at once what the job would find out, too.
func checkDay(ctx context.Context, q *db.Queries, stack db.Stack, targetID int64, snapshot string) error {
	day, err := jobs.FindStackBackup(ctx, q, stack.ID, targetID, snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return problem(http.StatusConflict, "no_settings", "The panel doesn't know the settings of this backup. Restore only the data.")
	}
	if err != nil {
		return err
	}
	err = jobs.CheckDayPorts(ctx, q, jobs.StackOfDay(stack, day))
	if taken := (jobs.ErrPortTaken{}); errors.As(err, &taken) {
		return problem(http.StatusConflict, "ports_taken", "%s", taken.Error())
	}
	return err
}
