package auth

import (
	"bytes"
	"encoding/base64"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const password = "Correct-horse-battery-staple-1"

func newService(t *testing.T) (*Service, *time.Time) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	return &Service{Store: st, Box: box, Now: func() time.Time { return now }}, &now
}

func newUser(t *testing.T, s *Service) db.User {
	t.Helper()
	token, _, err := s.Invite(t.Context(), "a@example.com", RoleOwner, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Accept(t.Context(), token, "Alex", "other@example.com", password); err == nil {
		t.Fatal("an invitation works for another address")
	}
	u, err := s.Accept(t.Context(), token, "Alex", "a@example.com", password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Accept(t.Context(), token, "Alex", "a@example.com", password); err == nil {
		t.Fatal("an invitation works twice")
	}
	return u
}

func TestLockout(t *testing.T) {
	s, now := newService(t)
	newUser(t, s)
	var err error
	for range 20 {
		if _, err = s.Password(t.Context(), "a@example.com", "wrong", Client{}); errors.Is(err, ErrLocked) {
			break
		}
	}
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("20 wrong passwords: %v", err)
	}
	if _, err := s.Password(t.Context(), "a@example.com", password, Client{}); !errors.Is(err, ErrLocked) {
		t.Fatalf("the right password while locked: %v", err)
	}
	*now = now.Add(24 * time.Hour)
	if _, err := s.Password(t.Context(), "A@example.com", password, Client{}); err != nil {
		t.Fatalf("after the lock: %v", err)
	}
}

func TestTOTP(t *testing.T) {
	// RFC 6238, appendix B, shortened to six digits.
	if got := totpCode([]byte("12345678901234567890"), 59/30); got != "287082" {
		t.Fatalf("code: %s", got)
	}
	s, now := newService(t)
	u := newUser(t, s)
	if _, _, err := s.BeginTOTP(t.Context(), u, "test"); err != nil {
		t.Fatal(err)
	}
	u, err := s.Store.GetUser(t.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := s.Box.Open(totpLabel(u.ID), u.TotpEnc)
	if err != nil {
		t.Fatal(err)
	}
	code := func() string { return totpCode(secret, now.Unix()/30) }
	if err := s.ConfirmTOTP(t.Context(), u, code()); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	reload := func() db.User {
		u, err := s.Store.GetUser(t.Context(), u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	if err := s.TOTP(t.Context(), reload(), code(), Client{}); err != nil {
		t.Fatal(err)
	}
	if err := s.TOTP(t.Context(), reload(), code(), Client{}); err == nil {
		t.Fatal("a code works twice")
	}
	codes, err := s.NewRecoveryCodes(t.Context(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Recovery(t.Context(), reload(), codes[0], Client{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Recovery(t.Context(), reload(), codes[0], Client{}); err == nil {
		t.Fatal("a recovery code works twice")
	}
}

func TestSessionLifetime(t *testing.T) {
	s, now := newService(t)
	u := newUser(t, s)
	token, first, err := s.StartSession(t.Context(), u, StateFull, Client{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	next, _, err := s.StartSession(t.Context(), u, StateFull, Client{}, &first)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := s.Session(t.Context(), token, ""); err != nil || p != nil {
		t.Fatalf("a replaced session still works: %v %v", p, err)
	}
	if p, err := s.Session(t.Context(), next, ""); err != nil || p == nil || !s.RecentlyConfirmed(p.Session) {
		t.Fatalf("new session: %v %v", p, err)
	}
	*now = now.Add(time.Hour)
	if p, err := s.Session(t.Context(), next, ""); err == nil && p != nil && s.RecentlyConfirmed(p.Session) {
		t.Fatal("still confirmed after an hour")
	}
	*now = now.Add(29 * 24 * time.Hour)
	if p, err := s.Session(t.Context(), next, ""); err != nil || p == nil {
		t.Fatalf("signed out within 30 days: %v %v", p, err)
	}
	*now = now.Add(24 * time.Hour)
	if p, err := s.Session(t.Context(), next, ""); err != nil || p != nil {
		t.Fatalf("a session lives longer than 30 days, even though it is used: %v %v", p, err)
	}
}

// A new password or a reset ends a sign-in that waits for its second factor. It must not become a full one at the same moment.
func TestEndedSignInStaysEnded(t *testing.T) {
	s, _ := newService(t)
	u := newUser(t, s)
	_, waiting, err := s.StartSession(t.Context(), u, StateSecondFactor, Client{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.DeleteSessionsOfUser(t.Context(), db.DeleteSessionsOfUserParams{UserID: u.ID}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartSession(t.Context(), u, StateFull, Client{}, &waiting); !errors.Is(err, ErrEnded) {
		t.Errorf("got %v", err)
	}
}

// Strangers must not see from the time taken whether an address exists.
func TestDummyHashCostsTheSame(t *testing.T) {
	real, err := HashPassword("A password for the test: 1")
	if err != nil {
		t.Fatal(err)
	}
	parts, dummy := strings.Split(real, "$"), strings.Split(dummyHash, "$")
	if len(dummy) != 6 || !slices.Equal(parts[:4], dummy[:4]) || len(parts[4]) != len(dummy[4]) || len(parts[5]) != len(dummy[5]) {
		t.Fatalf("%q does not match the form of %q", dummyHash, real)
	}
	if _, err := base64.RawStdEncoding.DecodeString(dummy[5]); err != nil {
		t.Fatal(err)
	}
}

func TestAllowedPassword(t *testing.T) {
	for password, ok := range map[string]bool{
		"Maple-harbor4": true, "Ünïcode-Wort-7": true, "Harbor$Maple9": true,
		"Short-1a": false, "maple-harbor4": false, "MAPLE-HARBOR4": false, "Maple-harbors": false, "MapleHarbor44": false, "Maple harbor 4": false,
	} {
		if allowedPassword(password) != ok {
			t.Error(password)
		}
	}
}
