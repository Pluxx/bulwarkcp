package api

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/sftplink"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// repositoryEnv lists the credentials each kind of repository takes. The agent refuses all others.
var repositoryEnv = map[string][]string{
	"local": {},
	"s3":    {"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_DEFAULT_REGION", "AWS_REGION"},
	"b2":    {"B2_ACCOUNT_ID", "B2_ACCOUNT_KEY"},
	"rest":  {"RESTIC_REST_USERNAME", "RESTIC_REST_PASSWORD"},
	"sftp":  {sftplink.HostKeyVar, sftplink.PasswordVar},
}

func (s *Server) ListBackupTargets(ctx context.Context, _ apigen.ListBackupTargetsRequestObject) (apigen.ListBackupTargetsResponseObject, error) {
	rows, err := s.Store.ListBackupTargets(ctx)
	all := who(ctx).AllSites()
	return apigen.ListBackupTargets200JSONResponse(mapAll(rows, func(t db.BackupTarget) apigen.BackupTarget {
		out := apigen.BackupTarget{
			ID: t.ID, Name: t.Name, Repository: t.Repository, Kind: apigen.BackupTargetKind(validate.RepositoryKind(t.Repository)), SignedOut: t.SignedOut != 0, CreatedAt: t.CreatedAt,
			CheckDays: apigen.BackupTargetCheckDays(t.CheckDays), CheckLoad: t.CheckLoad != 0, LastCheckAt: t.CheckRunAt, LastCheckOkAt: t.CheckOkAt,
		}
		if !all { // to choose one, its name is enough
			out.Repository = ""
		}
		return out
	})), err
}

// checkRepository also keeps credentials out of the address, because everybody with access to all sites sees it.
func checkRepository(repository string) (kind string, err error) {
	if err := validate.BackupRepository(repository); err != nil {
		return "", badInput("repository", "%s", sentence(err))
	}
	if jobs.IsCloud(repository) {
		return "", badInput("repository", "Connect Google Drive and OneDrive with the sign-in.")
	}
	kind, address, _ := strings.Cut(repository, ":")
	if u, err := url.Parse(address); (kind == "s3" || kind == "rest") && (err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "") {
		return "", badInput("repository", "Enter the address without user name, password or parameters. Credentials have their own fields.")
	}
	return kind, nil
}

func targetEnv(kind string, in []apigen.EnvInput) ([]ops.Env, error) {
	env := []ops.Env{}
	for _, e := range in {
		if !slices.Contains(repositoryEnv[kind], e.Name) {
			return nil, badInput("env", "%q is no credential for this kind of target.", e.Name)
		}
		if validate.EnvValue(e.Value) != nil || slices.ContainsFunc(env, func(x ops.Env) bool { return x.Name == e.Name }) {
			return nil, badInput("env", "Enter %s once and without line breaks.", e.Name)
		}
		env = append(env, ops.Env{Name: e.Name, Value: e.Value})
	}
	return env, nil
}

func (s *Server) CreateBackupTarget(ctx context.Context, in apigen.CreateBackupTargetRequestObject) (apigen.CreateBackupTargetResponseObject, error) {
	t := newTarget{repository: in.Body.Repository}
	var err error
	if t.name, t.password, err = targetBasics(in.Body.Name, deref(in.Body.Password)); err != nil {
		return nil, err
	}
	kind, err := checkRepository(in.Body.Repository)
	if err != nil {
		return nil, err
	}
	if t.env, err = targetEnv(kind, deref(in.Body.Env)); err != nil {
		return nil, err
	}
	public := ""
	if kind == "sftp" {
		if t.env, public, err = sftpEnv(t.env); err != nil {
			return nil, err
		}
	}
	id, err := s.addTarget(ctx, t)
	if err != nil {
		return nil, err
	}
	// The only time the password is shown. Without it nobody can read the backups once this server is lost.
	out := apigen.CreateBackupTarget200JSONResponse{ID: id, Password: t.password}
	if public != "" {
		out.PublicKey = &public
	}
	return out, nil
}

type newTarget struct {
	name, repository, password string
	env                        []ops.Env
	cloud                      *ops.CloudAccount
}

// targetBasics makes a password if none was chosen.
func targetBasics(name, password string) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 || validate.EnvValue(name) != nil {
		return "", "", badInput("name", "Enter a name with up to 60 characters.")
	}
	if password == "" {
		password = secrets.Token()
	}
	if err := validate.Secret(password); err != nil {
		return "", "", badInput("password", "%s", sentence(err))
	}
	return name, password, nil
}

func (s *Server) addTarget(ctx context.Context, t newTarget) (id int64, err error) {
	in := db.CreateBackupTargetParams{Name: t.name, Repository: t.repository, PasswordEnc: s.Box.Seal(jobs.TargetLabel(t.name, "password"), []byte(t.password)), CreatedAt: time.Now().Unix()}
	if in.EnvEnc, err = s.Box.SealJSON(jobs.TargetLabel(t.name, "env"), append([]ops.Env{}, t.env...)); err != nil {
		return 0, err
	}
	if t.cloud != nil {
		if in.CloudEnc, err = s.Box.SealJSON(jobs.TargetLabel(t.name, "cloud"), *t.cloud); err != nil {
			return 0, err
		}
	}
	note(ctx, "name", t.name)
	_, err = s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		if err := s.newPlace(ctx, q, t); err != nil {
			return 0, err
		}
		id, err = q.CreateBackupTarget(ctx, in)
		if store.IsUnique(err) {
			return 0, badInput("name", "A target with this name exists already.")
		}
		if err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.Spec{Kind: "backup.setup", Title: "Prepare backups", Lock: "system", Args: struct{}{}})
	})
	return id, err
}

// newPlace refuses a second target at the same place. Folders of the same name in two accounts are two places.
func (s *Server) newPlace(ctx context.Context, q *db.Queries, t newTarget) error {
	rows, err := q.ListBackupTargets(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		same := row.Repository == t.repository
		if t.cloud != nil { // OneDrive ignores the case of names
			same = strings.EqualFold(row.Repository, t.repository)
		}
		clash := validate.PanelRepositoryClash(row.Repository, t.repository)
		if !same && !clash {
			continue
		}
		if t.cloud != nil {
			other, err := jobs.OpenTarget(s.Box, row)
			if err != nil {
				return err
			}
			if len(other.Cloud) == 1 && other.Cloud[0].Drive != t.cloud.Drive {
				continue
			}
		}
		if clash {
			return badInput("repository", "One of this address and that of the target %s is where the panel would keep its own backups for the other. Choose another folder.", row.Name)
		}
		return badInput("repository", "The target %s uses this address already.", row.Name)
	}
	return nil
}

func (s *Server) DeleteBackupTarget(ctx context.Context, in apigen.DeleteBackupTargetRequestObject) (apigen.DeleteBackupTargetResponseObject, error) {
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		n, err := q.CountActivePlansOfTarget(ctx, in.ID)
		if err != nil {
			return err
		}
		if n > 0 {
			return problem(http.StatusConflict, "in_use", "Sites that still back up to this target: %d. Choose another target for them or switch their backups off first.", n)
		}
		if n, err = q.CountActiveStackPlansOfTarget(ctx, in.ID); err != nil {
			return err
		}
		if n > 0 {
			return problem(http.StatusConflict, "in_use", "Docker stacks that still back up to this target: %d. Choose another target for them or switch their backups off first.", n)
		}
		if n, err = q.CountPanelPlansOfTarget(ctx, in.ID); err != nil {
			return err
		}
		if n > 0 {
			return problem(http.StatusConflict, "in_use", "The plan for the backup of the panel itself has this target. Choose another one there first.")
		}
		return found(q.DeleteBackupTarget(ctx, in.ID))
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteBackupTarget204Response{}, errors.Join(jobs.ForgetSignInAlert(ctx, s.deps(), in.ID), jobs.ForgetCheckAlert(ctx, s.deps(), in.ID))
}

var errBackupCheckRuns = &Problem{Status: http.StatusConflict, Code: "running", Message: "A check of backups is waiting or running already."}

func (s *Server) SetBackupCheck(ctx context.Context, in apigen.SetBackupCheckRequestObject) (apigen.SetBackupCheckResponseObject, error) {
	if !slices.Contains([]int{0, 7, 30}, int(in.Body.Days)) {
		return nil, badInput("days", "Choose 0, 7 or 30 days.")
	}
	target, err := s.Store.GetBackupTarget(ctx, in.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	load := target.CheckLoad
	if in.Body.Load != nil {
		load = 0
		if *in.Body.Load {
			load = 1
		}
	}
	note(ctx, "days", in.Body.Days)
	note(ctx, "load", load != 0)
	return apigen.SetBackupCheck204Response{}, found(s.Store.SetTargetCheckDays(ctx, db.SetTargetCheckDaysParams{
		CheckDays: int64(in.Body.Days), CheckLoad: load, CheckNextAt: jobs.NextCheck(clock.Now(), 1).Unix(), ID: in.ID,
	}))
}

func (s *Server) RunBackupCheck(ctx context.Context, in apigen.RunBackupCheckRequestObject) (apigen.RunBackupCheckResponseObject, error) {
	target, err := s.Store.GetBackupTarget(ctx, in.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	note(ctx, "name", target.Name)
	ref, err := s.enqueueOnce(ctx, jobs.BackupCheckSpec(target), errBackupCheckRuns, func(*db.Queries) error { return nil })
	return apigen.RunBackupCheck202JSONResponse(ref), err
}

// GetBackupPlan returns a switched-off suggestion with target 0 for a site without a plan.
func (s *Server) GetBackupPlan(ctx context.Context, in apigen.GetBackupPlanRequestObject) (apigen.GetBackupPlanResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, true); err != nil {
		return nil, err
	}
	p, err := s.Store.GetBackupPlan(ctx, in.SiteID)
	if errors.Is(err, sql.ErrNoRows) {
		return apigen.GetBackupPlan200JSONResponse(planOut(db.BackupPlan{Hour: 3, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6, Format: jobs.FormatSnapshots})), nil
	}
	return apigen.GetBackupPlan200JSONResponse(planOut(p)), err
}

// GetBackupStatus tells everyone who sees the site whether it is backed up, without saying where to.
func (s *Server) GetBackupStatus(ctx context.Context, in apigen.GetBackupStatusRequestObject) (apigen.GetBackupStatusResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, true); err != nil {
		return nil, err
	}
	p, err := s.Store.GetBackupPlan(ctx, in.SiteID)
	if errors.Is(err, sql.ErrNoRows) {
		return apigen.GetBackupStatus200JSONResponse{State: "none"}, nil
	}
	if err != nil {
		return nil, err
	}
	pending, err := s.Store.BackupPending(ctx, &in.SiteID) // also a waiting one: its start is noted when it is queued
	if err != nil {
		return nil, err
	}
	out := apigen.GetBackupStatus200JSONResponse{LastOkAt: p.LastOkAt}
	switch {
	case pending:
		out.State = "running"
	case p.LastRunAt > p.LastOkAt:
		out.State = "failed"
	case p.LastOkAt > 0:
		out.State = "ok"
	case p.Enabled != 0:
		out.State = "never"
	default:
		out.State = "off"
	}
	if p.SecondTargetID != nil {
		out.Second = secondStatus(p, out.State == "running")
	}
	return out, nil
}

func secondStatus(p db.BackupPlan, running bool) *struct {
	LastOkAt int64                          `json:"last_ok_at"`
	State    apigen.BackupStatusSecondState `json:"state"`
} {
	state := apigen.BackupStatusSecondState("ok")
	switch {
	case p.SecondOkAt == 0 && (running || p.SecondRunAt == 0):
		state = "never"
	case max(p.SecondRunAt, p.LastRunAt) > p.SecondOkAt && !running:
		state = "failed"
	}
	return &struct {
		LastOkAt int64                          `json:"last_ok_at"`
		State    apigen.BackupStatusSecondState `json:"state"`
	}{p.SecondOkAt, state}
}

func planOut(p db.BackupPlan) apigen.BackupPlan {
	format, second, encrypted := apigen.BackupFormat(p.Format), deref(p.SecondTargetID), len(p.ZipPasswordEnc) > 0
	return apigen.BackupPlan{
		Format: &format, SecondTargetID: &second, SecondLastOkAt: &p.SecondOkAt, ZipEncrypted: &encrypted,
		TargetID: p.TargetID, Hour: int(p.Hour), KeepDaily: int(p.KeepDaily), KeepWeekly: int(p.KeepWeekly), KeepMonthly: int(p.KeepMonthly),
		Enabled: p.Enabled != 0, LastRunAt: &p.LastRunAt, LastOkAt: &p.LastOkAt,
	}
}

// ListBackupPlans returns the schedules of the sites the caller may see. Sites without one are left out.
func (s *Server) ListBackupPlans(ctx context.Context, _ apigen.ListBackupPlansRequestObject) (apigen.ListBackupPlansResponseObject, error) {
	rows, err := s.Store.ListBackupPlans(ctx)
	if err != nil {
		return nil, err
	}
	out := apigen.ListBackupPlans200JSONResponse{}
	for _, p := range rows {
		if who(ctx).CanSite(p.SiteID) {
			out = append(out, apigen.SiteBackupPlan{SiteID: p.SiteID, Plan: planOut(p)})
		}
	}
	return out, nil
}

// losesBackups: the next run deletes what a shorter plan no longer covers, and a stopped plan, another place or a missing second one makes no new
// ones. A new password for ZIP files locks out those who only know the old one.
func losesBackups(old db.BackupPlan, next db.SetBackupPlanParams) bool {
	return next.TargetID != old.TargetID || next.KeepDaily < old.KeepDaily || next.KeepWeekly < old.KeepWeekly || next.KeepMonthly < old.KeepMonthly ||
		old.Enabled != 0 && next.Enabled == 0 || old.SecondTargetID != nil && next.SecondTargetID == nil ||
		len(old.ZipPasswordEnc) > 0 && !bytes.Equal(old.ZipPasswordEnc, next.ZipPasswordEnc)
}

// exposesBackups: the backups go to a second place they didn't go to before, or leave this server in a ZIP that anybody can open.
func exposesBackups(ctx context.Context, q *db.Queries, old *db.BackupPlan, next db.SetBackupPlanParams) (bool, error) {
	if old == nil {
		old = &db.BackupPlan{}
	}
	if next.SecondTargetID != nil && deref(old.SecondTargetID) != *next.SecondTargetID {
		return true, nil
	}
	if next.Format != jobs.FormatZip || len(next.ZipPasswordEnc) > 0 {
		return false, nil
	}
	openBefore := old.Format == jobs.FormatZip && len(old.ZipPasswordEnc) == 0
	for _, id := range []int64{next.TargetID, deref(next.SecondTargetID)} {
		if id == 0 || openBefore && (id == old.TargetID || id == deref(old.SecondTargetID)) {
			continue
		}
		target, err := q.GetBackupTarget(ctx, id)
		if err != nil || validate.RepositoryKind(target.Repository) != "local" {
			return true, err
		}
	}
	return false, nil
}

// confirmPlan gets the answer of recentlyConfirmed, which reads the database and so has to come before the transaction.
func confirmPlan(ctx context.Context, q *db.Queries, unconfirmed error, old *db.BackupPlan, next db.SetBackupPlanParams) error {
	exposes, err := exposesBackups(ctx, q, old, next)
	if err != nil {
		return err
	}
	if exposes || old != nil && losesBackups(*old, next) {
		return unconfirmed
	}
	return nil
}

// lookLimit is what a person waits at most before the panel asks for the password instead.
const lookLimit = 30 * time.Second

// newPlaceHasBackups: a plan for a place that the site doesn't use yet can delete backups that the panel no longer knows, for example of
// an earlier site with this name. No answer counts as yes.
func (s *Server) newPlaceHasBackups(ctx context.Context, site db.Site, targetID int64) bool {
	plan, err := s.Store.GetBackupPlan(ctx, site.ID)
	if err == nil && plan.TargetID == targetID {
		return false
	}
	return s.holdsBackups(ctx, targetID, func(ctx context.Context, place *jobs.BackupPlace) (int, error) {
		list, err := place.List(ctx, s.deps(), site, jobs.FormatSnapshots)
		return len(list), err
	})
}

func (s *Server) holdsBackups(ctx context.Context, targetID int64, count func(context.Context, *jobs.BackupPlace) (int, error)) bool {
	ctx, cancel := context.WithTimeout(ctx, lookLimit)
	defer cancel()
	target, err := s.Store.GetBackupTarget(ctx, targetID)
	if err != nil {
		return true
	}
	place, err := jobs.OpenTarget(s.Box, target)
	if err != nil {
		return true
	}
	n, err := count(ctx, place)
	return err != nil || n > 0
}

func checkPlan(p apigen.BackupPlan) error {
	for _, f := range []struct {
		field, title    string
		value, min, max int
	}{
		{"hour", "the hour", p.Hour, 0, 23}, {"keep_daily", "daily backups", p.KeepDaily, 1, 365},
		{"keep_weekly", "weekly backups", p.KeepWeekly, 0, 520}, {"keep_monthly", "monthly backups", p.KeepMonthly, 0, 120},
	} {
		if f.value < f.min || f.value > f.max {
			return badInput(f.field, "Enter %d to %d for %s.", f.min, f.max, f.title)
		}
	}
	return nil
}

// checkPlace makes sure that a plan can work with a target.
func checkPlace(ctx context.Context, q *db.Queries, field string, id int64, p db.SetBackupPlanParams) error {
	target, err := q.GetBackupTarget(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return badInput(field, "Choose a backup target.")
	}
	if err != nil {
		return err
	}
	if p.Format == jobs.FormatZip && slices.Contains([]string{"rest", "sftp"}, validate.RepositoryKind(target.Repository)) {
		return badInput("format", "The target %s takes only snapshots. Choose another target or snapshots.", target.Name)
	}
	if p.Enabled != 0 && jobs.NeedsCloud(target.Repository, p.Format) && !features.EnabledIn(ctx, q, "cloud") {
		return errCloudOff
	}
	return nil
}

var errCloudOff = problem(http.StatusConflict, "feature_off", "%s.", jobs.ErrCloudOff)

// nextPlan combines what was sent with what the site has. old is nil for its first plan. made is a password to show once.
func (s *Server) nextPlan(ctx context.Context, q *db.Queries, siteID int64, in apigen.BackupPlan, old *db.BackupPlan) (p db.SetBackupPlanParams, made string, err error) {
	p = db.SetBackupPlanParams{
		SiteID: siteID, TargetID: in.TargetID, Hour: int64(in.Hour), KeepDaily: int64(in.KeepDaily), KeepWeekly: int64(in.KeepWeekly), KeepMonthly: int64(in.KeepMonthly),
		Enabled: flag(in.Enabled), Format: jobs.FormatSnapshots,
	}
	if old != nil {
		p.Format, p.SecondTargetID, p.ZipPasswordEnc = old.Format, old.SecondTargetID, old.ZipPasswordEnc
	}
	if in.Format != nil {
		if !in.Format.Valid() {
			return p, "", badInput("format", "Choose snapshots or ZIP files.")
		}
		p.Format = string(*in.Format)
	}
	if in.SecondTargetID != nil {
		if p.SecondTargetID = in.SecondTargetID; *in.SecondTargetID == 0 {
			p.SecondTargetID = nil
		}
	}
	if err := checkPlace(ctx, q, "target_id", p.TargetID, p); err != nil {
		return p, "", err
	}
	if p.SecondTargetID != nil {
		if *p.SecondTargetID == p.TargetID {
			return p, "", badInput("second_target_id", "Choose another target for the second backup.")
		}
		if err := checkPlace(ctx, q, "second_target_id", *p.SecondTargetID, p); err != nil {
			return p, "", err
		}
	}
	made, err = s.newZipPassword(&p, in)
	return p, made, err
}

func (s *Server) newZipPassword(p *db.SetBackupPlanParams, in apigen.BackupPlan) (made string, err error) {
	password := in.ZipPassword
	if deref(in.GenerateZipPassword) {
		if deref(password) != "" {
			return "", badInput("zip_password", "Enter a password or let the panel make one, not both.")
		}
		made = secrets.Token()
		password = &made
	}
	if password == nil {
		return "", nil
	}
	if *password == "" {
		p.ZipPasswordEnc = nil
		return "", nil
	}
	if err := validate.ZipPassword(*password); err != nil {
		return "", badInput("zip_password", "%s", sentence(err))
	}
	p.ZipPasswordEnc = s.Box.Seal(jobs.ZipPasswordLabel(p.SiteID), []byte(*password))
	return made, nil
}

func (s *Server) SetBackupPlan(ctx context.Context, in apigen.SetBackupPlanRequestObject) (apigen.SetBackupPlanResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	if err := checkPlan(*in.Body); err != nil {
		return nil, err
	}
	made, unconfirmed := "", s.recentlyConfirmed(ctx, who(ctx))
	prunes := unconfirmed != nil && s.newPlaceHasBackups(ctx, site, in.Body.TargetID)
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		var old *db.BackupPlan
		plan, err := q.GetBackupPlan(ctx, in.SiteID)
		if err == nil {
			old = &plan
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		next, password, err := s.nextPlan(ctx, q, in.SiteID, *in.Body, old)
		if err != nil {
			return err
		}
		if err := confirmPlan(ctx, q, unconfirmed, old, next); err != nil {
			return err
		}
		if prunes {
			return unconfirmed
		}
		made = password
		return q.SetBackupPlan(ctx, next)
	})
	if err != nil {
		return nil, err
	}
	return apigen.SetBackupPlan200JSONResponse{ZipPassword: some(made)}, nil
}

// sitesWithoutPlan lists only those that the caller may see.
func sitesWithoutPlan(ctx context.Context, q *db.Queries) ([]db.Site, error) {
	sites, err := q.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	planned, err := q.ListBackupPlans(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(sites, func(site db.Site) bool {
		has := slices.ContainsFunc(planned, func(p db.BackupPlan) bool { return p.SiteID == site.ID })
		return has || site.State == "trashed" || !who(ctx).CanSite(site.ID)
	}), nil
}

// PlanMissingBackups covers the sites that the caller may see, all of them or none.
func (s *Server) PlanMissingBackups(ctx context.Context, in apigen.PlanMissingBackupsRequestObject) (apigen.PlanMissingBackupsResponseObject, error) {
	b := in.Body
	plan := apigen.BackupPlan{
		TargetID: b.TargetID, Hour: b.Hour, KeepDaily: b.KeepDaily, KeepWeekly: b.KeepWeekly, KeepMonthly: b.KeepMonthly, Enabled: true,
		Format: b.Format, SecondTargetID: b.SecondTargetID, ZipPassword: b.ZipPassword,
	}
	if err := checkPlan(plan); err != nil {
		return nil, err
	}
	out := apigen.PlanMissingBackups200JSONResponse{}
	names := []string{}
	unconfirmed := s.recentlyConfirmed(ctx, who(ctx))
	prunes := false
	if unconfirmed != nil {
		sites, err := sitesWithoutPlan(ctx, s.Store.Queries)
		if err != nil {
			return nil, err
		}
		looking, cancel := context.WithTimeout(ctx, lookLimit)
		defer cancel()
		prunes = slices.ContainsFunc(sites, func(site db.Site) bool { return s.newPlaceHasBackups(looking, site, b.TargetID) })
	}
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		first, _, err := s.nextPlan(ctx, q, 0, plan, nil) // also when no site needs it
		if err != nil {
			return err
		}
		if err := confirmPlan(ctx, q, unconfirmed, nil, first); err != nil {
			return err
		}
		if prunes {
			return unconfirmed
		}
		sites, err := sitesWithoutPlan(ctx, q)
		if err != nil {
			return err
		}
		for _, site := range sites {
			next, _, err := s.nextPlan(ctx, q, site.ID, plan, nil)
			if err != nil {
				return err
			}
			if err := q.SetBackupPlan(ctx, next); err != nil {
				return err
			}
			names = append(names, site.Name)
			out = append(out, apigen.SiteBackupPlan{SiteID: site.ID, Plan: planOut(db.BackupPlan{
				TargetID: next.TargetID, Hour: next.Hour, KeepDaily: next.KeepDaily, KeepWeekly: next.KeepWeekly, KeepMonthly: next.KeepMonthly, Enabled: 1,
				Format: next.Format, SecondTargetID: next.SecondTargetID, ZipPasswordEnc: next.ZipPasswordEnc,
			})})
		}
		return nil
	})
	note(ctx, "sites", names)
	return out, err
}

// backupPlace returns sql.ErrNoRows for a site without a plan, or without a second target.
func (s *Server) backupPlace(ctx context.Context, siteID int64, place string) (db.BackupPlan, *jobs.BackupPlace, error) {
	if place != "" && place != jobs.FirstPlace && place != jobs.SecondPlace {
		return db.BackupPlan{}, nil, badInput("place", "Choose the first or the second target.")
	}
	return jobs.OpenBackup(ctx, s.Store.Queries, s.Box, siteID, place)
}

// ListBackups reads the repository, newest first. A site without a plan has none.
func (s *Server) ListBackups(ctx context.Context, in apigen.ListBackupsRequestObject) (apigen.ListBackupsResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	plan, place, err := s.backupPlace(ctx, site.ID, string(deref(in.Params.Place)))
	if errors.Is(err, sql.ErrNoRows) {
		return apigen.ListBackups200JSONResponse{}, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := place.List(ctx, s.deps(), site, plan.Format)
	if err != nil && who(ctx).Customer != nil { // must not learn where backups go
		s.Log.Error("list the backups for a customer", "site", site.Name, "error", err)
		return nil, problem(http.StatusBadGateway, "failed", "The backups can't be listed at the moment. Ask your administrator.")
	}
	if errors.Is(err, jobs.ErrCloudOff) {
		return nil, errCloudOff
	}
	if err != nil {
		return nil, err
	}
	here := validate.RepositoryKind(place.Target.Repository) == "local"
	return apigen.ListBackups200JSONResponse(mapAll(list, func(x jobs.SavedBackup) apigen.Snapshot {
		out := apigen.Snapshot{ID: x.ID, Time: x.Time, Size: x.Size, Format: jobs.FormatSnapshots, Encrypted: true, Kept: some(x.Kept), Note: some(x.Note)}
		if x.Zip != nil {
			out.Format, out.File, out.Encrypted, out.Download = jobs.FormatZip, &x.Zip.Name, len(x.Zip.PasswordEnc) > 0, here
		}
		return out
	})), nil
}

// DownloadBackup sends a ZIP as it is stored, so an encrypted one stays encrypted.
func (s *Server) DownloadBackup(ctx context.Context, in apigen.DownloadBackupRequestObject) (apigen.DownloadBackupResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	_, place, err := s.backupPlace(ctx, site.ID, string(deref(in.Params.Place)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	files, err := s.Store.ListBackupFiles(ctx, db.ListBackupFilesParams{SiteID: site.ID, TargetID: place.Target.ID})
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(files, func(f db.BackupFile) bool { return f.Sha256 == in.Params.ID })
	if i < 0 || validate.RepositoryKind(place.Target.Repository) != "local" {
		return nil, errNotFound
	}
	name := files[i].Name
	note(ctx, "file", name)
	body, err := newDownload(func(offset int64) (ops.FileReadOut, error) {
		out, err := s.Agent.BackupZipRead(agentCtx(ctx), ops.BackupZipReadIn{Site: site.Name, Repository: place.Target.Repository, Name: name, Offset: offset, Length: chunkSize})
		return ops.FileReadOut{Data: out.Data, Size: out.Size}, err
	})
	if err != nil {
		return nil, err
	}
	return attachment{name: name, body: body}, nil
}

func (s *Server) backupJob(ctx context.Context, siteID int64, kind, title string, args any) (apigen.JobRef, error) {
	if _, err := s.Store.GetBackupPlan(ctx, siteID); errors.Is(err, sql.ErrNoRows) {
		return apigen.JobRef{}, problem(http.StatusConflict, "no_backup_plan", "Choose a backup target for this site first.")
	} else if err != nil {
		return apigen.JobRef{}, err
	}
	return s.siteJob(ctx, siteID, false, kind, title, args)
}

func (s *Server) RunBackup(ctx context.Context, in apigen.RunBackupRequestObject) (apigen.RunBackupResponseObject, error) {
	ref, err := s.backUpNow(ctx, in.SiteID)
	return apigen.RunBackup202JSONResponse(ref), err
}

func (s *Server) backUpNow(ctx context.Context, siteID int64) (apigen.JobRef, error) {
	site, err := s.site(ctx, siteID, true)
	if err != nil {
		return apigen.JobRef{}, err
	}
	if half, err := jobs.HalfSetUp(ctx, s.Store.Queries, site.Name); err != nil || half {
		return apigen.JobRef{}, errors.Join(err, errHalfSetUp)
	}
	return s.backupJob(ctx, siteID, "backup.run", "Back up", jobs.BackupArgs{SiteID: siteID})
}

func (s *Server) RestoreBackup(ctx context.Context, in apigen.RestoreBackupRequestObject) (apigen.RestoreBackupResponseObject, error) {
	if err := validate.SnapshotID(in.Body.Snapshot); err != nil {
		return nil, badInput("snapshot", "Choose a snapshot from the list.")
	}
	place := string(deref(in.Body.Place))
	if _, _, err := s.backupPlace(ctx, in.SiteID, place); place == jobs.SecondPlace && errors.Is(err, sql.ErrNoRows) {
		return nil, badInput("place", "This site has no second backup target.")
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	files := in.Body.Files == nil || *in.Body.Files
	args := jobs.RestoreArgs{SiteID: in.SiteID, Place: place, Snapshot: in.Body.Snapshot, InPlace: in.Body.InPlace, Files: files, Databases: deref(in.Body.Databases), Path: deref(in.Body.Path)}
	if args.Path != "" {
		if args.InPlace {
			return nil, badInput("path", "One file or folder goes into a copy folder. Move it into place from there.")
		}
		if err := entryPath("path", args.Path); err != nil {
			return nil, err
		}
		note(ctx, "path", args.Path)
	}
	if args.InPlace && !args.Files && !args.Databases {
		return nil, badInput("files", "Choose files, databases or both.")
	}
	note(ctx, "snapshot", args.Snapshot)
	note(ctx, "in_place", args.InPlace)
	ref, err := s.backupJob(ctx, in.SiteID, "backup.restore", "Restore a backup of", args)
	return apigen.RestoreBackup202JSONResponse(ref), err
}
