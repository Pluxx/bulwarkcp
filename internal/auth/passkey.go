package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"bulwarkcp/internal/store/db"
)

// Passkeys runs the WebAuthn ceremonies. Open challenges live in memory: they last minutes and one process serves them.
type Passkeys struct {
	*Service
	mu         sync.Mutex
	challenges map[string]challenge
}

type challenge struct {
	data    webauthn.SessionData
	expires time.Time
	owner   string // "" before sign-in; everybody else has one open challenge
}

const maxChallenges = 2000

type passkeyUser struct {
	db.User
	keys []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte                         { return []byte(strconv.FormatInt(u.ID, 10)) }
func (u passkeyUser) WebAuthnName() string                       { return u.Email }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.Name }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.keys }

func (p *Passkeys) relyingParty(host, origin string) (*webauthn.WebAuthn, error) {
	return webauthn.New(&webauthn.Config{RPID: host, RPDisplayName: "BulwarkCP", RPOrigins: []string{origin}})
}

func (p *Passkeys) user(ctx context.Context, user db.User) (passkeyUser, error) {
	rows, err := p.Store.ListPasskeys(ctx, user.ID)
	if err != nil {
		return passkeyUser{}, err
	}
	u := passkeyUser{User: user}
	for _, r := range rows {
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(r.Credential), &c); err != nil {
			return u, err
		}
		u.keys = append(u.keys, c)
	}
	return u, nil
}

// keep stores a challenge under its own value; the browser sends that back inside the signed client data.
func (p *Passkeys) keep(purpose, owner string, data *webauthn.SessionData) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	anonymous := 0
	for k, c := range p.challenges {
		switch {
		case now.After(c.expires), owner != "" && c.owner == owner:
			delete(p.challenges, k)
		case c.owner == "":
			anonymous++
		}
	}
	if owner == "" && anonymous >= maxChallenges {
		return Message("too many sign-ins at once; try again in a few minutes")
	}
	if p.challenges == nil {
		p.challenges = map[string]challenge{}
	}
	p.challenges[purpose+data.Challenge] = challenge{*data, now.Add(5 * time.Minute), owner}
	return nil
}

func (p *Passkeys) take(purpose, value string) (webauthn.SessionData, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.challenges[purpose+value]
	delete(p.challenges, purpose+value)
	if !ok || p.now().After(c.expires) {
		return webauthn.SessionData{}, Message("this took too long; try again")
	}
	return c.data, nil
}

func (p *Passkeys) BeginRegistration(ctx context.Context, user db.User, host, origin string) (any, error) {
	rp, err := p.relyingParty(host, origin)
	if err != nil {
		return nil, err
	}
	u, err := p.user(ctx, user)
	if err != nil {
		return nil, err
	}
	options, data, err := rp.BeginRegistration(u,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired,
		}),
		webauthn.WithExclusions(webauthn.Credentials(u.keys).CredentialDescriptors()))
	if err != nil {
		return nil, err
	}
	id := strconv.FormatInt(user.ID, 10)
	return options, p.keep("register:"+id+":", "register:"+id, data)
}

func (p *Passkeys) FinishRegistration(ctx context.Context, user db.User, host, origin, name string, response []byte) (db.Passkey, error) {
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return db.Passkey{}, Message("the passkey response could not be read")
	}
	data, err := p.take("register:"+strconv.FormatInt(user.ID, 10)+":", parsed.Response.CollectedClientData.Challenge)
	if err != nil {
		return db.Passkey{}, err
	}
	rp, err := p.relyingParty(host, origin)
	if err != nil {
		return db.Passkey{}, err
	}
	u, err := p.user(ctx, user)
	if err != nil {
		return db.Passkey{}, err
	}
	key, err := rp.CreateCredential(u, data, parsed)
	if err != nil {
		return db.Passkey{}, Message("the passkey was not accepted")
	}
	raw, err := json.Marshal(key)
	if err != nil {
		return db.Passkey{}, err
	}
	if name == "" {
		name = "Passkey"
	}
	return p.Store.CreatePasskey(ctx, db.CreatePasskeyParams{UserID: user.ID, CredentialID: key.ID, Credential: string(raw), Name: clip(name, 60), CreatedAt: p.now().Unix()})
}

func passkeyPurpose(session *db.Session) (purpose, owner string) {
	if session == nil {
		return "login:", ""
	}
	owner = "confirm:" + strconv.FormatInt(session.ID, 10)
	return owner + ":", owner
}

// BeginLogin offers any passkey stored on the device, so no address is asked for or revealed. session is set when
// someone signed in confirms their identity.
func (p *Passkeys) BeginLogin(session *db.Session, host, origin string) (any, error) {
	rp, err := p.relyingParty(host, origin)
	if err != nil {
		return nil, err
	}
	options, data, err := rp.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, err
	}
	purpose, owner := passkeyPurpose(session)
	return options, p.keep(purpose, owner, data)
}

// FinishLogin returns the owner of the passkey.
func (p *Passkeys) FinishLogin(ctx context.Context, session *db.Session, host, origin string, response []byte) (db.User, error) {
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return db.User{}, Message("the passkey response could not be read")
	}
	purpose, _ := passkeyPurpose(session)
	data, err := p.take(purpose, parsed.Response.CollectedClientData.Challenge)
	if err != nil {
		return db.User{}, err
	}
	rp, err := p.relyingParty(host, origin)
	if err != nil {
		return db.User{}, err
	}
	var found passkeyUser
	key, err := rp.ValidateDiscoverableLogin(func(_, handle []byte) (webauthn.User, error) {
		id, err := strconv.ParseInt(string(handle), 10, 64)
		if err != nil {
			return nil, err
		}
		user, err := p.Store.GetUser(ctx, id)
		if err != nil {
			return nil, err
		}
		found, err = p.user(ctx, user)
		return found, err
	}, data, parsed)
	if err != nil || found.Disabled != 0 || !key.Flags.UserVerified {
		return db.User{}, ErrInvalid
	}
	if key.Authenticator.CloneWarning {
		return db.User{}, Message("this passkey seems to have been copied; remove it and add a new one")
	}
	raw, err := json.Marshal(key)
	if err != nil {
		return db.User{}, err
	}
	return found.User, p.Store.UpdatePasskey(ctx, db.UpdatePasskeyParams{Credential: string(raw), LastUsedAt: p.now().Unix(), CredentialID: key.ID})
}

const (
	cookiePlain  = "bcp_session"
	cookieSecure = "__Host-bcp_session"
)

// CookieName depends on the scheme: the __Host- prefix needs HTTPS.
func CookieName(https bool) string {
	if https {
		return cookieSecure
	}
	return cookiePlain
}

func Cookie(token string, https bool) *http.Cookie {
	//nolint:gosec // Secure follows the scheme: plain HTTP is only offered on the loopback address
	c := &http.Cookie{Name: CookieName(https), Value: token, Path: "/", HttpOnly: true, Secure: https, SameSite: http.SameSiteStrictMode, MaxAge: int(maxSessionAge.Seconds())}
	if token == "" {
		c.MaxAge = -1
	}
	return c
}
