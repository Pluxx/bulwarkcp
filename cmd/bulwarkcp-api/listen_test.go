package main

import (
	"net"
	"testing"
)

func TestInherited(t *testing.T) {
	outer, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer outer.Close()
	address := outer.Addr().String()
	pass := func(want string) (net.Listener, error) {
		f, err := outer.(*net.TCPListener).File()
		if err != nil {
			t.Fatal(err)
		}
		return inherited(f, want)
	}
	if l, err := pass("127.0.0.1:1"); err == nil {
		l.Close()
		t.Error("another address was accepted")
	}
	l, err := pass(address)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if _, err := l.Accept(); err != nil {
		t.Error(err)
	}
}
