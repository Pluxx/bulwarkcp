package netguard

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
	"time"
)

func TestPublic(t *testing.T) {
	for ip, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1111": true, "127.0.0.1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false, "169.254.169.254": false, "100.64.0.1": false,
		"0.0.0.0": false, "224.0.0.1": false, "255.255.255.255": false, "::1": false, "::": false, "fe80::1": false, "fd00::1": false, "::ffff:127.0.0.1": false, "::ffff:10.0.0.1": false,
		"64:ff9b::7f00:1": false, "2002:7f00:1::": false, "::7f00:1": false, "2001::1": false,
		"168.63.129.16": false, "::ffff:0:7f00:1": false, "168.63.129.17": true,
	} {
		if got := Public(netip.MustParseAddr(ip)); got != want {
			t.Errorf("%s: %v", ip, got)
		}
	}
}

func TestCheck(t *testing.T) {
	const own = "9.9.9.9" // pretend to be this server's public address
	local := func(ip netip.Addr) bool { return ip.IsLoopback() || ip.String() == own || ip.String() == "10.0.0.2" }
	for _, c := range []struct {
		target  string
		ownHost bool
		want    bool
	}{
		{"8.8.8.8:3306", false, true}, {own + ":443", false, true}, {own + ":3306", false, false}, {own + ":3306", true, false},
		{"127.0.0.1:443", false, false}, {"127.0.0.1:443", true, true}, {"127.0.0.1:8443", true, false}, {"10.0.0.2:80", true, true}, {"10.0.0.3:80", true, false},
		{"[::ffff:127.0.0.1]:80", false, false},
	} {
		if err := check(netip.MustParseAddrPort(c.target), c.ownHost, false, local, local); (err == nil) != c.want {
			t.Errorf("%s own=%v: %v", c.target, c.ownHost, err)
		}
	}
}

func TestCheckOwnPorts(t *testing.T) {
	const own = "9.9.9.9"
	local := func(ip netip.Addr) bool { return ip.IsLoopback() || ip.String() == own || ip.String() == "10.0.0.2" }
	for target, want := range map[string]bool{own + ":25565": true, "127.0.0.1:3306": false, "10.0.0.2:25565": false, "10.0.0.3:22": false} {
		if err := check(netip.MustParseAddrPort(target), false, true, local, local); (err == nil) != want {
			t.Errorf("%s: %v", target, err)
		}
	}
}

func TestIsLocal(t *testing.T) {
	if !isLocal(netip.MustParseAddr("127.0.0.1")) || isLocal(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("wrong idea of local addresses")
	}
	addresses, _ := net.InterfaceAddrs()
	for _, a := range addresses {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && !isLocal(p.Addr()) {
			t.Errorf("%s is ours", p.Addr())
		}
	}
}

// A name that resolves to the server itself must fail when connecting, whatever was checked before.
func TestDialRefusesLocalNames(t *testing.T) {
	hit := false
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	for _, host := range []string{"localhost", "127.0.0.1", "[::ffff:127.0.0.1]"} {
		res, err := Client(Dialer{Timeout: 2 * time.Second}, 0).Get("http://" + host + ":" + u.Port())
		if err == nil {
			res.Body.Close()
		}
		if !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: %v", host, err)
		}
	}
	if hit {
		t.Fatal("the local server was reached")
	}
}

// Nothing leaves here: the port is refused before the connection starts.
func TestDialRefusesOtherPorts(t *testing.T) {
	d := Dialer{Timeout: time.Second, Ports: []uint16{80, 443}}
	for _, target := range []string{"8.8.8.8:6379", "[2606:4700::1111]:22"} {
		conn, err := d.DialContext(t.Context(), "tcp", target)
		if err == nil {
			conn.Close()
		}
		if !errors.Is(err, ErrPort) {
			t.Errorf("%s: %v", target, err)
		}
	}
}

func TestCheckURL(t *testing.T) {
	for in, want := range map[string]bool{
		"https://example.com/x": true, "http://example.com:8080": true, "ftp://example.com": false, "https://user:pw@example.com": false, "https://": false,
		"http://127.0.0.1": false, "http://[::1]/": false, "http://169.254.169.254/latest": false, "file:///etc/passwd": false, "http://example.com:0": false,
	} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckURL(u); (err == nil) != want {
			t.Errorf("%s: %v", in, err)
		}
	}
}

// The rule that lets a site's own domain through needs a sure answer, the refusing one doesn't.
func TestCheckAsksForASureAnswer(t *testing.T) {
	inDoubt, sure := func(netip.Addr) bool { return true }, func(netip.Addr) bool { return false }
	if check(netip.MustParseAddrPort("169.254.169.254:80"), true, false, inDoubt, sure) == nil {
		t.Error("an address that is local only in doubt")
	}
	addresses, _ := net.InterfaceAddrs()
	for _, a := range addresses {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && !isSurelyLocal(p.Addr()) {
			t.Errorf("%s is ours", p.Addr())
		}
	}
	if isSurelyLocal(netip.MustParseAddr("169.254.169.254")) || isSurelyLocal(netip.MustParseAddr("8.8.8.8")) {
		t.Error("foreign addresses")
	}
}
