package auth

import (
	"errors"
	"strconv"
	"strings"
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

// A lock, a restart or a flood of addresses must not show which of them have an account.
func TestLocksDontTellWhichAddressesExist(t *testing.T) {
	s, now := newService(t)
	u := newUser(t, s)
	for name, c := range map[string]Client{"strangers": {}, "this server": {Local: true}} {
		for _, email := range []string{u.Email, "nobody@example.com"} {
			for range freeAttempts {
				if _, err := s.Password(t.Context(), email, "wrong", c); !errors.Is(err, ErrInvalid) {
					t.Fatalf("%s, %s: %v", name, email, err)
				}
			}
			if _, err := s.Password(t.Context(), " "+strings.ToUpper(email), "wrong", c); !errors.Is(err, ErrLocked) {
				t.Errorf("%s, %s in capitals: %v", name, email, err)
			}
		}
	}
	restarted := &Service{Store: s.Store, Box: s.Box, Now: s.Now}
	for _, email := range []string{u.Email, "nobody@example.com"} {
		if _, err := restarted.Password(t.Context(), email, "wrong", Client{}); !errors.Is(err, ErrLocked) {
			t.Errorf("%s after a restart: %v", email, err)
		}
	}
	rows := func(where string) (n int) {
		if err := s.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM login_attempts WHERE "+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := rows("instr(CAST(key AS TEXT), 'example') > 0"); n != 0 {
		t.Error("addresses are stored in plain text")
	}
	*now = now.Add(time.Minute)
	if _, err := s.Store.DB.ExecContext(t.Context(), `WITH RECURSIVE i (n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM i WHERE n < ?)
		INSERT INTO login_attempts (key, count, locked_until, at) SELECT CAST(n AS BLOB), 9, 0, ? FROM i`, maxAddresses, now.Unix()); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	if _, err := s.Store.DB.ExecContext(t.Context(), "UPDATE login_attempts SET locked_until = ? WHERE key = CAST(1 AS BLOB) OR at < ?", now.Add(time.Minute).Unix(), now.Unix()-30); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Password(t.Context(), "new@example.com", "wrong", Client{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	key, err := s.addressKey("new@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if n := rows("TRUE"); n != maxAddresses {
		t.Errorf("%d addresses", n)
	}
	if n := rows("locked_until > at"); n != 3 {
		t.Errorf("%d of 3 locks are left, although others could go", n)
	}
	if err := s.Store.DB.QueryRowContext(t.Context(), "SELECT 1 FROM login_attempts WHERE key = ?", key).Scan(new(int)); err != nil {
		t.Errorf("the newest was forgotten first: %v", err)
	}
	*now = now.Add(attemptsKept + time.Minute)
	if err := s.CleanUp(t.Context()); err != nil || rows("TRUE") != 0 {
		t.Errorf("%d addresses are kept for ever, %v", rows("TRUE"), err)
	}
}

func TestAttemptsInMemoryAreBounded(t *testing.T) {
	a, now := attempts{}, time.Now()
	for range freeAttempts {
		a.add("locked", now, passwordLock)
	}
	for i := range 2 * maxAttemptKeys {
		a.add(strconv.Itoa(i), now.Add(time.Duration(i)), passwordLock)
	}
	if _, newest := a.seen[strconv.Itoa(2*maxAttemptKeys-1)]; !newest || len(a.seen) != maxAttemptKeys {
		t.Errorf("%d keys, the newest among them: %v", len(a.seen), newest)
	}
	if _, ok := a.add("locked", now, passwordLock); ok {
		t.Error("a flood of keys lifts a lock")
	}
}

func TestGuessingCodesGetsSlower(t *testing.T) {
	s, now := newService(t)
	u := newUser(t, s)
	c, err := s.DeviceCookie(u, true)
	if err != nil {
		t.Fatal(err)
	}
	known := Client{Device: c.Value}
	checked, told := 0, 0
	for range 10 * 24 * 60 { // a try each minute for ten days
		*now = now.Add(time.Minute)
		err := s.Recovery(t.Context(), u, "wrong", Client{})
		switch {
		case errors.Is(err, ErrInvalid):
			checked++
			if errors.Is(err, ErrGuessing) {
				told++
			}
		case !errors.Is(err, ErrCodesLocked):
			t.Fatal(err)
		}
	}
	if checked < manyCodes || checked > 30 || told != checked-manyCodes+1 {
		t.Errorf("%d codes checked in ten days, the owner told of %d", checked, told)
	}
	if err := s.Recovery(t.Context(), u, "wrong", known); !errors.Is(err, ErrInvalid) || errors.Is(err, ErrGuessing) {
		t.Errorf("a known browser: %v", err)
	}
	if _, err := s.Password(t.Context(), u.Email, password, Client{}); err != nil {
		t.Errorf("the lock shows at the password, too: %v", err)
	}
	for range freeAttempts {
		if _, err := s.Password(t.Context(), u.Email, "wrong", Client{}); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if err := s.Unlock(t.Context(), s.Store.Queries, u); err != nil {
		t.Fatal(err)
	}
	if err := s.Recovery(t.Context(), u, "wrong", Client{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("codes after unlocking: %v", err)
	}
	if _, err := s.Password(t.Context(), u.Email, password, Client{}); err != nil {
		t.Errorf("password after unlocking: %v", err)
	}
}

// Two windows set up an authenticator at the same time.
func TestSetupOfAnAuthenticatorRaces(t *testing.T) {
	s, now := newService(t)
	before := newUser(t, s)
	begin := func() (db.User, string) {
		t.Helper()
		if _, _, err := s.BeginTOTP(t.Context(), before, "test"); err != nil {
			t.Fatal(err)
		}
		u, err := s.Store.GetUser(t.Context(), before.ID)
		if err != nil {
			t.Fatal(err)
		}
		secret, err := s.Box.Open(totpLabel(u.ID), u.TotpEnc)
		if err != nil {
			t.Fatal(err)
		}
		return u, totpCode(secret, now.Unix()/totpPeriod)
	}
	first, firstCode := begin()
	second, secondCode := begin()
	if err := s.ConfirmTOTP(t.Context(), first, firstCode); err == nil || errors.Is(err, ErrInvalid) {
		t.Errorf("a code of the first switched on the second: %v", err)
	}
	if err := s.ConfirmTOTP(t.Context(), second, secondCode); err != nil {
		t.Fatalf("the refused one used up the code: %v", err)
	}
	if _, _, err := s.BeginTOTP(t.Context(), before, "test"); err == nil {
		t.Error("a late setup replaced the active authenticator")
	}
	if u, err := s.Store.GetUser(t.Context(), before.ID); err != nil || u.TotpEnabled == 0 || string(u.TotpEnc) != string(second.TotpEnc) {
		t.Errorf("%v: the active authenticator changed", err)
	}
}

func TestOwnerLinkReplacesEarlierOnes(t *testing.T) {
	s, _ := newService(t)
	old, _, err := s.OwnerLink(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	personal, _, err := s.Invite(t.Context(), "b@example.com", RoleOwner, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fresh, _, err := s.OwnerLink(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Accept(t.Context(), old, "Old", "old@example.com", password); !errors.Is(err, ErrLink) {
		t.Errorf("the earlier link still works: %v", err)
	}
	for email, token := range map[string]string{"a@example.com": fresh, "b@example.com": personal} {
		if _, err := s.Accept(t.Context(), token, "New", email, password); err != nil {
			t.Errorf("%s: %v", email, err)
		}
	}
}

// A known browser gets as slow as strangers. The tunnel stays usable, but slow.
func TestGuessingCodesGetsSlowerEverywhere(t *testing.T) {
	s, now := newService(t)
	u := newUser(t, s)
	c, err := s.DeviceCookie(u, true)
	if err != nil {
		t.Fatal(err)
	}
	for name, way := range map[string]struct {
		client      Client
		least, most int
	}{"a known browser": {Client{Device: c.Value}, manyCodes, 30}, "the tunnel": {Client{Local: true}, 200, 10*24*2 + manyCodes}} {
		checked := 0
		for range 10 * 24 * 60 {
			*now = now.Add(time.Minute)
			if err := s.Recovery(t.Context(), u, "wrong", way.client); errors.Is(err, ErrInvalid) {
				checked++
			}
		}
		if checked < way.least || checked > way.most {
			t.Errorf("%s: %d codes checked in ten days", name, checked)
		}
	}
}

// Somebody who guesses on and on must not see from the count that the owner signed in.
func TestSignInLeavesTheCountOfStrangers(t *testing.T) {
	s, now := newService(t)
	u := newUser(t, s)
	unknown := "nobody@example.com"
	guess := func() {
		t.Helper()
		for _, email := range []string{u.Email, unknown} {
			if _, err := s.Password(t.Context(), email, "wrong", Client{}); !errors.Is(err, ErrInvalid) {
				t.Fatal(err)
			}
		}
	}
	for range freeAttempts - 1 {
		guess()
	}
	*now = now.Add(time.Hour)
	if _, err := s.Password(t.Context(), u.Email, password, Client{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartSession(t.Context(), u, StateFull, Client{}, nil); err != nil {
		t.Fatal(err)
	}
	row := func(email string) (count, until, at int64) {
		key, err := s.addressKey(email)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Store.DB.QueryRowContext(t.Context(), "SELECT count, locked_until, at FROM login_attempts WHERE key = ?", key).Scan(&count, &until, &at); err != nil {
			t.Fatal(err)
		}
		return count, until, at
	}
	count, until, at := row(u.Email)
	if c, l, a := row(unknown); c != count || l != until || a != at {
		t.Errorf("with an account %d, %d, %d, without %d, %d, %d", count, until, at, c, l, a)
	}
	guess()
	for _, email := range []string{u.Email, unknown} {
		if _, err := s.Password(t.Context(), email, "wrong", Client{}); !errors.Is(err, ErrLocked) {
			t.Errorf("%s: %v", email, err)
		}
	}
}

// Programs on the server can fill the counts of passwords with addresses they make up, but not lift the lock of codes with it.
func TestMadeUpAddressesDontLiftTheLockOfCodes(t *testing.T) {
	s, _ := newService(t)
	u := newUser(t, s)
	tunnel := Client{Local: true}
	guess := func() (err error) {
		for range manyCodes + 1 {
			err = s.Recovery(t.Context(), u, "wrong", tunnel)
		}
		return err
	}
	if err := guess(); !errors.Is(err, ErrLocked) {
		t.Fatalf("not locked: %v", err)
	}
	now := s.now()
	for i := range 2 * maxAttemptKeys {
		s.local.add(strconv.Itoa(i), now, passwordLock)
	}
	if err := s.Recovery(t.Context(), u, "wrong", tunnel); !errors.Is(err, ErrLocked) {
		t.Errorf("a flood lifts the lock: %v", err)
	}
	if len(s.localCodes.seen) != 1 {
		t.Errorf("%d counts of codes", len(s.localCodes.seen))
	}
}
