package api

import (
	"context"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const maxCronJobs = 50

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func checkCron(in apigen.CronInput) error {
	switch {
	case strings.TrimSpace(in.Name) == "":
		return badInput("name", "Give the command a name.")
	case deref(in.OnceAt) != 0 && in.Schedule != "":
		return badInput("schedule", "A command runs either by a schedule or once. Leave the schedule empty, or set once_at to 0.")
	case deref(in.OnceAt) == 0 && validate.CalendarSpec(in.Schedule) != nil:
		return badInput("schedule", "Use a systemd calendar expression, such as daily or *:0/15.")
	case in.TimeoutS < 1 || in.TimeoutS > 86400:
		return badInput("timeout_s", "The time limit is 1 to 86400 seconds.")
	case len(in.Command) == 0 || len(in.Command) > 32:
		return badInput("command", "Enter a program and at most 31 arguments.")
	}
	if err := checkName(in.Name); err != nil {
		return err
	}
	for _, arg := range in.Command {
		if validate.CommandArg(arg) != nil {
			return badInput("command", "Arguments must not be empty or contain line breaks.")
		}
	}
	return nil
}

const latestOnce = 365 * 24 * time.Hour

// checkOnce lets a command that has run keep its time, as long as nobody expects it to run again. previous is nil for a new one.
func checkOnce(in apigen.CronInput, previous *db.CronJob, now time.Time) error {
	at := deref(in.OnceAt)
	if at == 0 || previous != nil && previous.OnceAt == at && (previous.Enabled != 0 || !in.Enabled) {
		return nil
	}
	if at < now.Add(time.Minute).Unix() || at > now.Add(latestOnce).Unix() {
		return badInput("once_at", "Choose a time that is at least a minute and at most a year from now.")
	}
	return nil
}

func (s *Server) ListCron(ctx context.Context, in apigen.ListCronRequestObject) (apigen.ListCronResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListCronJobs(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListCron200JSONResponse{}
	for _, row := range rows {
		out = append(out, s.cronWithStatus(ctx, site.Name, row))
	}
	return out, nil
}

func (s *Server) cronWithStatus(ctx context.Context, site string, row db.CronJob) apigen.CronJob {
	job := apigen.CronJob{
		ID: row.ID, Name: row.Name, Schedule: row.Schedule, Command: fromJSON[[]string](row.Command), TimeoutS: int(row.TimeoutS), Enabled: row.Enabled != 0,
	}
	if p := who(ctx); len(job.Command) > 1 && p.Customer == nil && !p.Role().Has(auth.RoleDeveloper) { // an argument may be a password
		job.Command = append(job.Command[:1], "…")
	}
	if row.OnceAt > 0 {
		job.OnceAt = &row.OnceAt
	}
	if row.CatchUp != 0 {
		job.CatchUp = ptr(true)
	}
	// Run times are extra: a command that is not installed yet is still listed.
	if st, err := s.Agent.CronStatus(agentCtx(ctx), ops.CronStatusIn{Site: site, ID: row.ID}); err == nil {
		job.LastRun, job.NextRun, job.Result = optional(st.LastRun), optional(st.NextRun), optional(st.Result)
		if st.LastRun != "" {
			job.ExitCode = &st.ExitCode
		}
	}
	return job
}

func (s *Server) ListAllCron(ctx context.Context, _ apigen.ListAllCronRequestObject) (apigen.ListAllCronResponseObject, error) {
	sites, err := s.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	var rows []db.CronJob
	out := apigen.ListAllCron200JSONResponse{}
	for _, site := range sites {
		if site.State == "trashed" || !who(ctx).CanSite(site.ID) {
			continue
		}
		own, err := s.Store.ListCronJobs(ctx, site.ID)
		if err != nil {
			return nil, err
		}
		for _, row := range own {
			rows = append(rows, row)
			out = append(out, apigen.SiteCron{SiteID: site.ID, Site: site.Name})
		}
	}
	var asking sync.WaitGroup
	free := make(chan struct{}, 4) // each question starts programs
	for i := range out {
		free <- struct{}{}
		asking.Go(func() {
			defer func() { <-free }()
			out[i].Job = s.cronWithStatus(ctx, out[i].Site, rows[i])
		})
	}
	asking.Wait()
	return out, nil
}

// cronJob enqueues work on a stored command of a site.
func (s *Server) cronJob(ctx context.Context, q *db.Queries, site db.Site, kind, title string, args jobs.CronArgs) (int64, error) {
	args.SiteID = site.ID
	return s.enqueueIn(ctx, q, jobs.Spec{Kind: kind, Title: title + " " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID, Args: args})
}

// withSite runs change in a transaction and announces the job it returns.
func (s *Server) withSite(ctx context.Context, siteID int64, change func(q *db.Queries, site db.Site) (int64, error)) (apigen.JobRef, error) {
	var jobID int64
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		site, err := q.GetSite(ctx, siteID)
		if err != nil || site.State == "trashed" {
			return errNotFound
		}
		jobID, err = change(q, site)
		return err
	})
	if err != nil {
		return apigen.JobRef{}, err
	}
	s.announce(ctx, jobID)
	return apigen.JobRef{JobID: jobID}, nil
}

func (s *Server) CreateCron(ctx context.Context, in apigen.CreateCronRequestObject) (apigen.CreateCronResponseObject, error) {
	c := *in.Body
	if err := checkCron(c); err != nil {
		return nil, err
	}
	if err := checkOnce(c, nil, time.Now()); err != nil {
		return nil, err
	}
	ref, err := s.withSite(ctx, in.SiteID, func(q *db.Queries, site db.Site) (int64, error) {
		rows, err := q.ListCronJobs(ctx, site.ID)
		if err != nil {
			return 0, err
		}
		if len(rows) >= maxCronJobs {
			return 0, badInput("name", "A site can have at most %d scheduled commands.", maxCronJobs)
		}
		row, err := jobs.AddCron(ctx, q, s.Box, db.CreateCronJobParams{SiteID: site.ID, Name: c.Name, Schedule: c.Schedule, OnceAt: deref(c.OnceAt), CatchUp: flag(deref(c.CatchUp)), Command: toJSON(c.Command),
			TimeoutS: int64(c.TimeoutS), Enabled: flag(c.Enabled), CreatedAt: time.Now().Unix()})
		if err != nil {
			return 0, err
		}
		return s.cronJob(ctx, q, site, "cron.apply", "Add a scheduled command of", jobs.CronArgs{ID: row.ID, New: true})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateCron202JSONResponse(ref), nil
}

func (s *Server) UpdateCron(ctx context.Context, in apigen.UpdateCronRequestObject) (apigen.UpdateCronResponseObject, error) {
	c := *in.Body
	if err := checkCron(c); err != nil {
		return nil, err
	}
	ref, err := s.withSite(ctx, in.SiteID, func(q *db.Queries, site db.Site) (int64, error) {
		previous, err := q.GetCronJob(ctx, db.GetCronJobParams{ID: in.ID, SiteID: site.ID})
		if err != nil {
			return 0, notFoundOr(err)
		}
		if err := stillBase(ctx, previous); err != nil {
			return 0, err
		}
		if err := checkOnce(c, &previous, time.Now()); err != nil {
			return 0, err
		}
		err = jobs.ChangeCron(ctx, q, s.Box, db.UpdateCronJobParams{Name: c.Name, Schedule: c.Schedule, OnceAt: deref(c.OnceAt), CatchUp: flag(deref(c.CatchUp)), Command: toJSON(c.Command),
			TimeoutS: int64(c.TimeoutS), Enabled: flag(c.Enabled), ID: in.ID, SiteID: site.ID})
		if err != nil {
			return 0, err
		}
		return s.cronJob(ctx, q, site, "cron.apply", "Change a scheduled command of", jobs.CronArgs{ID: in.ID, Previous: &previous})
	})
	if err != nil {
		return nil, err
	}
	return apigen.UpdateCron202JSONResponse(ref), nil
}

// existingCron enqueues work for a command that must belong to the site of the path.
func (s *Server) existingCron(ctx context.Context, siteID, id int64, kind, title string) (apigen.JobRef, error) {
	return s.withSite(ctx, siteID, func(q *db.Queries, site db.Site) (int64, error) {
		row, err := q.GetCronJob(ctx, db.GetCronJobParams{ID: id, SiteID: site.ID})
		if err != nil {
			return 0, notFoundOr(err)
		}
		if err := stillBase(ctx, row); err != nil {
			return 0, err
		}
		if kind == "cron.run" && site.State == "suspended" {
			return 0, errSuspended
		}
		return s.cronJob(ctx, q, site, kind, title, jobs.CronArgs{ID: id})
	})
}

func (s *Server) DeleteCron(ctx context.Context, in apigen.DeleteCronRequestObject) (apigen.DeleteCronResponseObject, error) {
	ref, err := s.existingCron(ctx, in.SiteID, in.ID, "cron.delete", "Remove a scheduled command of")
	if err != nil {
		return nil, err
	}
	return apigen.DeleteCron202JSONResponse(ref), nil
}

func (s *Server) RunCron(ctx context.Context, in apigen.RunCronRequestObject) (apigen.RunCronResponseObject, error) {
	ref, err := s.existingCron(ctx, in.SiteID, in.ID, "cron.run", "Run a command of")
	if err != nil {
		return nil, err
	}
	return apigen.RunCron202JSONResponse(ref), nil
}
