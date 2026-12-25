package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestPeerIs(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	client, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	conn, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	own := uint32(os.Getuid()) //nolint:gosec // a user ID
	if !peerIs(conn, own) || peerIs(conn, own+1) {
		t.Error("the user of the other end is not checked")
	}
	conn.Close()
	if peerIs(conn, own) {
		t.Error("a closed connection counts as checked")
	}
}

func TestSocketIsOnlyForItsUser(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	l, err := openTo(socket, 12345)
	if err != nil {
		if _, left := os.Stat(socket); left == nil {
			t.Fatal("a socket without limits stayed open")
		}
		t.Skip("no access lists here: ", err)
	}
	defer l.Close()
	st, err := os.Stat(socket)
	if err != nil || st.Mode().Perm() != 0o660 { // the group bits show the mask of the list
		t.Errorf("mode %v, %v", st.Mode(), err)
	}
}
