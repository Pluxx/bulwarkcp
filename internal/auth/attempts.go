package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

// Anyone who knows an address can use up its attempts, so those must not count against the owner. Three counts are kept:
//   - in the database for everyone else, whatever address they come from: guessing from many machines stays slow;
//   - for each browser the person has signed in with before, known by its device cookie;
//   - for the loopback listener, which only people with access to the server reach (see internal/localguard).
//
// Wrong codes after the right password count apart from wrong passwords. Passkeys have no count: they can't be guessed.

const (
	freeAttempts = 5
	maxLock      = 15 * time.Minute
	manyCodes    = 10 // from here on somebody guesses who knows the password
	maxCodeLock  = 24 * time.Hour
	// maxTunnelLock is shorter: when strangers have locked the rest, the tunnel is the way in for an owner without a passkey.
	maxTunnelLock = 30 * time.Minute

	// Strangers together can add 300 addresses a minute and each account 80 (see limitLogins in the API). Those that aren't locked make
	// room first, the oldest before all others.
	maxAddresses   = 20000
	attemptsKept   = 24 * time.Hour
	attemptsLabel  = "login-attempts"
	maxAttemptKeys = 5000
)

// attempts counts in memory. A restart forgets it, which gives a known browser a few more tries.
type attempts struct {
	mu   sync.Mutex
	seen map[string]attempt
}

type attempt struct {
	count     int
	until, at time.Time
}

func passwordLock(count int) time.Duration {
	if count < freeAttempts {
		return 0
	}
	return min(maxLock, time.Minute<<min(count-freeAttempts, 10))
}

// codeLock is the same as in CountCodeAttempt when longest is maxCodeLock.
func codeLock(longest time.Duration) func(int) time.Duration {
	return func(count int) time.Duration {
		if count < manyCodes {
			return passwordLock(count)
		}
		return min(longest, 30*time.Minute<<min(count-manyCodes, 10))
	}
}

// add counts an attempt, or returns false while the key is locked.
func (a *attempts) add(key string, now time.Time, lock func(count int) time.Duration) (count int, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.seen[key]
	if e.until.After(now) {
		return 0, false
	}
	e.count++
	e.at = now
	e.until = now.Add(lock(e.count))
	if a.seen == nil {
		a.seen = map[string]attempt{}
	}
	if _, known := a.seen[key]; !known && len(a.seen) >= maxAttemptKeys {
		a.forgetOne(now)
	}
	a.seen[key] = e
	return e.count, true
}

// forgetOne makes room with the oldest, but takes a locked one only if all are.
func (a *attempts) forgetOne(now time.Time) {
	var worst attempt
	key, found := "", false
	for k, e := range a.seen {
		locked, worstLocked := e.until.After(now), worst.until.After(now)
		if !found || worstLocked && !locked || worstLocked == locked && e.at.Before(worst.at) {
			key, worst, found = k, e, true
		}
	}
	delete(a.seen, key)
}

// takeBack forgets a correct attempt, unless another one was counted since.
func (a *attempts) takeBack(key string, count int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.seen[key]; e.count == count {
		a.seen[key] = attempt{count: count - 1, at: e.at}
	}
}

func (a *attempts) clear(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.seen, key)
}

const (
	devicePlain    = "bcp_device"
	deviceSecure   = "__Host-bcp_device"
	deviceLabel    = "device"
	deviceLifetime = 180 * 24 * time.Hour
)

// device is what the cookie of a known browser holds. It signs nobody in.
type device struct {
	User    int64  `json:"u"`
	Proof   string `json:"p"` // changes with the password
	ID      string `json:"i"`
	Expires int64  `json:"e"`
}

func DeviceCookieName(https bool) string {
	if https {
		return deviceSecure
	}
	return devicePlain
}

// DeviceCookie marks a browser after a full sign-in.
func (s *Service) DeviceCookie(user db.User, https bool) (*http.Cookie, error) {
	sealed, err := s.Box.SealJSON(deviceLabel, device{User: user.ID, Proof: passwordProof(user), ID: secrets.Token(), Expires: s.now().Add(deviceLifetime).Unix()})
	if err != nil {
		return nil, err
	}
	//nolint:gosec // Secure follows the scheme, as for the session
	return &http.Cookie{Name: DeviceCookieName(https), Value: base64.RawURLEncoding.EncodeToString(sealed), Path: "/", HttpOnly: true, Secure: https, SameSite: http.SameSiteStrictMode, MaxAge: int(deviceLifetime.Seconds())}, nil
}

func passwordProof(user db.User) string {
	sum := sha256.Sum256([]byte(user.PasswordHash))
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// openDevice reads the cookie of a known browser. Whether it still fits its account is up to fits.
func (s *Service) openDevice(c Client) (d device, ok bool) {
	sealed, err := base64.RawURLEncoding.DecodeString(c.Device)
	if err != nil || len(sealed) == 0 {
		return d, false
	}
	err = s.Box.OpenJSON(deviceLabel, sealed, &d)
	return d, err == nil && d.Expires >= s.now().Unix()
}

func (d device) fits(user db.User) bool { return d.User == user.ID && d.Proof == passwordProof(user) }

// KnownDevice returns the browser a request comes from, if somebody with an active account signed in there before.
func (s *Service) KnownDevice(ctx context.Context, c Client) (id string, userID int64, ok bool) {
	d, ok := s.openDevice(c)
	if !ok {
		return "", 0, false
	}
	user, err := s.Store.GetUser(ctx, d.User)
	if err != nil || user.Disabled != 0 || !d.fits(user) {
		return "", 0, false
	}
	return d.ID, user.ID, true
}

// addressKey is the same for all spellings that find one account; see the collation of users.email. The hash is keyed, because the
// addresses people mistype are nobody's business.
func (s *Service) addressKey(email string) ([]byte, error) {
	key, err := s.Box.Derive(attemptsLabel)
	if err != nil {
		return nil, err
	}
	folded := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, strings.TrimSpace(email))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(folded))
	return mac.Sum(nil), nil
}

// ownCounts of passwords and codes are apart: anybody at the loopback listener can fill the first with addresses they make up, while
// codes count only for accounts and their browsers.
type ownCounts struct {
	passwords, codes *attempts
	key              string
}

// ownCount finds the counts of a known browser or of the loopback listener. It is nil for everybody else. user is empty for an address
// without an account.
func (s *Service) ownCount(user db.User, address []byte, c Client) *ownCounts {
	if c.Local {
		return &ownCounts{&s.local, &s.localCodes, string(address)}
	}
	if d, ok := s.openDevice(c); ok && d.fits(user) {
		return &ownCounts{&s.devices, &s.deviceCodes, d.ID}
	}
	return nil
}

// countPassword counts before anything is checked, and the same for addresses with and without an account: neither a lock nor how long
// it is remembered tells which exist.
func (s *Service) countPassword(ctx context.Context, user db.User, email string, c Client) (takeBack func() error, err error) {
	address, err := s.addressKey(email)
	if err != nil {
		return nil, err
	}
	if own := s.ownCount(user, address, c); own != nil {
		n, ok := own.passwords.add(own.key, s.now(), passwordLock)
		if !ok {
			return nil, ErrLocked
		}
		return func() error { own.passwords.takeBack(own.key, n); return nil }, nil
	}
	n, before, err := s.countAddress(ctx, address)
	return func() error {
		return s.Store.TakeBackLoginAttempt(ctx, db.TakeBackLoginAttemptParams{At: before, Key: address, Count: n})
	}, err
}

// countAddress also returns when the attempt before this one was.
func (s *Service) countAddress(ctx context.Context, address []byte) (n, before int64, err error) {
	now := s.now().Unix()
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.AddLoginAddress(ctx, db.AddLoginAddressParams{Key: address, At: now}); err != nil {
			return err
		}
		if before, err = q.LastLoginAttempt(ctx, address); err != nil {
			return err
		}
		n, err = q.CountLoginAttempt(ctx, db.CountLoginAttemptParams{Key: address, Now: now, Free: freeAttempts, Longest: int64(maxLock.Seconds())})
		if errors.Is(err, sql.ErrNoRows) {
			return ErrLocked
		}
		if err != nil || n > 1 {
			return err
		}
		return q.LimitLoginAttempts(ctx, db.LimitLoginAttemptsParams{Now: now, Keep: maxAddresses})
	})
	return n, before, err
}

// checkCode counts a second factor before check looks at it. Without a long lock, somebody who has the password would hit a code in the end.
func (s *Service) checkCode(ctx context.Context, user db.User, c Client, check func() error) error {
	n, err := s.countCode(ctx, user, c)
	if err != nil {
		return err
	}
	if err = check(); n >= manyCodes && errors.Is(err, ErrInvalid) {
		return errors.Join(err, ErrGuessing)
	}
	return err
}

func (s *Service) countCode(ctx context.Context, user db.User, c Client) (int64, error) {
	address, err := s.addressKey(user.Email)
	if err != nil {
		return 0, err
	}
	if own := s.ownCount(user, address, c); own != nil {
		longest, locked := maxCodeLock, ErrCodesLocked
		if c.Local {
			longest, locked = maxTunnelLock, ErrLocked
		}
		n, ok := own.codes.add(own.key, s.now(), codeLock(longest))
		if !ok {
			return 0, locked
		}
		return int64(n), nil
	}
	n, err := s.Store.CountCodeAttempt(ctx, db.CountCodeAttemptParams{Now: s.now().Unix(), Free: freeAttempts, Many: manyCodes, Longest: int64(maxCodeLock.Seconds()), ID: user.ID})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrCodesLocked
	}
	return n, err
}

// succeeded clears the counts this sign-in used. Strangers share the count of wrong passwords, which stays: they could see from it that
// somebody signed in, so that the account exists.
func (s *Service) succeeded(ctx context.Context, user db.User, c Client) error {
	address, err := s.addressKey(user.Email)
	if err != nil {
		return err
	}
	if own := s.ownCount(user, address, c); own != nil {
		own.passwords.clear(own.key)
		own.codes.clear(own.key)
		return nil
	}
	return s.Store.ClearCodeFailures(ctx, user.ID)
}

// Unlock lifts the locks for everybody but known browsers and the loopback listener, which only the memory of the API knows.
func (s *Service) Unlock(ctx context.Context, q *db.Queries, user db.User) error {
	address, err := s.addressKey(user.Email)
	if err != nil {
		return err
	}
	if err := q.ClearLoginAttempts(ctx, address); err != nil {
		return err
	}
	return q.ClearCodeFailures(ctx, user.ID)
}

// GuessAlertKey names the alert about wrong codes for an account. Only a new password, or the end of the account, closes it: PasswordKnown
// relies on it.
func GuessAlertKey(userID int64) string { return "sign-in:" + strconv.FormatInt(userID, 10) }

// PasswordKnown reports whether somebody guesses codes behind the right password. Without its second factor the account would be theirs.
func PasswordKnown(ctx context.Context, q *db.Queries, user db.User) (bool, error) {
	if user.CodeFailures >= manyCodes {
		return true, nil
	}
	_, err := q.OpenAlert(ctx, GuessAlertKey(user.ID))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// EndAccess takes away all that works without signing in: sessions, tokens and connected apps.
func EndAccess(ctx context.Context, q *db.Queries, userID int64) error {
	if err := q.DeleteSessionsOfUser(ctx, db.DeleteSessionsOfUserParams{UserID: userID}); err != nil {
		return err
	}
	if err := q.DeleteTokensOfUser(ctx, db.DeleteTokensOfUserParams{UserID: userID, All: 1}); err != nil {
		return err
	}
	return q.DeleteConnectionsOfUser(ctx, userID)
}

// ResetFactors leaves only the password, which is then enough to set up a new second factor. Check PasswordKnown before.
func ResetFactors(ctx context.Context, q *db.Queries, userID int64) error {
	for _, remove := range []func(context.Context, int64) error{q.RemoveTotp, q.DeletePasskeysOfUser, q.DeleteRecoveryCodes, q.ClearCodeFailures} {
		if err := remove(ctx, userID); err != nil {
			return err
		}
	}
	return EndAccess(ctx, q, userID)
}

// ReplacePassword makes the old password useless and returns a random one.
func (s *Service) ReplacePassword(ctx context.Context, q *db.Queries, user db.User) (string, error) {
	password := secrets.Token()[:24]
	for !allowedPassword(password) {
		password = secrets.Token()[:24]
	}
	hash, err := HashPassword(password)
	if err != nil {
		return "", err
	}
	if err := q.SetPasswordHash(ctx, db.SetPasswordHashParams{PasswordHash: hash, ID: user.ID}); err != nil {
		return "", err
	}
	// Somebody else now holds the password of the account: they must not get at the person's own drives with it.
	if err := q.DeleteDrivesOf(ctx, user.ID); err != nil {
		return "", err
	}
	return password, s.Unlock(ctx, q, user)
}
