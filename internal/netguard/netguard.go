// Package netguard makes outgoing connections to addresses a user typed in. It refuses everything inside the server and
// its private networks, and it checks the address it connects to, not the name, so a changing DNS answer can't trick it.
package netguard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"syscall"
	"time"
)

var (
	ErrBlocked = errors.New("this address is inside the server or a private network, and the panel only connects to public ones")
	ErrPort    = errors.New("this port isn't allowed here")
)

// special lists ranges that count as public to net/netip but lead to private or no hosts.
var special = func() (out []netip.Prefix) {
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"168.63.129.16/32", // Azure's service for its virtual machines
		"::/96", "::ffff:0:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", "5f00::/16", "fec0::/10",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Public reports whether an address belongs to the public internet.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !slices.ContainsFunc(special, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// ownPorts are what the server offers to everyone anyway. Other ports at its own public address may be open only from inside.
var ownPorts = []uint16{80, 443, 465, 587}

// Dialer connects to public addresses.
type Dialer struct {
	Timeout time.Duration
	// OwnHost reports names of sites on this server. For these, ports 80 and 443 are reachable at local addresses, too.
	OwnHost func(host string) bool
	// OwnPorts opens every port at this server's own public address. Others could use it to find out what the firewall keeps closed.
	OwnPorts bool
	// Ports limits where connections go, redirects included. Empty allows all.
	Ports []uint16
}

func (d Dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ownHost := d.OwnHost != nil && d.OwnHost(host)
	dialer := net.Dialer{Timeout: d.Timeout, Control: func(_, address string, _ syscall.RawConn) error {
		target, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if err := check(target, ownHost, d.OwnPorts, isLocal, isSurelyLocal); err != nil {
			return err
		}
		if len(d.Ports) > 0 && !slices.Contains(d.Ports, target.Port()) {
			return ErrPort
		}
		return nil
	}}
	return dialer.DialContext(ctx, network, address)
}

func check(target netip.AddrPort, ownHost, anyOwnPort bool, local, surelyLocal func(netip.Addr) bool) error {
	ip := target.Addr().Unmap()
	web := target.Port() == 80 || target.Port() == 443
	switch {
	case ownHost && web && surelyLocal(ip):
		return nil
	case !Public(ip):
		return ErrBlocked
	case !anyOwnPort && !slices.Contains(ownPorts, target.Port()) && local(ip):
		return ErrBlocked
	}
	return nil
}

// isLocal reports whether an address is one of this server: only those can be bound. In doubt it is.
// Listing the interfaces would need netlink, which the services may not use.
func isLocal(ip netip.Addr) bool {
	if ip.IsLoopback() {
		return true
	}
	c, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 0)))
	if err != nil {
		return !errors.Is(err, syscall.EADDRNOTAVAIL)
	}
	c.Close()
	return true
}

// isSurelyLocal is for the rule that allows. A server may be set to bind any address, which a documentation address (RFC 5737) shows;
// then only what connects from itself counts.
func isSurelyLocal(ip netip.Addr) bool {
	if ip.IsLoopback() {
		return true
	}
	if !binds(ip) {
		return false
	}
	if foreign := netip.MustParseAddr(map[bool]string{true: "192.0.2.1", false: "2001:db8::1"}[ip.Is4()]); !binds(foreign) {
		return true
	}
	c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 9)))
	if err != nil {
		return false
	}
	defer c.Close()
	from, ok := c.LocalAddr().(*net.UDPAddr)
	return ok && from.AddrPort().Addr().Unmap() == ip
}

func binds(ip netip.Addr) bool {
	c, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 0)))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Client returns an HTTP client for one-off requests. It follows at most redirects redirects, each checked again.
func Client(d Dialer, redirects int) *http.Client {
	return &http.Client{
		Timeout: d.Timeout,
		Transport: &http.Transport{
			DialContext: d.DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: d.Timeout, ResponseHeaderTimeout: d.Timeout, MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if redirects == 0 {
				return http.ErrUseLastResponse
			}
			if len(via) > redirects {
				return errors.New("too many redirects")
			}
			return CheckURL(r.URL)
		},
	}
}

// CheckURL accepts plain web addresses. It gives early, friendly errors; the dialer does the real check.
func CheckURL(u *url.URL) error {
	switch {
	case (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "":
		return errors.New("enter a full address that starts with https:// or http://")
	case u.User != nil:
		return errors.New("the address may not contain a user name or password")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return errors.New("the port in the address isn't valid")
		}
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !Public(ip) {
		return ErrBlocked
	}
	return nil
}

// Explain turns a network error into a sentence without internals. Secrets in the address must not leak through it.
func Explain(err error) string {
	var dns *net.DNSError
	var timeout net.Error
	switch {
	case errors.Is(err, ErrBlocked):
		return "The address is inside the server or a private network. Use a public one."
	case errors.Is(err, ErrPort):
		return "The address uses or redirects to a port that isn't allowed. Use ports 80 and 443."
	case errors.As(err, &dns):
		return "The name could not be found. Check the spelling and the DNS records."
	case errors.Is(err, syscall.ECONNREFUSED):
		return "The connection was refused. Nothing listens on this port."
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "There is no route to this address."
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return "There was no answer in time."
	case isCertificate(err):
		return "The certificate isn't valid for this address. It may have expired or belong to another name."
	}
	return "The connection failed."
}
