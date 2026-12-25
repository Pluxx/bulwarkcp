package auth

import (
	"context"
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
// Passkeys have no count: they can't be guessed.

// attempts counts in memory. A restart forgets it, which gives a known browser a few more tries.
type attempts struct {
	mu   sync.Mutex
	seen map[string]attempt
}

type attempt struct {
	count int
	until time.Time
}

const maxAttemptKeys = 5000

// add counts an attempt, or returns false while the key is locked.
func (a *attempts) add(key string, now time.Time) (count int, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.seen[key]
	if e.until.After(now) {
		return 0, false
	}
	e.count++
	if e.count >= freeAttempts {
		e.until = now.Add(min(maxLock, time.Minute<<min(e.count-freeAttempts, 10)))
	}
	if a.seen == nil {
		a.seen = map[string]attempt{}
	}
	if _, known := a.seen[key]; !known && len(a.seen) >= maxAttemptKeys {
		a.forgetOne()
	}
	a.seen[key] = e
	return e.count, true
}

// forgetOne makes room. Made-up addresses have few attempts each, so they push each other out and never a long lock.
func (a *attempts) forgetOne() {
	least, found := "", false // an address can be empty, too
	for key, e := range a.seen {
		if !found || e.count < a.seen[least].count {
			least, found = key, true
		}
	}
	delete(a.seen, least)
}

// takeBack forgets a correct attempt, unless another one was counted since.
func (a *attempts) takeBack(key string, count int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seen[key].count == count {
		a.seen[key] = attempt{count: count - 1}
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

// ownCount names the count of a known browser or of the loopback listener. It is empty for everybody else.
func (s *Service) ownCount(user db.User, c Client) string {
	if c.Local {
		return "local:" + strconv.FormatInt(user.ID, 10)
	}
	sealed, err := base64.RawURLEncoding.DecodeString(c.Device)
	if err != nil || len(sealed) == 0 {
		return ""
	}
	var d device
	if s.Box.OpenJSON(deviceLabel, sealed, &d) != nil || d.User != user.ID || d.Proof != passwordProof(user) || d.Expires < s.now().Unix() {
		return ""
	}
	return "device:" + d.ID
}

// countAttempt counts before anything is checked. After a few attempts the next ones wait longer each time.
func (s *Service) countAttempt(ctx context.Context, user db.User, c Client) (takeBack func() error, err error) {
	if key := s.ownCount(user, c); key != "" {
		n, ok := s.known.add(key, s.now())
		if !ok {
			return nil, ErrLocked
		}
		return func() error { s.known.takeBack(key, n); return nil }, nil
	}
	n, err := s.Store.CountLoginAttempt(ctx, db.CountLoginAttemptParams{Free: freeAttempts, Longest: int64(maxLock.Seconds()), Now: s.now().Unix(), ID: user.ID})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrLocked
	}
	return func() error {
		return s.Store.TakeBackLoginAttempt(ctx, db.TakeBackLoginAttemptParams{ID: user.ID, FailedLogins: n})
	}, err
}

// unknownLocked makes addresses without an account lock like real ones, so a lock doesn't tell which exist.
func (s *Service) unknownLocked(email string, c Client) bool {
	key := strings.ToLower(clip(strings.TrimSpace(email), 254))
	if c.Local {
		key = "local:" + key
	}
	_, ok := s.unknown.add(key, s.now())
	return !ok
}

// succeeded clears the count this sign-in used. What strangers did to the account stays counted.
func (s *Service) succeeded(ctx context.Context, user db.User, c Client) error {
	if key := s.ownCount(user, c); key != "" {
		s.known.clear(key)
		return nil
	}
	return s.Store.SetLoginFailures(ctx, db.SetLoginFailuresParams{ID: user.ID})
}
