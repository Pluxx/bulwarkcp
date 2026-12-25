// Package wake lets the API and the worker nudge each other through Unix datagrams, so neither has to poll the database.
package wake

import (
	"context"
	"net"
	"os"
)

const (
	API    = "/run/bulwarkcp-api/wake.sock"
	Worker = "/run/bulwarkcp-worker/wake.sock"
)

// Poke never blocks and ignores a sleeping receiver: it reads the database when it starts.
func Poke(path string) {
	conn, err := net.Dial("unixgram", path)
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = conn.Write([]byte{1})
}

// Listen returns a channel that gets a value after one or more pokes.
func Listen(ctx context.Context, path string) (<-chan struct{}, error) {
	_ = os.Remove(path)
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		conn.Close()
		return nil, err
	}
	context.AfterFunc(ctx, func() { conn.Close() })
	ch := make(chan struct{}, 1)
	go func() {
		buf := make([]byte, 8)
		for {
			if _, _, err := conn.ReadFrom(buf); err != nil {
				return
			}
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}()
	return ch, nil
}
