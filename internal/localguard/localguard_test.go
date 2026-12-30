package localguard

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/user"
	"strconv"
	"testing"
	"time"
)

func TestFindsOwner(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	conn, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client, server := conn.LocalAddr().(*net.TCPAddr).AddrPort(), conn.RemoteAddr().(*net.TCPAddr).AddrPort()
	if uid, err := find("/proc/net/tcp", client, server); err != nil || uid != strconv.Itoa(os.Getuid()) {
		t.Fatalf("uid %q %v", uid, err)
	}
	if _, err := find("/proc/net/tcp", netip.AddrPortFrom(client.Addr(), 1), server); !errors.Is(err, errNoOwner) {
		t.Fatalf("unknown connection: %v", err)
	}
	conn.Close()
	time.Sleep(100 * time.Millisecond) // the kernel needs a moment to take the socket from its owner
	if uid, err := find("/proc/net/tcp", client, server); !errors.Is(err, errNoOwner) {
		t.Fatalf("a closed connection belongs to %q: %v", uid, err)
	}
	if got := kernelForm(netip.MustParseAddrPort("127.0.0.1:8443"), true); got != "0000000000000000FFFF00000100007F:20FB" {
		t.Fatalf("IPv6 form: %s", got)
	}
}

func TestRefusesSites(t *testing.T) {
	for name, c := range map[string]struct {
		home string
		want bool
	}{
		"root": {"/root", true}, "s_shop": {"/srv/sites/shop", false}, "c_game": {"/srv/stacks/game", false}, "a_demo": {"/srv/agents/demo", false}, "b_app": {"/var/lib/bulwarkcp-builds/app", false},
		"a_miller": {"/home/a_miller", true}, "bob": {"/srv/bob", true}, "www-data": {"/var/www", false},
	} {
		if allowed(&user.User{Username: name, HomeDir: c.home}) != c.want {
			t.Errorf("%q", name)
		}
	}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"s_shop", "root"}
	l := &listener{inner, slog.New(slog.NewTextHandler(io.Discard, nil)), func(netip.AddrPort, netip.AddrPort) (*user.User, error) {
		name := names[0]
		names = names[1:]
		return &user.User{Username: name, HomeDir: "/srv/sites/shop"}, nil
	}}
	defer l.Close()
	site, err := net.Dial("tcp", inner.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer site.Close()
	person, err := net.Dial("tcp", inner.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer person.Close()
	conn, err := l.Accept()
	if err != nil || conn.RemoteAddr().String() != person.LocalAddr().String() {
		t.Fatalf("accepted %v %v", conn, err)
	}
	_ = site.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := site.Read(make([]byte, 1)); err == nil {
		t.Fatal("the site's connection stays open")
	}
}
