// Package localguard keeps hosted sites and containers away from the panel's loopback port. They run on the same
// server, so an address can't tell them from an SSH tunnel; the owner of the connecting socket can.
package localguard

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/user"
	"slices"
	"strings"
)

var errNoOwner = errors.New("the connection has no known owner")

type listener struct {
	net.Listener
	log   *slog.Logger
	owner func(client, server netip.AddrPort) (string, error)
}

// Listen wraps a TCP listener on a loopback address.
func Listen(l net.Listener, log *slog.Logger) net.Listener {
	return &listener{l, log, owner}
}

func (l *listener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		client, server := conn.RemoteAddr().(*net.TCPAddr).AddrPort(), conn.LocalAddr().(*net.TCPAddr).AddrPort()
		name, err := l.owner(client, server)
		if err == nil && allowed(name) {
			return conn, nil
		}
		l.log.Warn("refused a local connection", "user", name, "error", err)
		conn.Close()
	}
}

// allowed refuses sites (s_), container stacks (c_) and the web server, which could be told to forward to the panel.
func allowed(name string) bool {
	return name != "" && !strings.HasPrefix(name, "s_") && !strings.HasPrefix(name, "c_") && !slices.Contains([]string{"www-data", "nginx", "nobody"}, name)
}

func owner(client, server netip.AddrPort) (string, error) {
	// A program may also reach an IPv4 address through an IPv6 socket.
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		uid, err := find(table, client, server)
		if errors.Is(err, errNoOwner) {
			continue
		}
		if err != nil {
			return "", err
		}
		u, err := user.LookupId(uid)
		if err != nil {
			return "", err
		}
		return u.Username, nil
	}
	return "", errNoOwner
}

func find(table string, client, server netip.AddrPort) (uid string, err error) {
	f, err := os.Open(table)
	if err != nil {
		return "", err
	}
	defer f.Close()
	six := strings.HasSuffix(table, "6")
	local, remote := kernelForm(client, six), kernelForm(server, six)
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) > 7 && fields[1] == local && fields[2] == remote {
			return fields[7], nil
		}
	}
	if err := lines.Err(); err != nil {
		return "", err
	}
	return "", errNoOwner
}

// kernelForm writes an address as /proc/net does: 32-bit words in the byte order of the CPU, which is little-endian here.
func kernelForm(a netip.AddrPort, six bool) string {
	ip := a.Addr().Unmap()
	raw := ip.AsSlice()
	if six {
		all := ip.As16()
		raw = all[:]
	}
	for i := 0; i+4 <= len(raw); i += 4 {
		slices.Reverse(raw[i : i+4])
	}
	return fmt.Sprintf("%s:%04X", strings.ToUpper(hex.EncodeToString(raw)), a.Port())
}
