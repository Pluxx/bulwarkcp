package server

import (
	"context"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

// helperContext ends on SIGTERM, or when nobody reads stdout any more. The second case covers a crashed agent, which can't stop
// its units any more.
func helperContext() (context.Context, context.CancelFunc) {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	go func() {
		for ctx.Err() == nil {
			fds := []unix.PollFd{{Fd: 1}}
			if _, err := unix.Poll(fds, 1000); err == nil && fds[0].Revents != 0 {
				cancel()
			}
		}
	}()
	return ctx, cancel
}
