package main

import (
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchdogIsFed(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "notify")
	l, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	env := map[string]string{"WATCHDOG_USEC": "20000", "NOTIFY_SOCKET": socket}
	feedWatchdog(func(key string) string { return env[key] })
	buf := make([]byte, 100)
	for range 3 {
		_ = l.SetReadDeadline(time.Now().Add(5 * time.Second))
		if n, err := l.Read(buf); err != nil || string(buf[:n]) != "WATCHDOG=1" {
			t.Fatalf("%q %v", buf[:n], err)
		}
	}
}
