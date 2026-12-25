package auth

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"bulwarkcp/internal/store/db"
)

func TestStrangersCantLockTheOwnerOut(t *testing.T) {
	s, now := newService(t)
	u := newUser(t, s)
	device := func(user db.User) Client {
		c, err := s.DeviceCookie(user, true)
		if err != nil {
			t.Fatal(err)
		}
		return Client{Device: c.Value}
	}
	attack := func() {
		t.Helper()
		var err error
		for range freeAttempts + 1 {
			_, err = s.Password(t.Context(), u.Email, "wrong", Client{IP: "203.0.113.1"})
		}
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("strangers are not locked: %v", err)
		}
	}
	attack()
	known, tunnel := device(u), Client{Local: true}
	for name, c := range map[string]Client{"a known browser": known, "the server itself": tunnel} {
		if _, err := s.Password(t.Context(), u.Email, password, c); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := s.Recovery(t.Context(), u, "wrong", c); !errors.Is(err, ErrInvalid) {
			t.Errorf("second factor from %s: %v", name, err)
		}
		if _, _, err := s.StartSession(t.Context(), u, StateFull, c, nil); err != nil {
			t.Fatal(err)
		}
	}
	sealed := known.Device
	stranger, before := u, u
	stranger.ID++
	before.PasswordHash = "an earlier password"
	for name, c := range map[string]Client{
		"no cookie": {}, "garbage": {Device: "x"}, "changed": {Device: sealed[:40] + "AAAA" + sealed[44:]}, "another account": device(stranger), "from before the password was changed": device(before),
	} {
		if _, err := s.Password(t.Context(), u.Email, password, c); !errors.Is(err, ErrLocked) {
			t.Errorf("%s gets around the lock: %v", name, err)
		}
	}

	// Each of these ways has a lock of its own, so neither a stolen cookie nor a local program can guess on.
	for name, c := range map[string]Client{"a known browser": known, "the server itself": tunnel} {
		checked := 0
		for range 50 {
			if _, err := s.Password(t.Context(), u.Email, "wrong", c); errors.Is(err, ErrInvalid) {
				checked++
			}
		}
		if checked != freeAttempts {
			t.Errorf("%s: %d guesses checked", name, checked)
		}
	}
	*now = now.Add(deviceLifetime + time.Hour)
	attack()
	if _, err := s.Password(t.Context(), u.Email, password, known); !errors.Is(err, ErrLocked) {
		t.Errorf("an expired cookie still counts: %v", err)
	}
}

func TestUnfinishedAuthenticatorProvesNothing(t *testing.T) {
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
	code := totpCode(secret, now.Unix()/30)
	_, session, err := s.StartSession(t.Context(), u, StateFull, Client{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TOTP(t.Context(), u, code, Client{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("sign-in: %v", err)
	}
	if err := s.ConfirmSession(t.Context(), &Principal{User: u, Session: &session}, "", code); !errors.Is(err, ErrInvalid) {
		t.Errorf("confirmation: %v", err)
	}
	if err := s.ConfirmTOTP(t.Context(), u, code); err != nil {
		t.Errorf("the setup itself: %v", err)
	}
}

// Many made-up addresses must not free a locked one: the difference to a real account would show which exist.
func TestManyAddressesKeepTheLocks(t *testing.T) {
	a, now := attempts{}, time.Now()
	for range freeAttempts {
		a.add("dana@example.com", now)
	}
	for i := range 2 * maxAttemptKeys {
		a.add(strconv.Itoa(i), now)
	}
	if _, ok := a.add("dana@example.com", now); ok || len(a.seen) > maxAttemptKeys {
		t.Errorf("locked: %v, %d addresses", !ok, len(a.seen))
	}
}
