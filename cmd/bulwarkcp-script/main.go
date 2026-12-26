// Command bulwarkcp-script runs the script of a module for one call and ends, see ADR 032. systemd starts it for each connection, with
// the socket as its input and output. It reads no environment, no arguments and no files of its own, and writes no log.
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/modules"
	"bulwarkcp/internal/modules/script"
)

var version = "dev"

const memory = 40 << 20 // of the 64 MB that the unit allows

func main() {
	if hide() != nil {
		os.Exit(1)
	}
	os.Clearenv() // nothing in it may point to a proxy or other certificates
	debug.SetMemoryLimit(memory)
	debug.SetGCPercent(50)
	signal.Ignore(syscall.SIGPIPE) // a panel that has left is an error of the write
	time.AfterFunc(modules.CallLimit, func() { os.Exit(1) })
	if (script.Runner{Version: version}).Serve(context.Background(), os.Stdin, os.Stdout) != nil {
		os.Exit(1)
	}
}

// hide keeps the settings of a stack out of core dumps, away from other processes, and out of the trace of a crash.
func hide() error {
	debug.SetTraceback("none")
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}
