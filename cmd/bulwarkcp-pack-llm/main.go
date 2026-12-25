// Command bulwarkcp-pack-llm answers one request of the panel and ends. systemd starts it for each connection, with the
// socket as its input and output. It reads no environment, no arguments and no files of its own, and writes no log.
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/packs/llm"
	"bulwarkcp/internal/packs/protocol"
)

var version = "dev"

const memory = 40 << 20 // of the 64 MB that the unit allows

func main() {
	if hide() != nil {
		os.Exit(1)
	}
	os.Clearenv() // nothing in it may point to another proxy or other certificates
	debug.SetMemoryLimit(memory)
	debug.SetGCPercent(50)
	signal.Ignore(syscall.SIGPIPE) // a panel that has left is an error of the write
	time.AfterFunc(protocol.CallLimit, func() { os.Exit(1) })
	if protocol.Serve(context.Background(), os.Stdin, os.Stdout, llm.New(version)) != nil {
		os.Exit(1)
	}
}

// hide keeps the key out of core dumps, away from other processes of the same user, and out of the trace of a crash.
func hide() error {
	debug.SetTraceback("none")
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}
