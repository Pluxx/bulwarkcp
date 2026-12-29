package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

func newPanel(t *testing.T) *panel {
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
	return &panel{st: st, box: box}
}

// Whoever guesses codes has the password. After a reset it would be all they need.
func TestResetReplacesAPasswordOthersKnow(t *testing.T) {
	const password = "Correct-horse-battery-staple-1"
	p := newPanel(t)
	s := &auth.Service{Store: p.st, Box: p.box}
	token, _, err := s.OwnerLink(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.Accept(t.Context(), token, "Alex", "a@example.com", password)
	if err != nil {
		t.Fatal(err)
	}
	key := auth.GuessAlertKey(u.ID)
	open := func() bool {
		_, err := p.st.OpenAlert(t.Context(), key)
		return err == nil
	}
	signIn := func(password string) error {
		_, err := s.Password(t.Context(), u.Email, password, auth.Client{})
		return err
	}

	if fresh, err := resetFactors(t.Context(), p, u); err != nil || fresh != "" || signIn(password) != nil {
		t.Fatalf("a lost phone costs the password: %q %v", fresh, err)
	}
	if _, err := p.st.CreateAlert(t.Context(), db.CreateAlertParams{Key: key, Severity: "critical", Title: "codes"}); err != nil {
		t.Fatal(err)
	}
	if err := unlock(t.Context(), p, []string{u.Email}); err != nil || !open() {
		t.Fatalf("unlocking hides that the password is known: %v", err)
	}
	fresh, err := resetFactors(t.Context(), p, u)
	if err != nil || fresh == "" {
		t.Fatal(fresh, err)
	}
	if err := signIn(password); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("the old password: %v", err)
	}
	if err := signIn(fresh); err != nil {
		t.Errorf("the new password: %v", err)
	}
	if err := resetSecondFactor(t.Context(), p, []string{u.Email}); err != nil || open() {
		t.Errorf("the alert outlives the password: %v", err)
	}
	if n, err := p.st.DB.QueryContext(t.Context(), "SELECT 1 FROM audit WHERE instr(detail, ?) > 0", fresh); err != nil || n.Next() {
		t.Errorf("the password is in the audit log: %v", err)
	} else if err := errors.Join(n.Err(), n.Close()); err != nil {
		t.Error(err)
	}
}
