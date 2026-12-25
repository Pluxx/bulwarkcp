package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"maps"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"bulwarkcp/internal/store/db"
)

// Passkeys runs the WebAuthn ceremonies. The open challenge of somebody signed in lives in memory: it lasts minutes and one process serves
// it. Strangers get theirs signed instead, so nothing is kept for them and no number of them can keep others from signing in.
type Passkeys struct {
	*Service
	mu         sync.Mutex
	challenges map[string]challenge
	key        []byte               // for the challenges of strangers; new with every start
	spent      map[string]time.Time // those that signed somebody in, until they expire
}

type challenge struct {
	data    webauthn.SessionData
	expires time.Time
	owner   string // everybody has one open challenge
}

const challengeTime = 5 * time.Minute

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
func (p *Passkeys) keep(purpose, owner string, data *webauthn.SessionData) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for k, c := range p.challenges {
		if now.After(c.expires) || c.owner == owner {
			delete(p.challenges, k)
		}
	}
	if p.challenges == nil {
		p.challenges = map[string]challenge{}
	}
	p.challenges[purpose+data.Challenge] = challenge{*data, now.Add(challengeTime), owner}
}

const (
	challengeRandom = 16
	challengeBody   = challengeRandom + 8 // and when it expires
)

func (p *Passkeys) signature(body []byte, host string) []byte {
	p.mu.Lock()
	if p.key == nil {
		p.key = make([]byte, sha256.Size)
		_, _ = rand.Read(p.key)
	}
	mac := hmac.New(sha256.New, p.key)
	p.mu.Unlock()
	mac.Write([]byte("sign-in with a passkey\x00"))
	mac.Write(body)
	mac.Write([]byte(host))
	return mac.Sum(nil)
}

func (p *Passkeys) signedChallenge(host string) []byte {
	body := make([]byte, challengeRandom, challengeBody+sha256.Size)
	_, _ = rand.Read(body)
	body = binary.BigEndian.AppendUint64(body, uint64(p.now().Add(challengeTime).Unix())) //nolint:gosec // after 1970
	return append(body, p.signature(body, host)...)
}

var errChallenge error = Message("this took too long; try again")

func (p *Passkeys) checkSigned(value, host string) error {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(raw) != challengeBody+sha256.Size || !hmac.Equal(raw[challengeBody:], p.signature(raw[:challengeBody], host)) {
		return errChallenge
	}
	if p.now().After(challengeEnd(raw)) {
		return errChallenge
	}
	return nil
}

func challengeEnd(raw []byte) time.Time {
	return time.Unix(int64(binary.BigEndian.Uint64(raw[challengeRandom:challengeBody])), 0) //nolint:gosec // signed by signedChallenge
}

// spend makes a signed challenge work once. Only a valid passkey gets here, so strangers can't fill the list.
func (p *Passkeys) spend(value string) error {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return errChallenge
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	maps.DeleteFunc(p.spent, func(_ string, end time.Time) bool { return now.After(end) })
	if _, again := p.spent[string(raw)]; again {
		return errChallenge
	}
	if p.spent == nil {
		p.spent = map[string]time.Time{}
	}
	p.spent[string(raw)] = challengeEnd(raw)
	return nil
}

func (p *Passkeys) take(purpose, value string) (webauthn.SessionData, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.challenges[purpose+value]
	delete(p.challenges, purpose+value)
	if !ok || p.now().After(c.expires) {
		return webauthn.SessionData{}, errChallenge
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
	p.keep("register:"+id+":", "register:"+id, data)
	return options, nil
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

func confirmOwner(session *db.Session) string { return "confirm:" + strconv.FormatInt(session.ID, 10) }

// BeginLogin offers any passkey stored on the device, so no address is asked for or revealed. session is set when
// someone signed in confirms their identity.
func (p *Passkeys) BeginLogin(session *db.Session, host, origin string) (any, error) {
	rp, err := p.relyingParty(host, origin)
	if err != nil {
		return nil, err
	}
	want := []webauthn.LoginOption{webauthn.WithUserVerification(protocol.VerificationRequired)}
	if session == nil {
		want = append(want, webauthn.WithChallenge(p.signedChallenge(host)))
	}
	options, data, err := rp.BeginDiscoverableLogin(want...)
	if err != nil {
		return nil, err
	}
	if session != nil {
		owner := confirmOwner(session)
		p.keep(owner+":", owner, data)
	}
	return options, nil
}

// begun returns what BeginLogin asked for.
func (p *Passkeys) begun(session *db.Session, host, value string) (webauthn.SessionData, error) {
	if session != nil {
		return p.take(confirmOwner(session)+":", value)
	}
	return webauthn.SessionData{Challenge: value, RelyingPartyID: host, UserVerification: protocol.VerificationRequired}, p.checkSigned(value, host)
}

// FinishLogin returns the owner of the passkey.
func (p *Passkeys) FinishLogin(ctx context.Context, session *db.Session, host, origin string, response []byte) (db.User, error) {
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return db.User{}, Message("the passkey response could not be read")
	}
	data, err := p.begun(session, host, parsed.Response.CollectedClientData.Challenge)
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
	if err == nil && session == nil {
		if err := p.spend(data.Challenge); err != nil {
			return db.User{}, err
		}
	}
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
