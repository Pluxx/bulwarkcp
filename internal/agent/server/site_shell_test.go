package server

import "testing"

func TestShellKeyLines(t *testing.T) {
	got := shellKeyLines([]string{"ssh-ed25519 AAAA\n", "ssh-rsa BBBB"})
	if want := "restrict,pty ssh-ed25519 AAAA\nrestrict,pty ssh-rsa BBBB\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
