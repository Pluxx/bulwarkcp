// bcp-ask asks another coding agent of the same workspace, see ADR 053.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"bulwarkcp/internal/coding/ask"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	room, err := ask.Here()
	if err == nil {
		err = ask.Run(ctx, room, os.Args[1:], os.Stdin, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1) //nolint:gocritic // nothing is left to stop
	}
}
