package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	qr "rsc.io/qr"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/languages"
	"bulwarkcp/internal/store/db"
)

func (s *Server) sessionInfo(ctx context.Context) (apigen.SessionInfo, error) {
	info := apigen.SessionInfo{State: "anonymous", Features: &[]apigen.FeatureName{}, Languages: ptr(languages.Enabled(ctx, s.Store)), PasskeySupported: ptr(from(ctx).host != "127.0.0.1" && from(ctx).host != "::1")}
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
		info.ReauthUntil = ptr(s.Auth.ReauthUntil(p.Session))
		if s.asksNoConfirmation(ctx) {
			info.ReauthUntil = ptr(time.Now().AddDate(1, 0, 0).Unix())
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
	info.User = &user
	if p.Customer == nil {
		info.Version = s.Version
	}
	for _, f := range features.List(ctx, s.Store) {
		*info.Features = append(*info.Features, apigen.FeatureName(f))
	}
	name, err := s.Store.Setting(ctx, "hostname")
	info.Hostname = &name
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

// signIn starts a session, sets the cookie and returns the new state.
func (s *Server) signIn(ctx context.Context, user db.User, state string) (apigen.SessionInfo, error) {
	req := from(ctx)
	var old *db.Session
	if req.who != nil {
		old = req.who.Session
	}
	token, session, err := s.Auth.StartSession(ctx, user, state, req.client, old)
	if err != nil {
		return apigen.SessionInfo{}, err
	}
	http.SetCookie(req.w, auth.Cookie(token, req.https))
	if state == auth.StateFull {
		if err := s.rememberBrowser(ctx, user); err != nil {
			return apigen.SessionInfo{}, err
		}
	}
	if req.who, err = s.Auth.PrincipalFor(ctx, user.ID); err != nil {
		return apigen.SessionInfo{}, err
	}
	req.who.Session = &session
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

func signInError(err error) error {
	switch {
	case errors.Is(err, auth.ErrInvalid):
		return problem(http.StatusUnauthorized, "invalid_login", "The sign-in details are not correct.")
	case errors.Is(err, auth.ErrLocked):
		return problem(http.StatusTooManyRequests, "locked", "Too many failed attempts. Wait a few minutes, use a passkey, or a browser you have signed in with before.")
	case errors.Is(err, auth.ErrEnded):
		return problem(http.StatusUnauthorized, "signed_out", "Too many failed attempts. Sign in again.")
	}
	return err
}

// explain passes on what is written for people. Anything else, such as a database error, only reaches the log.
func explain(err error, status int, code string) error {
	var m auth.Message
	if errors.As(err, &m) {
		return problem(status, code, "%s", sentence(m))
	}
	return err
}

const (
	loginsPerSource   = 20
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

// limitLogins counts accounts and listeners apart from the sources, whose number strangers choose.
func (s *Server) limitLogins(ctx context.Context) error {
	req := from(ctx)
	var ok bool
	switch {
	case req.who != nil && req.who.Session != nil && req.who.Session.State == auth.StateFull:
		// People already signed in have their own count, so a flood of strangers can't keep them out.
		ok = s.logins.allow("user:"+strconv.FormatInt(req.who.User.ID, 10), loginsPerSource)
	case !req.proxied:
		ok = s.logins.allow("all:loopback", loginsPerListener)
	default:
		ok = s.sources.allow(req.source(), loginsPerSource) && s.logins.allow("all:proxy", loginsPerListener)
	}
	if !ok {
		return problem(http.StatusTooManyRequests, "locked", "Too many attempts. Wait a minute.")
	}
	return nil
}

func (s *Server) GetSession(ctx context.Context, _ apigen.GetSessionRequestObject) (apigen.GetSessionResponseObject, error) {
	info, err := s.sessionInfo(ctx)
	return apigen.GetSession200JSONResponse(info), err
}

func (s *Server) Setup(ctx context.Context, in apigen.SetupRequestObject) (apigen.SetupResponseObject, error) {
	if err := s.limitLogins(ctx); err != nil {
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
		return nil, signInError(err)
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
		return nil, signInError(err)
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
		return nil, signInError(err)
	}
	info, err := s.signIn(ctx, user, auth.StateFull)
	return apigen.LoginRecovery200JSONResponse(info), err
}

func webauthnOptions(v any, err error) (apigen.WebAuthnOptions, error) {
	if err != nil {
		return apigen.WebAuthnOptions{}, explain(err, http.StatusBadRequest, "passkey")
	}
	return apigen.WebAuthnOptions{Options: fromJSON[map[string]any](toJSON(v))}, nil
}

func (s *Server) LoginPasskeyBegin(ctx context.Context, _ apigen.LoginPasskeyBeginRequestObject) (apigen.LoginPasskeyBeginResponseObject, error) {
	if err := s.limitLogins(ctx); err != nil {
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
	if err := s.limitLogins(ctx); err != nil {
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
		return nil, problem(http.StatusForbidden, "browser_only", "This action needs a person signed in to the panel.")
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
	if err := s.limitLogins(ctx); err != nil {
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
			if err := q.DeleteTokensOfUser(ctx, db.DeleteTokensOfUserParams{UserID: p.User.ID}); err != nil {
				return err
			}
		}
		// Whoever knew the old password is signed out.
		return q.DeleteSessionsOfUser(ctx, db.DeleteSessionsOfUserParams{UserID: p.User.ID, ID: p.Session.ID})
	})
	if err != nil {
		return nil, err
	}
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
	return apigen.TotpDisable204Response{}, s.Store.Tx(ctx, func(q *db.Queries) error {
		// The recovery codes came with the app and end with it.
		if err := cmp.Or(q.DeleteRecoveryCodes(ctx, id), q.SetTotp(ctx, db.SetTotpParams{ID: id})); err != nil {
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
	out, err := webauthnOptions(s.Auth.BeginRegistration(ctx, p.User, from(ctx).host, from(ctx).origin))
	return apigen.PasskeyBegin200JSONResponse(out), err
}

func (s *Server) PasskeyFinish(ctx context.Context, in apigen.PasskeyFinishRequestObject) (apigen.PasskeyFinishResponseObject, error) {
	p, err := s.mayEnroll(ctx)
	if err != nil {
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
		n, err := q.DeletePasskey(ctx, db.DeletePasskeyParams{ID: in.ID, UserID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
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
	n, err := s.Store.DeleteSession(ctx, db.DeleteSessionParams{ID: in.ID, UserID: who(ctx).User.ID})
	if err == nil && n == 0 {
		err = errNotFound
	}
	return apigen.DeleteSession204Response{}, err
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
	n, err := s.Store.DeleteToken(ctx, db.DeleteTokenParams{ID: in.ID, UserID: who(ctx).User.ID})
	if err == nil && n == 0 {
		err = errNotFound
	}
	return apigen.DeleteToken204Response{}, err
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
