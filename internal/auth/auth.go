package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	StateSecondFactor = "second_factor" // password accepted, code or passkey still missing
	StateEnroll       = "enroll"        // signed in, must set up a second factor first
	StateFull         = "full"

	// Both, or a pause of some days would sign people out earlier. What is dangerous still asks again after reauthWindow.
	idleTimeout    = 30 * 24 * time.Hour
	maxSessionAge  = 30 * 24 * time.Hour
	pendingTimeout = 10 * time.Minute
	reauthWindow   = 10 * time.Minute
	inviteLifetime = 48 * time.Hour
)

var (
	ErrInvalid error = Message("the sign-in details are not correct")
	ErrLocked        = errors.New("too many failed attempts; wait a few minutes or use a passkey")
	ErrEnded   error = Message("too many failed attempts; sign in again")
	ErrLink    error = Message("this link is not valid or has expired")
	// ErrCodesLocked can last a day.
	ErrCodesLocked = errors.New("too many wrong codes; try later or use a passkey")
	// ErrGuessing comes with ErrInvalid when the person should hear of the wrong codes.
	ErrGuessing = errors.New("many wrong codes after the right password")
)

// Message is an error whose text is meant for the person signing in. All others stay in the log.
type Message string

func (m Message) Error() string { return string(m) }

type Service struct {
	Store *store.Store
	Box   *secrets.Box
	Now   func() time.Time

	local, devices, localCodes, deviceCodes attempts // see ownCount
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Client describes where a request came from.
type Client struct {
	IP, UserAgent string
	Local         bool   // through the loopback listener
	Device        string // value of the device cookie
}

func clip(v string, n int) string {
	if len(v) > n {
		return strings.ToValidUTF8(v[:n], "")
	}
	return v
}

// Invite creates a one-time link token for a new account.
func (s *Service) Invite(ctx context.Context, email string, role Role, sites []int64, limits *db.Customer) (string, time.Time, error) {
	return s.inviteIn(ctx, s.Store.Queries, email, role, sites, limits)
}

// OwnerLink creates the link for a new owner whose address nobody knows yet. It replaces earlier ones: whoever finds one in the
// scrollback of a terminal could take over the server.
func (s *Service) OwnerLink(ctx context.Context) (token string, expires time.Time, err error) {
	err = s.Store.Tx(ctx, func(q *db.Queries) (err error) {
		if err := q.DeleteOwnerLinks(ctx); err != nil {
			return fmt.Errorf("revoke earlier links: %w", err)
		}
		token, expires, err = s.inviteIn(ctx, q, "", RoleOwner, nil, nil)
		return err
	})
	return token, expires, err
}

func (s *Service) inviteIn(ctx context.Context, q *db.Queries, email string, role Role, sites []int64, limits *db.Customer) (string, time.Time, error) {
	token, expires := secrets.Token(), s.now().Add(inviteLifetime)
	if sites == nil {
		sites = []int64{}
	}
	ids, err := json.Marshal(sites)
	if err != nil {
		return "", expires, err
	}
	customer := ""
	if role == RoleCustomer {
		if limits == nil {
			return "", expires, errors.New("a customer needs limits")
		}
		raw, err := json.Marshal(limits)
		if err != nil {
			return "", expires, err
		}
		role, customer = RoleViewer, string(raw)
	}
	return token, expires, q.CreateInvite(ctx, db.CreateInviteParams{
		TokenHash: hashToken(token), Email: strings.TrimSpace(email), Role: string(role), SiteIds: string(ids), Customer: customer, ExpiresAt: expires.Unix(),
	})
}

// Accept creates the account of an invitation. An invitation with an address is only valid for that address.
func (s *Service) Accept(ctx context.Context, token, name, email, password string) (db.User, error) {
	email = strings.TrimSpace(email)
	if at := strings.LastIndexByte(email, '@'); at < 1 || at == len(email)-1 || strings.ContainsAny(email, " <>\"") || strings.ContainsFunc(email, unicode.IsControl) {
		return db.User{}, Message("enter a valid email address")
	}
	if strings.TrimSpace(name) == "" || strings.ContainsFunc(name, unicode.IsControl) {
		return db.User{}, Message("enter a name")
	}
	if _, err := s.Store.GetInvite(ctx, db.GetInviteParams{TokenHash: hashToken(token), ExpiresAt: s.now().Unix()}); err != nil {
		return db.User{}, ErrLink
	}
	hash, err := HashPassword(password)
	if err != nil {
		return db.User{}, err
	}
	var user db.User
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		inv, err := q.GetInvite(ctx, db.GetInviteParams{TokenHash: hashToken(token), ExpiresAt: s.now().Unix()})
		if err != nil || (inv.Email != "" && !strings.EqualFold(inv.Email, email)) {
			return ErrLink
		}
		if _, err := q.DeleteInvite(ctx, inv.TokenHash); err != nil {
			return err
		}
		user, err = q.CreateUser(ctx, db.CreateUserParams{Email: email, Name: strings.TrimSpace(name), Role: inv.Role, PasswordHash: hash, CreatedAt: s.now().Unix()})
		if store.IsUnique(err) {
			return Message("an account with this address exists already")
		}
		if err != nil {
			return err
		}
		if inv.Customer != "" {
			var limits db.Customer
			if err := json.Unmarshal([]byte(inv.Customer), &limits); err != nil {
				return err
			}
			limits.UserID = user.ID
			if err := q.SetCustomer(ctx, CustomerLimits(limits)); err != nil {
				return err
			}
		}
		var sites []int64
		if err := json.Unmarshal([]byte(inv.SiteIds), &sites); err != nil {
			return err
		}
		for _, id := range sites {
			if err := q.AddGrant(ctx, db.AddGrantParams{UserID: user.ID, SiteID: id}); err != nil {
				return err
			}
		}
		return nil
	})
	return user, err
}

// Password checks an address and password. It takes the same time for unknown addresses.
func (s *Service) Password(ctx context.Context, email, password string, c Client) (db.User, error) {
	user, err := s.Store.GetUserByEmail(ctx, strings.TrimSpace(email))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return db.User{}, err
	}
	exists, hash := err == nil, dummyHash
	if exists {
		hash = user.PasswordHash
	}
	takeBack, err := s.countPassword(ctx, user, email, c)
	if err != nil {
		return db.User{}, err
	}
	if !CheckPassword(hash, password) || !exists || user.Disabled != 0 {
		return db.User{}, ErrInvalid
	}
	return user, takeBack()
}

// ConfirmSession checks a password, or a code for accounts with an authenticator, of someone already signed in.
// Failures count for the session only: strangers must not be able to lock people out of the panel they have open.
func (s *Service) ConfirmSession(ctx context.Context, p *Principal, password, code string) error {
	n, err := s.Store.CountSessionAttempt(ctx, p.Session.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrEnded
	}
	if err != nil {
		return err
	}
	if n > freeAttempts {
		if _, err := s.Store.DeleteSession(ctx, db.DeleteSessionParams{ID: p.Session.ID, UserID: p.User.ID}); err != nil {
			return err
		}
		return ErrEnded
	}
	if code != "" {
		err = s.checkTOTP(ctx, p.User, code)
	} else if !CheckPassword(p.User.PasswordHash, password) {
		err = ErrInvalid
	}
	if err != nil {
		return err
	}
	return s.Store.ResetSessionAttempts(ctx, p.Session.ID)
}

// StateAfterPassword decides what is still missing.
func (s *Service) StateAfterPassword(ctx context.Context, user db.User) (string, error) {
	keys, err := s.Store.CountPasskeys(ctx, user.ID)
	if err != nil {
		return "", err
	}
	if keys > 0 || user.TotpEnabled != 0 {
		return StateSecondFactor, nil
	}
	optional, err := s.Store.Setting(ctx, "second_factor_optional")
	if err != nil {
		return "", err
	}
	if optional == "1" {
		return StateFull, nil
	}
	return StateEnroll, nil
}

// StartSession returns the cookie value. Every change of state gets a new session, never an upgraded one.
func (s *Service) StartSession(ctx context.Context, user db.User, state string, c Client, replaces *db.Session) (string, db.Session, error) {
	now := s.now().Unix()
	token := secrets.Token()
	var reauth int64
	if state == StateFull {
		reauth = now
		if err := s.succeeded(ctx, user, c); err != nil {
			return "", db.Session{}, err
		}
	}
	var session db.Session
	err := s.Store.Tx(ctx, func(q *db.Queries) (err error) {
		if replaces != nil {
			n, err := q.DeleteSession(ctx, db.DeleteSessionParams{ID: replaces.ID, UserID: replaces.UserID})
			if err != nil {
				return err
			}
			if n == 0 && replaces.State != StateFull { // ended by a new password or a reset in the meantime
				return ErrEnded
			}
		}
		if now, err := q.GetUser(ctx, user.ID); err != nil {
			return err
		} else if now.Disabled != 0 {
			return ErrEnded
		}
		session, err = q.CreateSession(ctx, db.CreateSessionParams{
			TokenHash: hashToken(token), UserID: user.ID, State: state, Csrf: secrets.Token(), CreatedAt: now, SeenAt: now, ReauthAt: reauth,
			Ip: clip(c.IP, 64), UserAgent: clip(c.UserAgent, 300),
		})
		return err
	})
	return token, session, err
}

// Session returns the principal behind a cookie, or nil.
func (s *Service) Session(ctx context.Context, token, ip string) (*Principal, error) {
	if token == "" {
		return nil, nil
	}
	row, err := s.Store.GetSession(ctx, hashToken(token))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if row.User.Disabled != 0 || s.expired(row.Session) {
		_, err := s.Store.DeleteSession(ctx, db.DeleteSessionParams{ID: row.Session.ID, UserID: row.User.ID})
		return nil, err
	}
	if now := s.now(); now.Sub(time.Unix(row.Session.SeenAt, 0)) > time.Minute {
		if err := s.Store.TouchSession(ctx, db.TouchSessionParams{SeenAt: now.Unix(), Ip: clip(ip, 64), ID: row.Session.ID}); err != nil {
			return nil, err
		}
	}
	p := &Principal{User: row.User, Session: &row.Session}
	return p, s.loadSites(ctx, p)
}

func (s *Service) expired(session db.Session) bool {
	limit := maxSessionAge
	if session.State != StateFull {
		limit = pendingTimeout
	}
	now := s.now()
	return now.Sub(time.Unix(session.CreatedAt, 0)) > limit || now.Sub(time.Unix(session.SeenAt, 0)) > idleTimeout
}

// Refresh loads a principal again for work that outlives a request, or returns nil when its session or token has ended.
func (s *Service) Refresh(ctx context.Context, p *Principal) (*Principal, error) {
	var fresh *Principal
	switch {
	case p.Session != nil:
		row, err := s.Store.GetSessionByID(ctx, p.Session.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		// The database gives the ID of a deleted session to a later one, which may be of somebody else.
		if s.expired(row.Session) || row.Session.State != StateFull || !bytes.Equal(row.Session.TokenHash, p.Session.TokenHash) {
			return nil, nil
		}
		fresh = &Principal{User: row.User, Session: &row.Session}
	case p.Token != nil:
		row, err := s.Store.GetTokenByID(ctx, db.GetTokenByIDParams{ID: p.Token.ID, ExpiresAt: s.now().Unix()})
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(row.ApiToken.TokenHash, p.Token.TokenHash) {
			return nil, nil
		}
		fresh = &Principal{User: row.User, Token: &row.ApiToken}
	default:
		return nil, nil
	}
	if fresh.User.Disabled != 0 {
		return nil, nil
	}
	return fresh, s.loadSites(ctx, fresh)
}

// CleanUp removes sessions that ended on their own and old failed sign-ins.
func (s *Service) CleanUp(ctx context.Context) error {
	now := s.now()
	if err := s.Store.DeleteOldLoginAttempts(ctx, now.Add(-attemptsKept).Unix()); err != nil {
		return err
	}
	return s.Store.DeleteOldSessions(ctx, db.DeleteOldSessionsParams{SeenAt: now.Add(-idleTimeout).Unix(), CreatedAt: now.Add(-maxSessionAge).Unix()})
}

// Bearer returns the principal behind an API token, or nil.
func (s *Service) Bearer(ctx context.Context, token string) (*Principal, error) {
	row, err := s.Store.GetToken(ctx, db.GetTokenParams{TokenHash: hashToken(token), ExpiresAt: s.now().Unix()})
	if errors.Is(err, sql.ErrNoRows) || (err == nil && row.User.Disabled != 0) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if s.now().Unix()-row.ApiToken.LastUsedAt > 60 {
		if err := s.Store.TouchToken(ctx, db.TouchTokenParams{LastUsedAt: s.now().Unix(), ID: row.ApiToken.ID}); err != nil {
			return nil, err
		}
	}
	p := &Principal{User: row.User, Token: &row.ApiToken}
	return p, s.loadSites(ctx, p)
}

func (s *Service) loadSites(ctx context.Context, p *Principal) error {
	customer, err := s.Store.GetCustomer(ctx, p.User.ID)
	switch {
	case err == nil:
		p.Customer = &customer
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	if p.AllSites() {
		return nil
	}
	ids, err := s.Store.ListGrants(ctx, p.User.ID)
	p.sites = make(map[int64]bool, len(ids))
	for _, id := range ids {
		p.sites[id] = true
	}
	return err
}

// PrincipalFor loads a user for work done on their behalf, such as the assistant's tools.
func (s *Service) PrincipalFor(ctx context.Context, userID int64) (*Principal, error) {
	user, err := s.Store.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user.Disabled != 0 {
		return nil, errors.New("the account is disabled")
	}
	p := &Principal{User: user}
	return p, s.loadSites(ctx, p)
}

// RecentlyConfirmed reports whether the identity was confirmed within the last minutes.
func (s *Service) RecentlyConfirmed(session *db.Session) bool {
	return session != nil && s.now().Sub(time.Unix(session.ReauthAt, 0)) < reauthWindow
}

func (s *Service) ReauthUntil(session *db.Session) int64 {
	return session.ReauthAt + int64(reauthWindow.Seconds())
}

func (s *Service) Confirm(ctx context.Context, session *db.Session) error {
	session.ReauthAt = s.now().Unix()
	return s.Store.SetSessionReauth(ctx, db.SetSessionReauthParams{ReauthAt: session.ReauthAt, ID: session.ID})
}

func totpLabel(userID int64) string { return fmt.Sprintf("totp:%d", userID) }

// BeginTOTP stores a new, not yet active secret. An active one stays until it is removed.
func (s *Service) BeginTOTP(ctx context.Context, user db.User, issuer string) (secret, uri string, err error) {
	raw := newTOTPSecret()
	n, err := s.Store.SetTotp(ctx, db.SetTotpParams{TotpEnc: s.Box.Seal(totpLabel(user.ID), raw), ID: user.ID})
	if err != nil {
		return "", "", err
	}
	if n == 0 {
		return "", "", Message("remove the current authenticator first")
	}
	return totpEncoding.EncodeToString(raw), totpURI(raw, user.Email, issuer), nil
}

// ConfirmTOTP activates the stored secret with a first valid code.
func (s *Service) ConfirmTOTP(ctx context.Context, user db.User, code string) error {
	if user.TotpEnabled != 0 || len(user.TotpEnc) == 0 {
		return Message("start the setup again")
	}
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := s.useTOTPCode(ctx, q, user, code); err != nil {
			return err
		}
		n, err := q.EnableTotp(ctx, db.EnableTotpParams{ID: user.ID, TotpEnc: user.TotpEnc}) // keeps the used step, so this code is spent
		if err == nil && n == 0 {
			err = Message("start the setup again")
		}
		return err
	})
}

// TOTP checks a code for sign-in. Each code works once. StartSession clears the count.
func (s *Service) TOTP(ctx context.Context, user db.User, code string, c Client) error {
	return s.checkCode(ctx, user, c, func() error { return s.checkTOTP(ctx, user, code) })
}

// checkTOTP takes codes of a confirmed authenticator only: a setup that was begun and left proves nothing.
func (s *Service) checkTOTP(ctx context.Context, user db.User, code string) error {
	if user.TotpEnabled == 0 || len(user.TotpEnc) == 0 {
		return ErrInvalid
	}
	return s.useTOTPCode(ctx, s.Store.Queries, user, code)
}

func (s *Service) useTOTPCode(ctx context.Context, q *db.Queries, user db.User, code string) error {
	secret, err := s.Box.Open(totpLabel(user.ID), user.TotpEnc)
	if err != nil {
		return err
	}
	step, ok := matchTOTP(secret, strings.ReplaceAll(strings.TrimSpace(code), " ", ""), s.now())
	if !ok {
		return ErrInvalid
	}
	n, err := q.UseTotpStep(ctx, db.UseTotpStepParams{Step: step, ID: user.ID})
	if err == nil && n == 0 {
		err = ErrInvalid // used before
	}
	return err
}

// NewRecoveryCodes replaces all codes and returns them once.
func (s *Service) NewRecoveryCodes(ctx context.Context, userID int64) ([]string, error) {
	codes := make([]string, 10)
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteRecoveryCodes(ctx, userID); err != nil {
			return err
		}
		for i := range codes {
			raw := make([]byte, 10)
			_, _ = rand.Read(raw)
			c := strings.ToLower(base32.StdEncoding.EncodeToString(raw))
			codes[i] = c[:4] + "-" + c[4:8] + "-" + c[8:12] + "-" + c[12:]
			if err := q.AddRecoveryCode(ctx, db.AddRecoveryCodeParams{UserID: userID, Hash: hashToken(c)}); err != nil {
				return err
			}
		}
		return nil
	})
	return codes, err
}

// Recovery uses up one recovery code. They carry 80 random bits, so a plain hash is enough.
func (s *Service) Recovery(ctx context.Context, user db.User, code string, c Client) error {
	return s.checkCode(ctx, user, c, func() error {
		clean := strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(code))
		n, err := s.Store.UseRecoveryCode(ctx, db.UseRecoveryCodeParams{UserID: user.ID, Hash: hashToken(clean)})
		if err == nil && n == 0 {
			err = ErrInvalid
		}
		return err
	})
}

// NewAPIToken returns the token once. agentID marks tokens that work only on the MCP endpoint.
func (s *Service) NewAPIToken(ctx context.Context, userID int64, agentID *int64, name string, readOnly bool, lifetime time.Duration) (int64, string, error) {
	return s.NewAPITokenIn(ctx, s.Store.Queries, userID, agentID, name, readOnly, lifetime)
}

// NewAPITokenIn is NewAPIToken as a part of a transaction.
func (s *Service) NewAPITokenIn(ctx context.Context, q *db.Queries, userID int64, agentID *int64, name string, readOnly bool, lifetime time.Duration) (int64, string, error) {
	token := "bcp_" + secrets.Token()
	ro := int64(0)
	if readOnly {
		ro = 1
	}
	id, err := q.CreateToken(ctx, db.CreateTokenParams{
		UserID: userID, AgentID: agentID, Name: name, TokenHash: hashToken(token), ReadOnly: ro, ExpiresAt: s.now().Add(lifetime).Unix(), CreatedAt: s.now().Unix(),
	})
	return id, token, err
}
