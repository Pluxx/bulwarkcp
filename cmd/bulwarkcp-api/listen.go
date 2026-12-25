package main

import (
	"fmt"
	"net"
	"os"
	"strconv"
)

const listen = "127.0.0.1:8443"

// panelListener takes the port from bulwarkcp-api.socket, which holds it while this program restarts, or opens it itself.
func panelListener() (net.Listener, error) {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) {
		return net.Listen("tcp", listen)
	}
	if n := os.Getenv("LISTEN_FDS"); n != "1" {
		return nil, fmt.Errorf("systemd passed %q sockets instead of one", n)
	}
	return inherited(os.NewFile(3, "bulwarkcp-api.socket"), listen)
}

// inherited refuses any other address, because the checks behind the listener count on loopback.
func inherited(f *os.File, address string) (net.Listener, error) {
	defer f.Close()
	l, err := net.FileListener(f)
	if err != nil {
		return nil, fmt.Errorf("take the socket from systemd: %w", err)
	}
	if got := l.Addr(); got.Network() != "tcp" || got.String() != address {
		l.Close()
		return nil, fmt.Errorf("systemd passed the address %s instead of %s", got, address)
	}
	return l, nil
}
