package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/cloudauth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

const (
	cloudSignInLife = 15 * time.Minute
	maxCloudSignIns = 20
)

// cloudSignIn waits for the address the browser ends on. It lives only in memory, because it holds the secret of an app that may
// never be used.
type cloudSignIn struct {
	userID, sessionID int64
	expires           time.Time
	app               cloudauth.App
	verifier          string
	target            newTarget
	again             int64 // the target to connect again, or 0
}

// cloudSignIns has one entry for each person, so an abandoned sign-in makes room for the next.
type cloudSignIns struct {
	mu      sync.Mutex
	waiting map[string]cloudSignIn // by state
	client  cloudauth.Client
}

var errSignInGone = badInput("address", "This sign-in is over, or another browser started it. Start again.")

func (c *cloudSignIns) add(state string, s cloudSignIn, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.waiting == nil {
		c.waiting = map[string]cloudSignIn{}
	}
	for key, old := range c.waiting {
		if old.userID == s.userID || !now.Before(old.expires) {
			delete(c.waiting, key)
		}
	}
	if len(c.waiting) >= maxCloudSignIns {
		return problem(http.StatusTooManyRequests, "too_many", "Too many sign-ins are waiting. Try again in a few minutes.")
	}
	c.waiting[state] = s
	return nil
}

// take hands out a sign-in once, and only to the session that started it. Others can't use it up either.
func (c *cloudSignIns) take(state string, session *db.Session, now time.Time) (cloudSignIn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.waiting[state]
	if !ok || session == nil || s.sessionID != session.ID || s.userID != session.UserID {
		return cloudSignIn{}, errSignInGone
	}
	delete(c.waiting, state)
	if !now.Before(s.expires) {
		return cloudSignIn{}, errSignInGone
	}
	return s, nil
}

func (s *Server) StartCloudSignIn(ctx context.Context, in apigen.StartCloudSignInRequestObject) (apigen.StartCloudSignInResponseObject, error) {
	p := who(ctx)
	if p.Session == nil {
		return nil, problem(http.StatusForbidden, "browser_only", "This action needs a person signed in to the panel.")
	}
	wait, err := s.cloudTarget(ctx, *in.Body)
	if err != nil {
		return nil, err
	}
	if err := checkApp(wait.app); err != nil {
		return nil, err
	}
	state := secrets.Token()
	wait.userID, wait.sessionID, wait.verifier, wait.expires = p.User.ID, p.Session.ID, secrets.Token(), time.Now().Add(cloudSignInLife)
	if err := s.clouds.add(state, wait, time.Now()); err != nil {
		return nil, err
	}
	note(ctx, "kind", wait.app.Kind)
	return apigen.StartCloudSignIn200JSONResponse{URL: wait.app.AuthURL(state, wait.verifier), RedirectURI: wait.app.RedirectURI(), ExpiresAt: wait.expires.Unix()}, nil
}

func (s *Server) cloudTarget(ctx context.Context, b apigen.CloudSignInInput) (wait cloudSignIn, err error) {
	if b.TargetID != nil {
		return s.connectAgain(ctx, *b.TargetID, b)
	}
	kind := string(deref(b.Kind))
	if kind != cloudauth.Google && kind != cloudauth.Microsoft {
		return wait, badInput("kind", "Choose Google Drive or OneDrive.")
	}
	if wait.target.name, wait.target.password, err = targetBasics(deref(b.Name), deref(b.Password)); err != nil {
		return wait, err
	}
	if taken, err := s.Store.BackupTargetNamed(ctx, wait.target.name); err != nil || taken > 0 { // before the sign-in is used up
		return wait, cmp.Or(err, badInput("name", "A target with this name exists already."))
	}
	wait.target.repository = kind + ":" + strings.TrimSpace(deref(b.Folder))
	if err := validate.BackupRepository(wait.target.repository); err != nil {
		return wait, badInput("folder", "%s", sentence(err))
	}
	wait.app = cloudauth.App{Kind: kind, ID: strings.TrimSpace(deref(b.ClientID)), Secret: strings.TrimSpace(deref(b.ClientSecret)), Tenant: strings.TrimSpace(deref(b.Tenant))}
	return wait, nil
}

// connectAgain fills in what the person didn't change.
func (s *Server) connectAgain(ctx context.Context, id int64, b apigen.CloudSignInInput) (wait cloudSignIn, err error) {
	place, err := s.cloudPlace(ctx, s.Store.Queries, id)
	if err != nil {
		return wait, err
	}
	old := place.Cloud[0]
	wait.again = id
	wait.app = cloudauth.App{Kind: validate.RepositoryKind(place.Target.Repository), ID: old.ClientID, Secret: old.ClientSecret, Tenant: old.Tenant}
	if v := strings.TrimSpace(deref(b.ClientID)); v != "" {
		wait.app.ID = v
	}
	if v := strings.TrimSpace(deref(b.ClientSecret)); v != "" {
		wait.app.Secret = v
	}
	if b.Tenant != nil {
		wait.app.Tenant = strings.TrimSpace(*b.Tenant)
	}
	if wait.app.Kind == cloudauth.Google && googleProject(wait.app.ID) != googleProject(old.ClientID) {
		return wait, badInput("client_id", "Use an app of the same Google project. Another one can't see the backups that are there.")
	}
	return wait, nil
}

// googleProject is the number at the start of a client ID. The narrow access shows only files made by the same project.
func googleProject(clientID string) string {
	number, _, _ := strings.Cut(clientID, "-")
	return number
}

func (s *Server) cloudPlace(ctx context.Context, q *db.Queries, id int64) (*jobs.BackupPlace, error) {
	target, err := q.GetBackupTarget(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	place, err := jobs.OpenTarget(s.Box, target)
	if err != nil {
		return nil, err
	}
	if len(place.Cloud) != 1 {
		return nil, badInput("target_id", "Only Google Drive and OneDrive have a sign-in.")
	}
	return place, nil
}

func checkApp(a cloudauth.App) error {
	if validate.CloudCredential(a.ID) != nil {
		return badInput("client_id", "Enter the client ID of your app.")
	}
	if validate.CloudCredential(a.Secret) != nil {
		return badInput("client_secret", "Enter the client secret of your app.")
	}
	if a.Tenant == "" {
		return nil
	}
	if a.Kind != cloudauth.Microsoft || validate.TenantID(a.Tenant) != nil {
		return badInput("tenant", "Enter the directory ID of your organization at Microsoft, or leave this empty.")
	}
	return nil
}

func (s *Server) FinishCloudSignIn(ctx context.Context, in apigen.FinishCloudSignInRequestObject) (apigen.FinishCloudSignInResponseObject, error) {
	answer, err := cloudauth.ReadAnswer(in.Body.Address)
	if err != nil {
		return nil, signInProblem(err)
	}
	wait, err := s.clouds.take(answer.State, who(ctx).Session, time.Now())
	if err != nil {
		return nil, err
	}
	account, err := s.cloudAccount(ctx, wait, answer)
	if err != nil {
		return nil, signInProblem(err)
	}
	if wait.again != 0 {
		return s.reconnect(ctx, wait.again, account)
	}
	wait.target.cloud = &account
	id, err := s.addTarget(ctx, wait.target)
	if err != nil {
		return nil, err
	}
	return apigen.FinishCloudSignIn200JSONResponse{ID: id, Password: &wait.target.password}, nil
}

func signInProblem(err error) error {
	var m cloudauth.Message
	if errors.As(err, &m) {
		return badInput("address", "%s", m)
	}
	return err
}

func (s *Server) cloudAccount(ctx context.Context, wait cloudSignIn, answer cloudauth.Answer) (a ops.CloudAccount, err error) {
	if answer.Refused != "" {
		return a, cloudauth.Refused(wait.app, answer.Refused)
	}
	token, err := s.clouds.client.Exchange(ctx, wait.app, answer.Code, wait.verifier)
	if err != nil {
		return a, err
	}
	drive, kind, err := s.clouds.client.Drive(ctx, wait.app, token)
	return ops.CloudAccount{ClientID: wait.app.ID, ClientSecret: wait.app.Secret, Tenant: wait.app.Tenant, Drive: drive, DriveType: kind, Token: token}, err
}

// reconnect keeps the target with its password and backups, so it has to be the same storage.
func (s *Server) reconnect(ctx context.Context, id int64, account ops.CloudAccount) (apigen.FinishCloudSignInResponseObject, error) {
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		place, err := s.cloudPlace(ctx, q, id)
		if err != nil {
			return err
		}
		if place.Cloud[0].Drive != account.Drive {
			return badInput("address", "This is another account. Sign in with the one that holds the backups, or add a new target for this one.")
		}
		note(ctx, "name", place.Target.Name)
		sealed, err := s.Box.SealJSON(jobs.TargetLabel(place.Target.Name, "cloud"), account)
		if err != nil {
			return err
		}
		_, err = q.SetCloudAccount(ctx, db.SetCloudAccountParams{CloudEnc: sealed, ID: id})
		return err
	})
	if err != nil {
		return nil, err
	}
	return apigen.FinishCloudSignIn200JSONResponse{ID: id}, jobs.ForgetSignInAlert(ctx, s.deps(), id)
}
