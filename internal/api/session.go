package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	qr "rsc.io/qr"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/languages"
	"bulwarkcp/internal/store/db"
)

func (s *Server) sessionInfo(ctx context.Context) (apigen.SessionInfo, error) {
	info := apigen.SessionInfo{State: "anonymous", Features: &[]apigen.FeatureName{}, Languages: new(languages.Enabled(ctx, s.Store)), PasskeySupported: new(!acme.IsAddress(from(ctx).host))}
	p := who(ctx)
	if p == nil {
		n, err := s.Store.CountUsers(ctx)
		if n == 0 {
			info.State = "setup"
		}
		return info, err
	}
	if p.Session != nil {
		info.State, info.Csrf = apigen.SessionInfoState(p.Session.State), p.Session.Csrf
		info.ReauthUntil = new(s.Auth.ReauthUntil(p.Session))
		if s.asksNoConfirmation(ctx) {
			info.ReauthUntil = new(time.Now().AddDate(1, 0, 0).Unix())
		}
	} else {
		info.State = "full"
	}
	if info.State == "second_factor" { // reveal nothing but the ways to continue
		keys, err := s.Store.CountPasskeys(ctx, p.User.ID)
		info.User = &apigen.User{Totp: p.User.TotpEnabled != 0, Passkeys: int(min(keys, 1)), SiteIds: []int64{}}
		return info, err
	}
	user, err := s.userOut(ctx, p.User)
	if err != nil {
		return info, err
	}
	info.User, info.EmailMinutes = &user, new(int(p.User.EmailMinutes))
	if p.Customer == nil {
		info.Version = s.Version
	}
	for _, f := range features.List(ctx, s.Store) {
		if hearsOf(p, f) {
			*info.Features = append(*info.Features, apigen.FeatureName(f))
		}
	}
	name, err := s.Store.Setting(ctx, "hostname")
	if err != nil {
		return info, err
	}
	info.Hostname = &name
	off, err := s.Store.Setting(ctx, jobs.SettingCertificatesOff)
	info.AutoCertificates = new(off != "1")
	return info, err
}

func (s *Server) userOut(ctx context.Context, u db.User) (apigen.User, error) {
	keys, err := s.Store.CountPasskeys(ctx, u.ID)
	if err != nil {
		return apigen.User{}, err
	}
	sites, err := s.Store.ListGrants(ctx, u.ID)
	if err != nil {
		return apigen.User{}, err
	}
	out := apigen.User{
		ID: u.ID, Email: u.Email, Name: u.Name, Role: apigen.UserRole(u.Role), Totp: u.TotpEnabled != 0, Passkeys: int(keys),
		Disabled: u.Disabled != 0, SiteIds: sites, CreatedAt: u.CreatedAt,
	}
	limits, err := s.Store.GetCustomer(ctx, u.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	account, err := s.customerOut(ctx, limits)
	out.Role, out.Customer = apigen.UserRole(auth.RoleCustomer), &account
	return out, err
}

// endSetupLimit must not spoil the sign-in: the next one tries again.
func (s *Server) endSetupLimit(ctx context.Context) {
	var id int64
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		spec, ended, err := jobs.EndSetupLimit(ctx, q)
		if err != nil || !ended {
			return err
		}
		id, err = s.enqueueIn(ctx, q, spec)
		return err
	})
	if err != nil {
		s.Log.Error("open the panel after its setup", "error", err)
	} else if id != 0 {
		s.announce(ctx, id)
	}
}

// signIn starts a session, sets the cookie and returns the new state.
func (s *Server) signIn(ctx context.Context, user db.User, state string) (apigen.SessionInfo, error) {
	req := from(ctx)
	var old *db.Session
	if req.who != nil {
		old = req.who.Session
	}
	token, session, err := s.Auth.StartSession(ctx, user, state, req.client, old)
	if errors.Is(err, auth.ErrEnded) {
		return apigen.SessionInfo{}, errSignIn
	}
	if err != nil {
		return apigen.SessionInfo{}, err
	}
	http.SetCookie(req.w, auth.Cookie(token, req.https))
	created := req.allowed == "Setup" // this browser made the account, so it is no stranger when the second factor follows
	if state == auth.StateFull && !created {
		s.tellNewBrowser(ctx, user)
	}
	if state == auth.StateFull || created {
		if err := s.rememberBrowser(ctx, user); err != nil {
			return apigen.SessionInfo{}, err
		}
	}
	if req.who, err = s.Auth.PrincipalFor(ctx, user.ID); err != nil {
		return apigen.SessionInfo{}, err
	}
	req.who.Session = &session
	if state == auth.StateFull && auth.Role(user.Role) == auth.RoleOwner {
		s.endSetupLimit(ctx)
	}
	return s.sessionInfo(ctx)
}

// rememberBrowser lets this browser sign in while others are locked out. The cookie ends with the password.
func (s *Server) rememberBrowser(ctx context.Context, user db.User) error {
	known, err := s.Auth.DeviceCookie(user, from(ctx).https)
	if err == nil {
		http.SetCookie(from(ctx).w, known)
	}
	return err
}

// refuseSignIn writes the line that fail2ban counts, see fail2banFiles. Browsers that somebody signed in with before never count, so that a
// forgotten password doesn't lock its owner out.
func (s *Server) refuseSignIn(ctx context.Context, err error) error {
	req := from(ctx)
	guessed := errors.Is(err, auth.ErrInvalid) || errors.Is(err, auth.ErrEnded) || errors.Is(err, auth.ErrLocked) || errors.Is(err, auth.ErrCodesLocked)
	if ip, bad := netip.ParseAddr(req.client.IP); guessed && req.proxied && !req.shared && bad == nil && !ip.IsPrivate() {
		if _, _, known := s.Auth.KnownDevice(ctx, req.client); !known {
			s.Log.Info("sign-in failed", "address", ip.Unmap().WithZone("").String())
		}
	}
	return signInError(err)
}

func signInError(err error) error {
	switch {
	case errors.Is(err, auth.ErrInvalid):
		return problem(http.StatusUnauthorized, "invalid_login", "The sign-in details are not correct.")
	case errors.Is(err, auth.ErrLocked):
		return problem(http.StatusTooManyRequests, "locked", "Too many failed attempts. Wait a few minutes, use a passkey, or a browser you have signed in with before.")
	case errors.Is(err, auth.ErrCodesLocked):
		return problem(http.StatusTooManyRequests, "locked", "Too many wrong codes. Use a passkey or a browser you have signed in with before, or try again later. It can take a day.")
	case errors.Is(err, auth.ErrEnded):
		return problem(http.StatusUnauthorized, "signed_out", "Too many failed attempts. Sign in again.")
	}
	return err
}

// explain passes on what is written for people. Anything else, such as a database error, only reaches the log.
func explain(err error, status int, code string) error {
	if m, ok := errors.AsType[auth.Message](err); ok {
		return problem(status, code, "%s", sentence(m))
	}
	return err
}

const (
	loginsPerSource   = 20
	loginsPerNetwork  = 100 // an IPv6 /48, which has 65,536 sources
	loginsPerAccount  = 60  // of all its known browsers
	loginsPerListener = 300
)

// source groups attempts by where they come from. An IPv6 customer owns a whole /64. All tunnels share the loopback
// address; hosted sites can't use it (see LocalGuard).
func (r *request) source() string {
	if !r.proxied {
		return "loopback"
	}
	ip, err := netip.ParseAddr(r.client.IP)
	if err != nil {
		return "unknown"
	}
	if ip = ip.Unmap(); ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}

// sourceFits counts the source, and with IPv6 the network around it first, so that one network can't fill the list of sources.
func (r *request) sourceFits(allow func(key string, max int) bool) bool {
	if ip, err := netip.ParseAddr(r.client.IP); err == nil && ip.Unmap().Is6() && !allow(netip.PrefixFrom(ip.WithZone(""), 48).Masked().String(), loginsPerNetwork) {
		return false
	}
	return allow(r.source(), loginsPerSource)
}

var errTooFast = &Problem{Status: http.StatusTooManyRequests, Code: "locked", Message: "Too many attempts. Wait a minute."}

// limitLogins counts accounts and listeners apart from the sources, whose number strangers choose.
func (s *Server) limitLogins(ctx context.Context) error {
	req := from(ctx)
	ok, known := s.ownLimit(ctx)
	switch {
	case known:
	case !req.proxied:
		ok = s.logins.allow("all:loopback", loginsPerListener)
	default:
		ok = req.sourceFits(s.sources.allow) && s.logins.allow("all:proxy", loginsPerListener)
	}
	if !ok {
		return errTooFast
	}
	return nil
}

// limitPasskeys has no limit for all strangers together, and a full list of sources keeps nobody out: a passkey can't be guessed, and a
// try costs no memory and little time.
func (s *Server) limitPasskeys(ctx context.Context) error {
	req := from(ctx)
	ok, known := s.ownLimit(ctx)
	switch {
	case known:
	case !req.proxied:
		ok = s.logins.allow("passkeys:loopback", loginsPerListener)
	default:
		ok = req.sourceFits(s.passkeys.allowNew)
	}
	if !ok {
		return errTooFast
	}
	return nil
}

// ownLimit is for people already signed in and for browsers they signed in with before: a flood of strangers can't keep them out.
func (s *Server) ownLimit(ctx context.Context) (ok, known bool) {
	req := from(ctx)
	if req.who != nil && req.who.Session != nil && req.who.Session.State == auth.StateFull {
		return s.logins.allow("user:"+strconv.FormatInt(req.who.User.ID, 10), loginsPerSource), true
	}
	device, user, known := s.Auth.KnownDevice(ctx, req.client)
	if !known {
		return false, false
	}
	// An account can collect browsers, so it has a limit of its own and comes first: they must not fill the list of devices. A browser
	// over its limit takes nothing from the others.
	account := "devices:" + strconv.FormatInt(user, 10)
	return s.logins.room(account, loginsPerAccount) && s.devices.allow(device, loginsPerSource) && s.logins.allow(account, loginsPerAccount), true
}

func (s *Server) GetSession(ctx context.Context, _ apigen.GetSessionRequestObject) (apigen.GetSessionResponseObject, error) {
	info, err := s.sessionInfo(ctx)
	return apigen.GetSession200JSONResponse(info), err
}

func (s *Server) Setup(ctx context.Context, in apigen.SetupRequestObject) (apigen.SetupResponseObject, error) {
	if err := s.limitLogins(ctx); err != nil {
		return nil, err
	}
	if err := checkAccount(in.Body.Name, in.Body.Email); err != nil {
		return nil, err
	}
	user, err := s.Auth.Accept(ctx, in.Body.Token, in.Body.Name, in.Body.Email, in.Body.Password)
	if err != nil {
		return nil, explain(err, http.StatusUnprocessableEntity, "invalid")
	}
	state, err := s.Auth.StateAfterPassword(ctx, user)
	if err != nil {
		return nil, err
	}
	info, err := s.signIn(ctx, user, state)
	return apigen.Setup200JSONResponse(info), err
}

func sentence(err error) string {
	m := err.Error()
	return strings.ToUpper(m[:1]) + strings.TrimSuffix(m[1:], ".") + "."
}

func (s *Server) Login(ctx context.Context, in apigen.LoginRequestObject) (apigen.LoginResponseObject, error) {
	if err := s.limitLogins(ctx); err != nil {
		return nil, err
	}
	user, err := s.Auth.Password(ctx, in.Body.Email, in.Body.Password, from(ctx).client)
	if err != nil {
		return nil, s.refuseSignIn(ctx, err)
	}
	state, err := s.Auth.StateAfterPassword(ctx, user)
	if err != nil {
		return nil, err
	}
	info, err := s.signIn(ctx, user, state)
	return apigen.Login200JSONResponse(info), err
}

// pending returns the user whose password was accepted and who owes a second factor.
func (s *Server) pending(ctx context.Context) (db.User, error) {
	if err := s.limitLogins(ctx); err != nil {
		return db.User{}, err
	}
	p := who(ctx)
	if p == nil || p.Session == nil || p.Session.State != auth.StateSecondFactor {
		return db.User{}, errSignIn
	}
	return p.User, nil
}

func (s *Server) LoginTotp(ctx context.Context, in apigen.LoginTotpRequestObject) (apigen.LoginTotpResponseObject, error) {
	user, err := s.pending(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Auth.TOTP(ctx, user, in.Body.Code, from(ctx).client); err != nil {
		s.alertGuessing(ctx, user, err)
		return nil, s.refuseSignIn(ctx, err)
	}
	info, err := s.signIn(ctx, user, auth.StateFull)
	return apigen.LoginTotp200JSONResponse(info), err
}

func (s *Server) LoginRecovery(ctx context.Context, in apigen.LoginRecoveryRequestObject) (apigen.LoginRecoveryResponseObject, error) {
	user, err := s.pending(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Auth.Recovery(ctx, user, in.Body.Code, from(ctx).client); err != nil {
		s.alertGuessing(ctx, user, err)
		return nil, s.refuseSignIn(ctx, err)
	}
	info, err := s.signIn(ctx, user, auth.StateFull)
	return apigen.LoginRecovery200JSONResponse(info), err
}

// alertGuessing tells that somebody has the password of an account, by its address: people choose their names. It stays open until the password changes.
func (s *Server) alertGuessing(ctx context.Context, user db.User, failure error) {
	if !errors.Is(failure, auth.ErrGuessing) {
		return
	}
	err := s.tellGuessing(context.WithoutCancel(ctx), jobs.Alert{
		Key: auth.GuessAlertKey(user.ID), Severity: "critical", Title: "Somebody guesses the sign-in codes of " + user.Email,
		Detail: "The password was right, but many codes after it were wrong. If this wasn't " + user.Email + ", the password is known to somebody else: change it under Account.",
	})
	if err != nil {
		s.Log.Error("alert about wrong codes", "user", user.ID, "error", err)
	}
}

// guessAlertPause: everybody can raise and close this alert for their own account, so the channels hear of each only once in this time.
const guessAlertPause = 24 * time.Hour

// tellGuessing sends the alert, or only shows it in the panel if the channels heard of this account a short while ago. The cause holds
// when it was sent. One that was only shown has none, so it is sent if the guessing goes on after the pause.
func (s *Server) tellGuessing(ctx context.Context, a jobs.Alert) error {
	now := time.Now()
	earlier, err := s.Store.ListAlerts(ctx, 0)
	if err != nil {
		return fmt.Errorf("earlier alerts: %w", err)
	}
	quiet := false
	for _, old := range earlier {
		if old.Key != a.Key {
			continue
		}
		sent, _ := strconv.ParseInt(old.Cause, 10, 64)
		if old.ResolvedAt == 0 && sent > 0 {
			return nil
		}
		quiet = quiet || old.Notified != 0 && sent > now.Add(-guessAlertPause).Unix()
	}
	if quiet {
		return s.showAlert(ctx, a)
	}
	a.Cause = strconv.FormatInt(now.Unix(), 10)
	return jobs.RaiseAlert(ctx, s.deps(), a)
}

// showAlert opens an alert without a message to the channels.
func (s *Server) showAlert(ctx context.Context, a jobs.Alert) error {
	var id int64
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		_, err := q.OpenAlert(ctx, a.Key)
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		id, err = q.CreateAlert(ctx, db.CreateAlertParams{Key: a.Key, Severity: a.Severity, Title: a.Title, Detail: a.Detail, Cause: a.Cause, SiteID: a.SiteID, OpenedAt: time.Now().Unix()})
		return err
	})
	if err != nil || id == 0 {
		return err
	}
	return events.Publish(ctx, s.Store, events.Event{Type: "alert", SiteID: a.SiteID, AdminOnly: a.SiteID == nil, Data: map[string]any{"id": id, "open": true}})
}

func (s *Server) clearGuessing(ctx context.Context, userID int64) {
	if err := jobs.ClearAlert(context.WithoutCancel(ctx), s.deps(), auth.GuessAlertKey(userID)); err != nil {
		s.Log.Error("alert about wrong codes", "user", userID, "error", err)
	}
}

var errNoPasskeyHere = &Problem{Status: http.StatusConflict, Code: "passkey_unavailable", Message: "Browsers use passkeys only with a name, not at an IP address. Use your authenticator app or a recovery code, or open the panel by name."}

// passkeysWork: WebAuthn binds a passkey to a domain, and an IP address isn't one.
func passkeysWork(ctx context.Context) error {
	if acme.IsAddress(from(ctx).host) {
		return errNoPasskeyHere
	}
	return nil
}

// panelAtAddress reports whether the panel opens at an IP address, or is about to. Everybody with a passkey needs an authenticator app then:
// a passkey asks for a second factor that can't be used there.
func (s *Server) panelAtAddress(ctx context.Context) (bool, error) {
	wanted, err := jobs.WantedPanel(ctx, s.Store)
	if err != nil {
		return false, err
	}
	now, err := s.Store.Setting(ctx, jobs.SettingHostname)
	return acme.IsAddress(wanted.Hostname) || acme.IsAddress(now), err
}

// mayAddPasskey keeps an account without an authenticator app from locking itself out of a panel at an IP address.
func (s *Server) mayAddPasskey(ctx context.Context, user db.User) error {
	if err := passkeysWork(ctx); err != nil || user.TotpEnabled != 0 {
		return err
	}
	if at, err := s.panelAtAddress(ctx); err != nil || !at {
		return err
	}
	return problem(http.StatusConflict, "passkey_unavailable", "Set up an authenticator app first. The panel opens at an IP address, where a passkey alone couldn't sign you in.")
}

func webauthnOptions(v any, err error) (apigen.WebAuthnOptions, error) {
	if err != nil {
		return apigen.WebAuthnOptions{}, explain(err, http.StatusBadRequest, "passkey")
	}
	return apigen.WebAuthnOptions{Options: fromJSON[map[string]any](toJSON(v))}, nil
}

func (s *Server) LoginPasskeyBegin(ctx context.Context, _ apigen.LoginPasskeyBeginRequestObject) (apigen.LoginPasskeyBeginResponseObject, error) {
	if err := cmp.Or(passkeysWork(ctx), s.limitPasskeys(ctx)); err != nil {
		return nil, err
	}
	out, err := webauthnOptions(s.Auth.BeginLogin(nil, from(ctx).host, from(ctx).origin))
	return apigen.LoginPasskeyBegin200JSONResponse(out), err
}

func (s *Server) passkeyUser(ctx context.Context, session *db.Session, response map[string]any) (db.User, error) {
	raw, err := json.Marshal(response)
	if err != nil {
		return db.User{}, err
	}
	user, err := s.Auth.FinishLogin(ctx, session, from(ctx).host, from(ctx).origin, raw)
	if err != nil {
		return user, explain(err, http.StatusUnauthorized, "passkey")
	}
	return user, nil
}

func (s *Server) LoginPasskeyFinish(ctx context.Context, in apigen.LoginPasskeyFinishRequestObject) (apigen.LoginPasskeyFinishResponseObject, error) {
	if err := s.limitPasskeys(ctx); err != nil {
		return nil, err
	}
	user, err := s.passkeyUser(ctx, nil, in.Body.Response)
	if err != nil {
		return nil, err
	}
	info, err := s.signIn(ctx, user, auth.StateFull)
	return apigen.LoginPasskeyFinish200JSONResponse(info), err
}

func (s *Server) Logout(ctx context.Context, _ apigen.LogoutRequestObject) (apigen.LogoutResponseObject, error) {
	req := from(ctx)
	http.SetCookie(req.w, auth.Cookie("", req.https))
	if req.who != nil && req.who.Session != nil {
		if _, err := s.Store.DeleteSession(ctx, db.DeleteSessionParams{ID: req.who.Session.ID, UserID: req.who.User.ID}); err != nil {
			return nil, err
		}
	}
	return apigen.Logout204Response{}, nil
}

// browser returns the caller's session; API tokens have none.
func browser(ctx context.Context) (*auth.Principal, error) {
	p := who(ctx)
	if p.Session == nil {
		return nil, errBrowserOnly
	}
	return p, nil
}

func (s *Server) confirmed(ctx context.Context, p *auth.Principal) (apigen.SessionInfo, error) {
	if err := s.Auth.Confirm(ctx, p.Session); err != nil {
		return apigen.SessionInfo{}, err
	}
	return s.sessionInfo(ctx)
}

// Reauth asks for the second factor of the account: the authenticator code or a passkey. The password alone is enough only
// for an account without one.
func (s *Server) Reauth(ctx context.Context, in apigen.ReauthRequestObject) (apigen.ReauthResponseObject, error) {
	p, err := browser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limitLogins(ctx); err != nil {
		return nil, err
	}
	keys, err := s.Store.CountPasskeys(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	code, password := "", deref(in.Body.Password)
	switch {
	case p.User.TotpEnabled != 0:
		if code = deref(in.Body.Code); code == "" {
			return nil, badInput("code", "Enter the code from your authenticator app.")
		}
	case keys > 0 && passkeysWork(ctx) != nil:
		return nil, errNoPasskeyHere
	case keys > 0:
		return nil, problem(http.StatusForbidden, "passkey_required", "Confirm with your passkey. The password alone is not enough for this account.")
	case password == "":
		return nil, badInput("password", "Enter your password.")
	}
	if err := s.Auth.ConfirmSession(ctx, p, password, code); err != nil {
		return nil, signInError(err)
	}
	info, err := s.confirmed(ctx, p)
	return apigen.Reauth200JSONResponse(info), err
}

func (s *Server) ReauthPasskeyBegin(ctx context.Context, _ apigen.ReauthPasskeyBeginRequestObject) (apigen.ReauthPasskeyBeginResponseObject, error) {
	p, err := browser(ctx)
	if err != nil {
		return nil, err
	}
	if err := cmp.Or(passkeysWork(ctx), s.limitLogins(ctx)); err != nil {
		return nil, err
	}
	out, err := webauthnOptions(s.Auth.BeginLogin(p.Session, from(ctx).host, from(ctx).origin))
	return apigen.ReauthPasskeyBegin200JSONResponse(out), err
}

func (s *Server) ReauthPasskeyFinish(ctx context.Context, in apigen.ReauthPasskeyFinishRequestObject) (apigen.ReauthPasskeyFinishResponseObject, error) {
	p, err := browser(ctx)
	if err != nil {
		return nil, err
	}
	user, err := s.passkeyUser(ctx, p.Session, in.Body.Response)
	if err != nil {
		return nil, err
	}
	if user.ID != p.User.ID {
		return nil, problem(http.StatusUnauthorized, "passkey", "This passkey belongs to another account.")
	}
	info, err := s.confirmed(ctx, p)
	return apigen.ReauthPasskeyFinish200JSONResponse(info), err
}

func (s *Server) SetDisplay(ctx context.Context, in apigen.SetDisplayRequestObject) (apigen.SetDisplayResponseObject, error) {
	p, err := browser(ctx)
	if err != nil {
		return nil, err
	}
	if in.Body.EmailMinutes < 1 || in.Body.EmailMinutes > 10 {
		return nil, badInput("email_minutes", "Choose 1 to 10 minutes.")
	}
	return apigen.SetDisplay204Response{}, s.Store.SetEmailMinutes(ctx, db.SetEmailMinutesParams{EmailMinutes: int64(in.Body.EmailMinutes), ID: p.User.ID})
}

func (s *Server) ChangePassword(ctx context.Context, in apigen.ChangePasswordRequestObject) (apigen.ChangePasswordResponseObject, error) {
	p, err := browser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limitLogins(ctx); err != nil {
		return nil, err
	}
	if err := s.Auth.ConfirmSession(ctx, p, in.Body.Current, ""); err != nil {
		return nil, signInError(err)
	}
	hash, err := auth.HashPassword(in.Body.New)
	if err != nil {
		return nil, explain(err, http.StatusUnprocessableEntity, "invalid")
	}
	deleteTokens := in.Body.DeleteTokens == nil || *in.Body.DeleteTokens
	note(ctx, "delete_tokens", deleteTokens)
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetPasswordHash(ctx, db.SetPasswordHashParams{PasswordHash: hash, ID: p.User.ID}); err != nil {
			return err
		}
		if deleteTokens {
			if err := cmp.Or(q.DeleteTokensOfUser(ctx, db.DeleteTokensOfUserParams{UserID: p.User.ID}), q.DeleteConnectionsOfUser(ctx, p.User.ID)); err != nil {
				return err
			}
		}
		// The count of wrong passwords stays, see auth.Service.succeeded.
		if err := q.ClearCodeFailures(ctx, p.User.ID); err != nil {
			return err
		}
		// Whoever knew the old password is signed out.
		return q.DeleteSessionsOfUser(ctx, db.DeleteSessionsOfUserParams{UserID: p.User.ID, ID: p.Session.ID})
	})
	if err != nil {
		return nil, err
	}
	s.clearGuessing(ctx, p.User.ID)
	user := p.User
	user.PasswordHash = hash
	return apigen.ChangePassword204Response{}, s.rememberBrowser(ctx, user)
}

func (s *Server) TotpBegin(ctx context.Context, _ apigen.TotpBeginRequestObject) (apigen.TotpBeginResponseObject, error) {
	p, err := s.mayEnroll(ctx)
	if err != nil {
		return nil, err
	}
	secret, uri, err := s.Auth.BeginTOTP(ctx, p.User, "BulwarkCP "+from(ctx).host)
	if err != nil {
		return nil, explain(err, http.StatusConflict, "conflict")
	}
	svg, err := qrSVG(uri)
	return apigen.TotpBegin200JSONResponse{Secret: secret, URI: uri, QrSvg: svg}, err
}

// mayEnroll lets an account without a second factor add the first one, and asks everyone else to confirm first.
func (s *Server) mayEnroll(ctx context.Context) (*auth.Principal, error) {
	p, err := browser(ctx)
	if err != nil {
		return nil, err
	}
	if p.Session.State == auth.StateEnroll {
		// Only the first factor may be added with just the password.
		state, err := s.Auth.StateAfterPassword(ctx, p.User)
		if err != nil {
			return nil, err
		}
		if state == auth.StateSecondFactor {
			return nil, errSignIn
		}
		return p, nil
	}
	if !s.Auth.RecentlyConfirmed(p.Session) {
		return nil, errReauth
	}
	return p, nil
}

func (s *Server) TotpConfirm(ctx context.Context, in apigen.TotpConfirmRequestObject) (apigen.TotpConfirmResponseObject, error) {
	p, err := s.mayEnroll(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.limitLogins(ctx); err != nil {
		return nil, err
	}
	if err := s.Auth.ConfirmTOTP(ctx, p.User, in.Body.Code); err != nil {
		if !errors.Is(err, auth.ErrInvalid) {
			return nil, explain(err, http.StatusConflict, "conflict")
		}
		return nil, badInput("code", "This code is not correct. Check the clock of your phone and try the next code.")
	}
	codes, err := s.Auth.NewRecoveryCodes(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	if p.Session.State == auth.StateEnroll {
		if _, err := s.signIn(ctx, p.User, auth.StateFull); err != nil {
			return nil, err
		}
	}
	return apigen.TotpConfirm200JSONResponse{Codes: codes}, nil
}

func (s *Server) TotpDisable(ctx context.Context, _ apigen.TotpDisableRequestObject) (apigen.TotpDisableResponseObject, error) {
	id := who(ctx).User.ID
	keys, err := s.Store.CountPasskeys(ctx, id)
	if err != nil {
		return nil, err
	}
	if at, err := s.panelAtAddress(ctx); err != nil {
		return nil, err
	} else if at && keys > 0 {
		return nil, problem(http.StatusConflict, "last_factor", "The panel opens at an IP address, where your passkeys don't work. Keep the authenticator app, or remove the passkeys first.")
	}
	return apigen.TotpDisable204Response{}, s.Store.Tx(ctx, func(q *db.Queries) error {
		// The recovery codes came with the app and end with it.
		if err := cmp.Or(q.DeleteRecoveryCodes(ctx, id), q.RemoveTotp(ctx, id)); err != nil {
			return err
		}
		return keepOneFactor(ctx, q, id, "Add a passkey first. This server requires a second factor.")
	})
}

// keepOneFactor comes after a removal, in the same transaction: two removals at once must not take both factors.
func keepOneFactor(ctx context.Context, q *db.Queries, userID int64, message string) error {
	optional, err := q.GetSetting(ctx, "second_factor_optional")
	if err != nil && !errors.Is(err, sql.ErrNoRows) || optional == "1" {
		return err
	}
	user, err := q.GetUser(ctx, userID)
	if err != nil || user.TotpEnabled != 0 {
		return err
	}
	if keys, err := q.CountPasskeys(ctx, userID); err != nil || keys > 0 {
		return err
	}
	return problem(http.StatusConflict, "last_factor", "%s", message)
}

func (s *Server) NewRecoveryCodes(ctx context.Context, _ apigen.NewRecoveryCodesRequestObject) (apigen.NewRecoveryCodesResponseObject, error) {
	codes, err := s.Auth.NewRecoveryCodes(ctx, who(ctx).User.ID)
	return apigen.NewRecoveryCodes200JSONResponse{Codes: codes}, err
}

func passkeyOut(k db.Passkey) apigen.Passkey {
	return apigen.Passkey{ID: k.ID, Name: k.Name, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt}
}

func (s *Server) ListPasskeys(ctx context.Context, _ apigen.ListPasskeysRequestObject) (apigen.ListPasskeysResponseObject, error) {
	rows, err := s.Store.ListPasskeys(ctx, who(ctx).User.ID)
	return apigen.ListPasskeys200JSONResponse(mapAll(rows, passkeyOut)), err
}

func (s *Server) PasskeyBegin(ctx context.Context, _ apigen.PasskeyBeginRequestObject) (apigen.PasskeyBeginResponseObject, error) {
	p, err := s.mayEnroll(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.mayAddPasskey(ctx, p.User); err != nil {
		return nil, err
	}
	out, err := webauthnOptions(s.Auth.BeginRegistration(ctx, p.User, from(ctx).host, from(ctx).origin))
	return apigen.PasskeyBegin200JSONResponse(out), err
}

func (s *Server) PasskeyFinish(ctx context.Context, in apigen.PasskeyFinishRequestObject) (apigen.PasskeyFinishResponseObject, error) {
	p, err := s.mayEnroll(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.mayAddPasskey(ctx, p.User); err != nil {
		return nil, err
	}
	if err := checkName(deref(in.Body.Name)); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(in.Body.Response)
	if err != nil {
		return nil, err
	}
	key, err := s.Auth.FinishRegistration(ctx, p.User, from(ctx).host, from(ctx).origin, deref(in.Body.Name), raw)
	if err != nil {
		return nil, explain(err, http.StatusBadRequest, "passkey")
	}
	if p.Session.State == auth.StateEnroll {
		if _, err := s.signIn(ctx, p.User, auth.StateFull); err != nil {
			return nil, err
		}
	}
	return apigen.PasskeyFinish200JSONResponse(passkeyOut(key)), nil
}

func (s *Server) DeletePasskey(ctx context.Context, in apigen.DeletePasskeyRequestObject) (apigen.DeletePasskeyResponseObject, error) {
	id := who(ctx).User.ID
	return apigen.DeletePasskey204Response{}, s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := found(q.DeletePasskey(ctx, db.DeletePasskeyParams{ID: in.ID, UserID: id})); err != nil {
			return err
		}
		return keepOneFactor(ctx, q, id, "Add another passkey or an authenticator app first. This server requires a second factor.")
	})
}

func (s *Server) ListSessions(ctx context.Context, _ apigen.ListSessionsRequestObject) (apigen.ListSessionsResponseObject, error) {
	p := who(ctx)
	rows, err := s.Store.ListSessions(ctx, p.User.ID)
	return apigen.ListSessions200JSONResponse(mapAll(rows, func(x db.Session) apigen.Session {
		return apigen.Session{ID: x.ID, IP: x.Ip, UserAgent: x.UserAgent, CreatedAt: x.CreatedAt, SeenAt: x.SeenAt, Current: p.Session != nil && p.Session.ID == x.ID}
	})), err
}

func (s *Server) DeleteSession(ctx context.Context, in apigen.DeleteSessionRequestObject) (apigen.DeleteSessionResponseObject, error) {
	return apigen.DeleteSession204Response{}, found(s.Store.DeleteSession(ctx, db.DeleteSessionParams{ID: in.ID, UserID: who(ctx).User.ID}))
}

func (s *Server) ListTokens(ctx context.Context, _ apigen.ListTokensRequestObject) (apigen.ListTokensResponseObject, error) {
	rows, err := s.Store.ListTokens(ctx, who(ctx).User.ID)
	return apigen.ListTokens200JSONResponse(mapAll(rows, func(t db.ApiToken) apigen.APIToken {
		return apigen.APIToken{ID: t.ID, Name: t.Name, ReadOnly: t.ReadOnly != 0, ExpiresAt: t.ExpiresAt, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt}
	})), err
}

func (s *Server) CreateToken(ctx context.Context, in apigen.CreateTokenRequestObject) (apigen.CreateTokenResponseObject, error) {
	if strings.TrimSpace(in.Body.Name) == "" || in.Body.Days < 1 || in.Body.Days > 365 {
		return nil, badInput("name", "Enter a name and a lifetime of 1 to 365 days.")
	}
	if err := checkName(in.Body.Name); err != nil {
		return nil, err
	}
	id, token, err := s.Auth.NewAPIToken(ctx, who(ctx).User.ID, nil, in.Body.Name, in.Body.ReadOnly, time.Duration(in.Body.Days)*24*time.Hour)
	return apigen.CreateToken200JSONResponse{ID: id, Token: token}, err
}

func (s *Server) DeleteToken(ctx context.Context, in apigen.DeleteTokenRequestObject) (apigen.DeleteTokenResponseObject, error) {
	return apigen.DeleteToken204Response{}, found(s.Store.DeleteToken(ctx, db.DeleteTokenParams{ID: in.ID, UserID: who(ctx).User.ID}))
}

// qrSVG draws the code as one path, without styles, so the strict CSP allows it.
func qrSVG(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const quiet = 4
	var b strings.Builder
	size := itoa(code.Size + 2*quiet)
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ` + size + ` ` + size + `" shape-rendering="crispEdges"><path fill="#fff" d="M0 0h` + size + `v` + size + `H0z"/><path fill="#000" d="`)
	for y := range code.Size {
		for x := range code.Size {
			if code.Black(x, y) {
				b.WriteString("M" + itoa(x+quiet) + " " + itoa(y+quiet) + "h1v1h-1z")
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}
