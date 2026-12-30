package api

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/cloudauth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

// Cloud drives in the file manager, see ADR 048. A drive belongs to one person, and only their browser gets at its files.

const (
	maxDrives      = 5
	driveIdle      = time.Hour
	driveLongest   = 8 * time.Hour // however much it is used
	maxListings    = 2             // at once for each person
	maxDriveGrants = 200
	maxDrivePaths  = 200
)

var errDriveClosed = &Problem{Status: http.StatusConflict, Code: "drive_closed", Message: "Open the drive first. It closes after an hour without use, and after 8 hours at the latest."}

type grantKey struct{ session, drive int64 }

type driveGrant struct {
	csrf  string    // of the session, in case its ID is used again
	until time.Time // moves with use
	last  time.Time // but never past this
}

// driveGrants says which session may read which drive. It lives only in memory.
type driveGrants struct {
	mu   sync.Mutex
	open map[grantKey]driveGrant
}

func (g *driveGrants) add(session *db.Session, drive int64, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open == nil {
		g.open = map[grantKey]driveGrant{}
	}
	var oldest grantKey
	for key, grant := range g.open {
		if !now.Before(grant.until) {
			delete(g.open, key)
		} else if first, found := g.open[oldest]; !found || grant.until.Before(first.until) {
			oldest = key
		}
	}
	if _, again := g.open[grantKey{session.ID, drive}]; !again && len(g.open) >= maxDriveGrants {
		delete(g.open, oldest)
	}
	g.open[grantKey{session.ID, drive}] = driveGrant{session.Csrf, now.Add(driveIdle), now.Add(driveLongest)}
}

// has reports whether the drive is open, and with use keeps it open for up to another hour.
func (g *driveGrants) has(session *db.Session, drive int64, now time.Time, use bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := grantKey{session.ID, drive}
	grant, ok := g.open[key]
	if !ok || grant.csrf != session.Csrf || !now.Before(grant.until) {
		return false
	}
	if use {
		if grant.until = now.Add(driveIdle); grant.until.After(grant.last) {
			grant.until = grant.last
		}
		g.open[key] = grant
	}
	return true
}

// close ends the grants of a drive, or of all with 0.
func (g *driveGrants) close(drive int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key := range g.open {
		if drive == 0 || key.drive == drive {
			delete(g.open, key)
		}
	}
}

// driveUser is a person in their own browser: no token, customer or AI.
func driveUser(ctx context.Context) (*auth.Principal, error) {
	p, err := browser(ctx)
	if err == nil && (p.Customer != nil || p.Restricted()) {
		return nil, errDenied
	}
	return p, err
}

// ownsDriveLog: the log of a copy from a drive names private files. Only the person who started it reads it, in their browser.
func ownsDriveLog(p *auth.Principal, userID *int64) bool {
	return p.Session != nil && p.Token == nil && !p.Restricted() && userID != nil && *userID == p.User.ID
}

// ownDrive answers for the drive of somebody else as for one that doesn't exist.
func (s *Server) ownDrive(ctx context.Context, q *db.Queries, id int64) (db.Drife, error) {
	d, err := q.GetDrive(ctx, db.GetDriveParams{ID: id, UserID: who(ctx).User.ID})
	return d, notFoundOr(err)
}

func (s *Server) openedDrive(ctx context.Context, id int64) (*auth.Principal, db.Drife, error) {
	p, err := driveUser(ctx)
	if err != nil {
		return nil, db.Drife{}, err
	}
	d, err := s.ownDrive(ctx, s.Store.Queries, id)
	if err == nil && !s.driveGrants.has(p.Session, id, time.Now(), true) {
		err = errDriveClosed
	}
	return p, d, err
}

func (s *Server) driveOut(p *auth.Principal, d db.Drife) apigen.Drive {
	return apigen.Drive{
		ID: d.ID, Name: d.Name, Kind: apigen.DriveKind(d.Kind), Account: d.Account, Open: s.driveGrants.has(p.Session, d.ID, time.Now(), false),
		SignedOut: d.SignedOut != 0, CreatedAt: d.CreatedAt, UsedAt: d.UsedAt,
	}
}

func (s *Server) ListDrives(ctx context.Context, _ apigen.ListDrivesRequestObject) (apigen.ListDrivesResponseObject, error) {
	p, err := driveUser(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListDrives(ctx, p.User.ID)
	return apigen.ListDrives200JSONResponse(mapAll(rows, func(d db.ListDrivesRow) apigen.Drive {
		return s.driveOut(p, db.Drife{ID: d.ID, Name: d.Name, Kind: d.Kind, Account: d.Account, SignedOut: d.SignedOut, CreatedAt: d.CreatedAt, UsedAt: d.UsedAt})
	})), err
}

func (s *Server) ListAllDrives(ctx context.Context, _ apigen.ListAllDrivesRequestObject) (apigen.ListAllDrivesResponseObject, error) {
	if _, err := driveUser(ctx); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListAllDrives(ctx)
	return apigen.ListAllDrives200JSONResponse(mapAll(rows, func(d db.ListAllDrivesRow) apigen.DriveOfPerson {
		return apigen.DriveOfPerson{ID: d.ID, Email: d.Email, Kind: apigen.DriveOfPersonKind(d.Kind), CreatedAt: d.CreatedAt, UsedAt: d.UsedAt}
	})), err
}

func (s *Server) StartDriveSignIn(ctx context.Context, in apigen.StartDriveSignInRequestObject) (apigen.StartDriveSignInResponseObject, error) {
	p, err := driveUser(ctx)
	if err != nil {
		return nil, err
	}
	wait, err := s.driveToConnect(ctx, *in.Body)
	if err != nil {
		return nil, err
	}
	wait.app.Purpose = cloudauth.Drive
	if err := checkApp(wait.app); err != nil {
		return nil, err
	}
	if err := s.notOfBackups(ctx, s.Store.Queries, wait.app); err != nil {
		return nil, err
	}
	state := secrets.Token()
	wait.userID, wait.sessionID, wait.verifier, wait.expires = p.User.ID, p.Session.ID, secrets.Token(), time.Now().Add(cloudSignInLife)
	if err := s.driveSignIns.add(state, wait, time.Now()); err != nil {
		return nil, err
	}
	note(ctx, "kind", wait.app.Kind)
	return apigen.StartDriveSignIn200JSONResponse{URL: wait.app.AuthURL(state, wait.verifier), RedirectURI: wait.app.RedirectURI(), ExpiresAt: wait.expires.Unix()}, nil
}

func (s *Server) driveToConnect(ctx context.Context, b apigen.DriveSignInInput) (wait cloudSignIn, err error) {
	if b.DriveID != nil {
		return s.driveAgain(ctx, *b.DriveID, b)
	}
	kind := string(deref(b.Kind))
	if kind != cloudauth.Google && kind != cloudauth.Microsoft {
		return wait, badInput("kind", "Choose Google Drive or OneDrive.")
	}
	wait.name = strings.TrimSpace(deref(b.Name))
	if wait.name == "" {
		return wait, badInput("name", "Enter a name.")
	}
	if err := checkName(wait.name); err != nil {
		return wait, err
	}
	wait.app = cloudauth.App{Kind: kind, ID: strings.TrimSpace(deref(b.ClientID)), Secret: strings.TrimSpace(deref(b.ClientSecret)), Tenant: strings.TrimSpace(deref(b.Tenant))}
	return wait, roomForDrive(ctx, s.Store.Queries, who(ctx).User.ID, wait.name) // before the sign-in is used up
}

// driveAgain fills in what the person didn't change.
func (s *Server) driveAgain(ctx context.Context, id int64, b apigen.DriveSignInInput) (wait cloudSignIn, err error) {
	d, err := s.ownDrive(ctx, s.Store.Queries, id)
	if err != nil {
		return wait, err
	}
	old, err := jobs.OpenDrive(s.Box, d)
	if err != nil {
		return wait, err
	}
	wait.again, wait.name = id, d.Name
	wait.app = cloudauth.App{
		Kind: d.Kind, ID: cmp.Or(strings.TrimSpace(deref(b.ClientID)), old.ClientID),
		Secret: cmp.Or(strings.TrimSpace(deref(b.ClientSecret)), old.ClientSecret), Tenant: old.Tenant,
	}
	if b.Tenant != nil {
		wait.app.Tenant = strings.TrimSpace(*b.Tenant)
	}
	return wait, nil
}

func roomForDrive(ctx context.Context, q *db.Queries, userID int64, name string) error {
	list, err := q.ListDrives(ctx, userID)
	switch {
	case err != nil:
		return err
	case len(list) >= maxDrives:
		return problem(http.StatusConflict, "too_many", "You have %d drives. Disconnect one first.", maxDrives)
	case slices.ContainsFunc(list, func(d db.ListDrivesRow) bool { return d.Name == name }):
		return badInput("name", "You have a drive with this name already.")
	}
	return nil
}

// notOfBackups: revoking at Google ends all access of a project, and a drive of the backups' project would show them.
func (s *Server) notOfBackups(ctx context.Context, q *db.Queries, app cloudauth.App) error {
	if app.Kind != cloudauth.Google {
		return nil
	}
	targets, err := q.ListBackupTargets(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if validate.RepositoryKind(t.Repository) != cloudauth.Google {
			continue
		}
		place, err := jobs.OpenTarget(s.Box, t)
		if err != nil {
			return err
		}
		if len(place.Cloud) == 1 && jobs.GoogleProject(place.Cloud[0].ClientID) == jobs.GoogleProject(app.ID) {
			return badInput("client_id", "Backups use an app of this Google project. Create an app in another project for drives.")
		}
	}
	return nil
}

// notOfDrives is the same rule from the side of a new backup target.
func (s *Server) notOfDrives(ctx context.Context, app cloudauth.App) error {
	if app.Kind != cloudauth.Google {
		return nil
	}
	drives, err := jobs.AllDrives(ctx, s.Store.Queries)
	if err != nil {
		return err
	}
	for _, d := range drives {
		if d.Kind != cloudauth.Google {
			continue
		}
		account, err := jobs.OpenDrive(s.Box, d)
		if err != nil {
			return err
		}
		if jobs.GoogleProject(account.ClientID) == jobs.GoogleProject(app.ID) {
			return badInput("client_id", "A drive of the file manager uses an app of this Google project. Create an app in another project for backups.")
		}
	}
	return nil
}

func (s *Server) FinishDriveSignIn(ctx context.Context, in apigen.FinishDriveSignInRequestObject) (apigen.FinishDriveSignInResponseObject, error) {
	p, err := driveUser(ctx)
	if err != nil {
		return nil, err
	}
	answer, err := cloudauth.ReadAnswer(in.Body.Address)
	if err != nil {
		return nil, signInProblem(err)
	}
	wait, err := s.driveSignIns.take(answer.State, p.Session, time.Now())
	if err != nil {
		return nil, err
	}
	note(ctx, "kind", wait.app.Kind)
	account, owner, err := s.cloudAccount(ctx, wait, answer)
	if err != nil {
		return nil, signInProblem(err)
	}
	d, err := s.saveDrive(ctx, wait, account, owner)
	if err != nil {
		return nil, err
	}
	s.driveGrants.close(d.ID)
	return apigen.FinishDriveSignIn200JSONResponse(s.driveOut(p, d)), nil
}

func (s *Server) saveDrive(ctx context.Context, wait cloudSignIn, account ops.CloudAccount, owner string) (d db.Drife, err error) {
	s.apps.Lock() // or a backup target of the same project could appear between the check and the insert
	defer s.apps.Unlock()
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := s.notOfBackups(ctx, q, wait.app); err != nil {
			return err
		}
		sealed, err := s.Box.SealJSON(jobs.DriveLabel(wait.userID, wait.name), account)
		if err != nil {
			return err
		}
		id, now := wait.again, time.Now().Unix()
		if id == 0 {
			if err := roomForDrive(ctx, q, wait.userID, wait.name); err != nil {
				return err
			}
			id, err = q.CreateDrive(ctx, db.CreateDriveParams{UserID: wait.userID, Name: wait.name, Kind: wait.app.Kind, Account: owner, AccountEnc: sealed, CreatedAt: now, UsedAt: now})
		} else if err = s.sameAccount(ctx, q, id, account); err == nil {
			err = found(q.SetDriveAccount(ctx, db.SetDriveAccountParams{Account: owner, AccountEnc: sealed, UsedAt: now, ID: id, UserID: wait.userID}))
		}
		if err != nil {
			return err
		}
		d, err = s.ownDrive(ctx, q, id)
		return err
	})
	return d, err
}

func (s *Server) sameAccount(ctx context.Context, q *db.Queries, id int64, account ops.CloudAccount) error {
	d, err := s.ownDrive(ctx, q, id)
	if err != nil {
		return err
	}
	old, err := jobs.OpenDrive(s.Box, d)
	if err == nil && old.Drive != account.Drive {
		err = badInput("address", "This is another account. Sign in with the one that was connected, or add a new drive.")
	}
	return err
}

func (s *Server) DeleteDrive(ctx context.Context, in apigen.DeleteDriveRequestObject) (apigen.DeleteDriveResponseObject, error) {
	p, err := driveUser(ctx)
	if err != nil {
		return nil, err
	}
	var d db.Drife
	if p.Role().Has(auth.RoleOwner) {
		d, err = s.Store.DriveToDrop(ctx, in.ID)
		err = notFoundOr(err)
	} else {
		d, err = s.ownDrive(ctx, s.Store.Queries, in.ID)
	}
	if err != nil {
		return nil, err
	}
	note(ctx, "kind", d.Kind)
	if d.UserID != p.User.ID {
		owner, err := s.Store.GetUser(ctx, d.UserID)
		if err != nil {
			return nil, err
		}
		note(ctx, "user", owner.Email)
	}
	ctx = context.WithoutCancel(ctx) // a browser that hangs up must not leave a copy running
	var ids []int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.DeleteDrive(ctx, d.ID); err != nil {
			return err
		}
		ids, err = jobs.CancelDriveCopies(ctx, q, jobs.CopiesFrom(s.Box, d.ID))
		return err
	})
	if err != nil {
		return nil, err
	}
	s.driveGrants.close(d.ID)
	for _, id := range ids {
		s.announce(ctx, id)
	}
	jobs.RevokeDrives(ctx, s.deps(), []db.Drife{d}, s.clouds.client) // last, because Google may take its time
	return apigen.DeleteDrive204Response{}, nil
}

func (s *Server) OpenDrive(ctx context.Context, in apigen.OpenDriveRequestObject) (apigen.OpenDriveResponseObject, error) {
	p, err := driveUser(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.ownDrive(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	note(ctx, "kind", d.Kind)
	s.driveGrants.add(p.Session, d.ID, time.Now())
	return apigen.OpenDrive204Response{}, s.Store.SetDriveUsed(ctx, db.SetDriveUsedParams{UsedAt: time.Now().Unix(), ID: d.ID})
}

func drivePath(field, p string) error {
	if validate.FilePath(p) != nil {
		return badInput(field, "%s is not a path inside the drive.", strconv.Quote(p))
	}
	return nil
}

func (s *Server) ListDriveFiles(ctx context.Context, in apigen.ListDriveFilesRequestObject) (apigen.ListDriveFilesResponseObject, error) {
	p, d, err := s.openedDrive(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if err := drivePath("path", in.Params.Path); err != nil {
		return nil, err
	}
	if !s.listings.enterUpTo(p.User.ID, maxListings) {
		return nil, problem(http.StatusTooManyRequests, "too_many", "Other folders of your drives are being opened. Wait a moment.")
	}
	defer s.listings.leave(p.User.ID)
	account, err := jobs.OpenDrive(s.Box, d)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.DriveList(agentCtx(ctx), ops.DriveListIn{Kind: d.Kind, Account: account, Path: in.Params.Path})
	if err := jobs.SettleDrive(ctx, s.deps(), d, account, out.Token, err); err != nil {
		return nil, err
	}
	return apigen.ListDriveFiles200JSONResponse{Truncated: out.Truncated, Twice: out.Twice, Entries: mapAll(out.Entries, func(e ops.DriveEntry) apigen.DriveEntry {
		return apigen.DriveEntry{Name: e.Name, NameHere: jobs.DriveNameHere(e.Name), Dir: e.Dir, Size: e.Size, Modified: e.Modified, Runs: !e.Dir && jobs.DriveRuns(e.Name), SteersAgents: !e.Dir && jobs.DriveSteersAgents(e.Name)}
	})}, s.Store.SetDriveUsed(ctx, db.SetDriveUsedParams{UsedAt: time.Now().Unix(), ID: d.ID})
}

func (s *Server) CopyFromDrive(ctx context.Context, in apigen.CopyFromDriveRequestObject) (apigen.CopyFromDriveResponseObject, error) {
	p, d, err := s.openedDrive(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if d.SignedOut != 0 {
		return nil, problem(http.StatusConflict, "sign_in", "The drive no longer accepts the sign-in. Connect it again.")
	}
	b := *in.Body
	args := jobs.DriveCopyArgs{DriveID: d.ID, UserID: p.User.ID, Paths: b.Paths, Folder: cmp.Or(b.Folder, "."), Overwrite: deref(b.Overwrite), Code: deref(b.Code)}
	if len(args.Paths) == 0 || len(args.Paths) > maxDrivePaths {
		return nil, badInput("paths", "Choose 1 to %d files or folders.", maxDrivePaths)
	}
	for _, chosen := range args.Paths {
		if err := drivePath("paths", chosen); err != nil || chosen == "." {
			return nil, cmp.Or(err, badInput("paths", "Choose files or folders inside the drive."))
		}
	}
	if err := relPath("folder", args.Folder); err != nil {
		return nil, err
	}
	spec, into, err := s.copyTarget(ctx, p, b, &args)
	if err != nil {
		return nil, err
	}
	service := "Google Drive"
	if d.Kind == cloudauth.Microsoft {
		service = "OneDrive"
	}
	note(ctx, "kind", d.Kind)
	note(ctx, "entries", len(args.Paths))
	spec.Kind, spec.Lock, spec.Args = jobs.DriveCopyKind, jobs.DriveCopyLock(p.User.ID), args
	spec.Title = "Copy " + itoa(len(args.Paths)) + " entries from " + service + " into " + into
	if len(args.Paths) == 1 {
		spec.Title = "Copy one entry from " + service + " into " + into
	}
	if err := s.Store.SetDriveUsed(ctx, db.SetDriveUsedParams{UsedAt: time.Now().Unix(), ID: d.ID}); err != nil {
		return nil, err
	}
	ref, err := s.enqueue(ctx, spec)
	return apigen.CopyFromDrive202JSONResponse(ref), err
}

// copyTarget checks the destination with the rights that its own file routes ask for.
func (s *Server) copyTarget(ctx context.Context, p *auth.Principal, b apigen.DriveCopyInput, args *jobs.DriveCopyArgs) (spec jobs.Spec, into string, err error) {
	switch {
	case (b.SiteID == nil) == (b.WorkspaceID == nil):
		return spec, "", badInput("site_id", "Choose one site or one workspace.")
	case b.SiteID != nil:
		if !p.CanSite(*b.SiteID) {
			return spec, "", errNotFound
		}
		site, err := s.site(ctx, *b.SiteID, false)
		if err != nil {
			return spec, "", err
		}
		args.SiteID, args.Place, spec.SiteID = site.ID, site.Name, &site.ID
		note(ctx, "site", site.Name)
		return spec, site.Name, nil
	case !p.Role().Has(auth.RoleAdmin):
		return spec, "", errDenied
	case !features.Enabled(ctx, s.Store, "coding"):
		return spec, "", problem(http.StatusForbidden, "feature_off", "Coding agents are switched off.")
	}
	w, err := s.readyWorkspace(ctx, *b.WorkspaceID)
	if err != nil {
		return spec, "", err
	}
	args.WorkspaceID, args.Place = w.ID, validate.WorkspaceMark+w.Name
	return spec, "the workspace " + w.Name, nil
}
