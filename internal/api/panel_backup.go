package api

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

var (
	errNoPanelPlan      = &Problem{Status: http.StatusConflict, Code: "no_backup_plan", Message: "Choose where the backups of the panel go first."}
	errPanelBackupRuns  = &Problem{Status: http.StatusConflict, Code: "running", Message: "A backup of the panel is waiting or running already."}
	errRebuildRuns      = &Problem{Status: http.StatusConflict, Code: "running", Message: "The setup is running. Cancel its job first."}
	errHalfSetUp        = &Problem{Status: http.StatusConflict, Code: "half_set_up", Message: "The setup on this server isn't finished, so a backup could have only half of the data. Repeat the setup or end it first."}
	errPanelPlanChanged = &Problem{Status: http.StatusConflict, Code: "conflict", Message: "Somebody changed the plan at the same time. Load it again."}
	errNothingToRebuild = &Problem{Status: http.StatusConflict, Code: "conflict", Message: "Nothing is left to set up."}
)

func panelBackupOut(p db.PanelBackupPlan) apigen.PanelBackup {
	return apigen.PanelBackup{
		Plan: &apigen.PanelBackupPlan{
			TargetID: p.TargetID, Hour: int(p.Hour), KeepDaily: int(p.KeepDaily), KeepWeekly: int(p.KeepWeekly), KeepMonthly: int(p.KeepMonthly), Enabled: p.Enabled != 0,
		},
		LastRunAt: p.LastRunAt, LastOkAt: p.LastOkAt, StoredBytes: p.StoredBytes, PasswordSet: len(p.PasswordEnc) > 0,
	}
}

// GetPanelBackup has no plan until somebody makes one.
func (s *Server) GetPanelBackup(ctx context.Context, _ apigen.GetPanelBackupRequestObject) (apigen.GetPanelBackupResponseObject, error) {
	p, err := s.Store.GetPanelBackupPlan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return apigen.GetPanelBackup200JSONResponse{}, nil
	}
	return apigen.GetPanelBackup200JSONResponse(panelBackupOut(p)), err
}

// panelPassword returns the sealed password for a plan, and in made the one that nobody has seen yet.
func (s *Server) panelPassword(ctx context.Context, before db.PanelBackupPlan, b *apigen.PanelBackupPlan) (sealed []byte, made string, err error) {
	typed, first := deref(b.Password), len(before.PasswordEnc) == 0
	if typed == "" && first {
		made = secrets.Token()
		return jobs.SealPanelPassword(s.Box, made), made, nil
	}
	if typed == "" {
		return before.PasswordEnc, "", nil
	}
	if err := validate.PanelBackupPassword(typed); err != nil {
		return nil, "", badInput("password", "%s", sentence(err))
	}
	note(ctx, "password_changed", true)
	if first {
		return jobs.SealPanelPassword(s.Box, typed), "", nil
	}
	if open, err := s.Store.CountOpenJobsOfKind(ctx, jobs.PanelBackupSpec().Kind); err != nil || open > 0 {
		return nil, "", errors.Join(err, errPanelBackupRuns)
	}
	// Stored afterwards: a second try with the same password also works if this one ends in between.
	err = jobs.ChangePanelPassword(ctx, s.deps(), before, b.TargetID, typed)
	return jobs.SealPanelPassword(s.Box, typed), "", panelPlaceProblem(err)
}

func panelPlaceProblem(err error) error {
	switch {
	case errors.Is(err, jobs.ErrCloudOff):
		return errCloudOff
	case ops.ErrorCode(err) == "denied":
		return problem(http.StatusConflict, "foreign_repository", "%s", sentence(err))
	}
	return err
}

func (s *Server) SetPanelBackup(ctx context.Context, in apigen.SetPanelBackupRequestObject) (apigen.SetPanelBackupResponseObject, error) {
	b := in.Body
	if err := checkPlan(apigen.BackupPlan{Hour: b.Hour, KeepDaily: b.KeepDaily, KeepWeekly: b.KeepWeekly, KeepMonthly: b.KeepMonthly}); err != nil {
		return nil, err
	}
	note(ctx, "target_id", b.TargetID)
	note(ctx, "enabled", b.Enabled)
	place := db.SetBackupPlanParams{Format: jobs.FormatSnapshots, Enabled: flag(b.Enabled)}
	if err := checkPlace(ctx, s.Store.Queries, "target_id", b.TargetID, place); err != nil {
		return nil, err
	}
	before, err := s.Store.GetPanelBackupPlan(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	password, made, err := s.panelPassword(ctx, before, b)
	if err != nil {
		return nil, err
	}
	var stored db.PanelBackupPlan
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := checkPlace(ctx, q, "target_id", b.TargetID, place); err != nil {
			return err
		}
		now, err := q.GetPanelBackupPlan(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !bytes.Equal(now.PasswordEnc, before.PasswordEnc) {
			return errPanelPlanChanged
		}
		err = q.SetPanelBackupPlan(ctx, db.SetPanelBackupPlanParams{
			PasswordEnc: password,
			TargetID:    b.TargetID, Hour: int64(b.Hour), KeepDaily: int64(b.KeepDaily), KeepWeekly: int64(b.KeepWeekly), KeepMonthly: int64(b.KeepMonthly), Enabled: flag(b.Enabled),
		})
		if err != nil {
			return err
		}
		stored, err = q.GetPanelBackupPlan(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	if stored.Enabled == 0 {
		if err := jobs.ForgetPanelBackupAlert(ctx, s.deps()); err != nil {
			return nil, err
		}
	}
	out := panelBackupOut(stored)
	if made != "" { // the only time it is shown
		out.Password = &made
	}
	return apigen.SetPanelBackup200JSONResponse(out), nil
}

// enqueueOnce refuses a second job of the kind while one waits or runs.
func (s *Server) enqueueOnce(ctx context.Context, spec jobs.Spec, running error, before func(q *db.Queries) error) (apigen.JobRef, error) {
	var ref apigen.JobRef
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		open, err := q.CountOpenJobsOfKind(ctx, spec.Kind)
		if err != nil {
			return err
		}
		if open > 0 {
			return running
		}
		if err := before(q); err != nil {
			return err
		}
		ref.JobID, err = s.enqueueIn(ctx, q, spec)
		return err
	})
	if err == nil {
		s.announce(ctx, ref.JobID)
	}
	return ref, err
}

func (s *Server) RunPanelBackup(ctx context.Context, _ apigen.RunPanelBackupRequestObject) (apigen.RunPanelBackupResponseObject, error) {
	ref, err := s.enqueueOnce(ctx, jobs.PanelBackupSpec(), errPanelBackupRuns, func(q *db.Queries) error {
		_, err := q.GetPanelBackupPlan(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return errNoPanelPlan
		}
		return err
	})
	return apigen.RunPanelBackup202JSONResponse(ref), err
}

// ListPanelBackups reads the repository. Without a plan there is none.
func (s *Server) ListPanelBackups(ctx context.Context, _ apigen.ListPanelBackupsRequestObject) (apigen.ListPanelBackupsResponseObject, error) {
	_, place, err := jobs.OpenPanelPlace(ctx, s.Store.Queries, s.Box)
	if errors.Is(err, sql.ErrNoRows) {
		return apigen.ListPanelBackups200JSONResponse{}, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := place.PanelSnapshots(ctx, s.deps())
	if err != nil {
		return nil, panelPlaceProblem(err)
	}
	return apigen.ListPanelBackups200JSONResponse(mapAll(list, func(x ops.Snapshot) apigen.Snapshot {
		return apigen.Snapshot{ID: x.ID, Time: x.Time, Size: x.Size, Format: jobs.FormatSnapshots, Encrypted: true}
	})), nil
}

func (s *Server) GetPanelRebuild(ctx context.Context, _ apigen.GetPanelRebuildRequestObject) (apigen.GetPanelRebuildResponseObject, error) {
	rows, err := s.Store.ListRebuildItems(ctx)
	if err != nil {
		return nil, err
	}
	out := make(apigen.GetPanelRebuild200JSONResponse, 0, len(rows))
	for _, i := range rows {
		out = append(out, apigen.RebuildItem{ID: i.ID, Kind: apigen.RebuildItemKind(i.Kind), Name: i.Name, State: apigen.RebuildItemState(i.State), Error: i.Error})
	}
	return out, nil
}

func (s *Server) StartPanelRebuild(ctx context.Context, _ apigen.StartPanelRebuildRequestObject) (apigen.StartPanelRebuildResponseObject, error) {
	ref, err := s.enqueueOnce(ctx, jobs.PanelRebuildSpec(), errRebuildRuns, func(q *db.Queries) error {
		n, err := q.RetryRebuildItems(ctx)
		if err == nil && n == 0 {
			err = errNothingToRebuild
		}
		return err
	})
	return apigen.StartPanelRebuild202JSONResponse(ref), err
}

func (s *Server) EndPanelRebuild(ctx context.Context, _ apigen.EndPanelRebuildRequestObject) (apigen.EndPanelRebuildResponseObject, error) {
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		if busy, err := jobs.RebuildUnderWay(ctx, q); err != nil || busy {
			return errors.Join(err, errRebuildRuns)
		}
		return jobs.EndRebuild(ctx, q)
	})
	return apigen.EndPanelRebuild204Response{}, err
}

// withPanelBackup adds to a check of the report that the panel has no backup outside this server, for those who can change that.
func (s *Server) withPanelBackup(ctx context.Context, c securityCheck) (securityCheck, error) {
	if !s.may(ctx, "SetPanelBackup") {
		return c, nil
	}
	targets, err := s.Store.ActivePanelPlanTarget(ctx)
	if err != nil || len(targets) > 0 && validate.RepositoryKind(targets[0]) != "local" {
		return c, err
	}
	return c.is(stateWarning, "%s The panel itself has no backup outside this server: without its key and database, nobody can set up the sites elsewhere with their settings.", c.Detail), nil
}
