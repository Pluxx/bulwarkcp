package main

import (
	"net"
	"strconv"
	"time"
)

// feedWatchdog tells systemd that this process still runs, see WatchdogSec= in the unit. It has a goroutine of its own and asks nothing
// of the operations: these may take hours, only a program that stands still as a whole is started again.
func feedWatchdog(getenv func(string) string) {
	usec, err := strconv.ParseInt(getenv("WATCHDOG_USEC"), 10, 64)
	if socket := getenv("NOTIFY_SOCKET"); err == nil && usec > 0 && socket != "" {
		go feed(socket, time.Duration(usec)*time.Microsecond/4)
	}
}

func feed(socket string, every time.Duration) {
	for {
		if conn, err := net.Dial("unixgram", socket); err == nil { // anew each time: systemd may have replaced itself
			_, _ = conn.Write([]byte("WATCHDOG=1"))
			_ = conn.Close()
		}
		time.Sleep(every)
	}
}
