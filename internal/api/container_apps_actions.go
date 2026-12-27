package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func (s *Server) UpdateAppRelease(ctx context.Context, in apigen.UpdateAppReleaseRequestObject) (apigen.UpdateAppReleaseResponseObject, error) {
	fresh := in.Body != nil && deref(in.Body.Fresh)
	if fresh {
		note(ctx, "fresh", true)
	}
	ref, err := s.queueAppUpdate(ctx, "", jobs.AppReleaseArgs{SiteID: in.SiteID, Fresh: fresh})
	return apigen.UpdateAppRelease202JSONResponse(ref), err
}

// queueAppUpdate enqueues an update unless one is waiting already, which will get the newest version anyway.
func (s *Server) queueAppUpdate(ctx context.Context, actor string, args jobs.AppReleaseArgs) (ref apigen.JobRef, err error) {
	created := false
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		site, app, err := s.app(ctx, q, args.SiteID)
		if err != nil {
			return err
		}
		if args.Fresh && fromJSON[apigen.AppConfig](app.Config).Source != apigen.AppConfigSourceGit {
			return badInput("fresh", "This app runs an image, so nothing is built.")
		}
		if err := readyForJob(ctx, q, site); err != nil {
			return err
		}
		if ref.JobID, err = q.QueuedAppUpdate(ctx, &site.ID); err == nil && args.Fresh {
			return jobs.BuildFresh(ctx, q, s.Box, ref.JobID)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		spec := jobs.AppSpec(jobs.AppUpdate, "Update the app "+site.Name, app, args)
		spec.Actor = actor
		ref.JobID, err = s.enqueueIn(ctx, q, spec)
		created = err == nil
		return err
	})
	if created && err == nil {
		s.announce(ctx, ref.JobID)
	}
	return ref, err
}

func (s *Server) ControlApp(ctx context.Context, in apigen.ControlAppRequestObject) (apigen.ControlAppResponseObject, error) {
	action := string(in.Body.Action)
	title := map[string]string{"start": "Start the app ", "stop": "Stop the app ", "restart": "Restart the app "}[action]
	if title == "" {
		return nil, badInput("action", "Choose start, stop or restart.")
	}
	note(ctx, "action", action)
	var ends []string
	if action == "stop" {
		ends = []string{jobs.AppUpdate, jobs.AppSettings, jobs.AppSource, jobs.AppActivate}
	}
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		site, app, err := s.idleApp(ctx, q, in.SiteID, ends...)
		if err != nil {
			return 0, err
		}
		if app.Release == 0 {
			return 0, errAppNotStarted
		}
		return s.enqueueIn(ctx, q, jobs.AppSpec(jobs.AppControl, title+site.Name, app, jobs.AppControlArgs{SiteID: site.ID, Action: action}))
	})
	return apigen.ControlApp202JSONResponse(ref), err
}

func (s *Server) ActivateAppRelease(ctx context.Context, in apigen.ActivateAppReleaseRequestObject) (apigen.ActivateAppReleaseResponseObject, error) {
	note(ctx, "release", in.Number)
	note(ctx, "load_dump", in.Body.LoadDump)
	if in.Body.LoadDump && !unrestricted(ctx) {
		return nil, problem(http.StatusForbidden, "forbidden", "Only an administrator can replace the database of an app.")
	}
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		site, app, err := s.idleApp(ctx, q, in.SiteID)
		if err != nil {
			return 0, err
		}
		release, err := q.GetAppRelease(ctx, db.GetAppReleaseParams{SiteID: site.ID, Number: int64(in.Number)})
		if err != nil {
			return 0, notFoundOr(err)
		}
		if err := mayActivate(app, release, in.Body.LoadDump); err != nil {
			return 0, err
		}
		args := jobs.AppReleaseArgs{SiteID: site.ID, Activate: release.Number, LoadDump: in.Body.LoadDump, OwnEnv: unrestricted(ctx)}
		return s.enqueueIn(ctx, q, jobs.AppSpec(jobs.AppActivate, fmt.Sprintf("Go back to release %d of the app %s", release.Number, site.Name), app, args))
	})
	return apigen.ActivateAppRelease202JSONResponse(ref), err
}

// mayActivate says at once what the job would find out, too.
func mayActivate(app db.App, release db.AppRelease, loadDump bool) error {
	refused := func(text string) error { return problem(http.StatusConflict, "conflict", "%s", text) }
	database := fromJSON[apigen.AppConfig](app.Config).Database
	switch {
	case release.Number == app.Release:
		return refused("This release runs already.")
	case release.State != string(apigen.AppReleaseStateReady):
		return refused("This release is not on the server any more.")
	case fromJSON[apigen.AppConfig](release.Config).Database && !database:
		return refused("This release needs a database, and that of the app was deleted since.")
	case loadDump && (!database || release.DumpSize == 0):
		return refused("This release has no copy of its database.")
	}
	return nil
}

// DeleteAppRelease is for a release that nobody may go back to, because it has a hole or a secret that leaked.
func (s *Server) DeleteAppRelease(ctx context.Context, in apigen.DeleteAppReleaseRequestObject) (apigen.DeleteAppReleaseResponseObject, error) {
	note(ctx, "release", in.Number)
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		site, app, err := s.idleApp(ctx, q, in.SiteID)
		if err != nil {
			return 0, err
		}
		release, err := q.GetAppRelease(ctx, db.GetAppReleaseParams{SiteID: site.ID, Number: int64(in.Number)})
		if err != nil {
			return 0, notFoundOr(err)
		}
		if release.Number == app.Release {
			return 0, problem(http.StatusConflict, "conflict", "This release is live. Switch to another one first.")
		}
		title := fmt.Sprintf("Delete release %d of the app %s", release.Number, site.Name)
		return s.enqueueIn(ctx, q, jobs.AppSpec(jobs.AppForget, title, app, jobs.AppForgetArgs{SiteID: site.ID, Number: release.Number}))
	})
	return apigen.DeleteAppRelease202JSONResponse(ref), err
}

// DeleteApp is allowed while other jobs wait, so that an app can never get stuck. They end first.
func (s *Server) DeleteApp(ctx context.Context, in apigen.DeleteAppRequestObject) (apigen.DeleteAppResponseObject, error) {
	backup := deref(in.Params.Backup)
	note(ctx, "backup", backup)
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		site, app, err := s.app(ctx, q, in.SiteID)
		if err != nil {
			return 0, err
		}
		note(ctx, "name", site.Name)
		if backup {
			if err := backupBefore(ctx, q, app); err != nil {
				return 0, err
			}
		}
		if err := jobs.CancelJobsOfSite(ctx, q, site.ID); err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.AppSpec(jobs.AppDelete, "Delete the app "+site.Name+" and all of its data", app, jobs.AppDeleteArgs{SiteID: site.ID, Backup: backup}))
	})
	return apigen.DeleteApp202JSONResponse(ref), err
}

func backupBefore(ctx context.Context, q *db.Queries, app db.App) error {
	if app.Release == 0 {
		return errAppNotStarted
	}
	_, err := q.GetStackBackupPlan(ctx, app.StackID)
	if errors.Is(err, sql.ErrNoRows) {
		return errNoStackPlan
	}
	return err
}
