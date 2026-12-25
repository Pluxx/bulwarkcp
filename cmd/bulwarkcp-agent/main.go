// Command bulwarkcp-agent is the only part of BulwarkCP that runs as root.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/server"
	_ "bulwarkcp/internal/lowmem"
)

const (
	socketDir = "/run/bulwarkcp" // also of the sockets of packs
	socket    = socketDir + "/agent.sock"
	auditLog  = "/var/log/bulwarkcp/audit.log"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "bulwarkcp-agent:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: bulwarkcp-agent serve | setup | version")
	}
	switch args[0] {
	case "serve":
		return serve()
	case "version":
		fmt.Println(version)
		return nil
	}
	if helper, ok := server.Helpers[args[0]]; ok {
		return helper(args[1:])
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func serve() error {
	feedWatchdog(os.Getenv)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	panel, err := user.Lookup("bulwarkcp")
	if err != nil {
		return err
	}
	uid, err := strconv.ParseUint(panel.Uid, 10, 32)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(panel.Gid)
	if err != nil {
		return err
	}
	audit := &auditFile{path: auditLog, max: auditMax, journal: os.Stderr, pace: overflowPace}
	if err := audit.check(); err != nil { // no work without a record
		return fmt.Errorf("open the log: %w", err)
	}

	if err := openSocketDir(gid); err != nil {
		return fmt.Errorf("prepare %s: %w", socketDir, err)
	}
	_ = os.Remove(socket)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	if err := os.Chown(socket, int(uid), 0); err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(audit, nil))
	agent := &server.Agent{Version: version}
	go func() {
		if err := agent.FitDatabaseMemory(ctx); err != nil {
			logger.Error("fit the memory of the database servers", "error", err.Error())
		}
	}()
	go func() {
		if err := agent.RefreshAddresses(exec.WithLifetime(ctx)); err != nil && ctx.Err() == nil {
			logger.Error("bring packs and CrowdSec in line with the addresses of this server", "error", err.Error())
		}
	}()
	return server.Serve(ctx, l, agent, uint32(uid), logger)
}

// openSocketDir lets only the panel's user in. The folder may be there already, for the sockets of packs or from an older version.
func openSocketDir(gid int) error {
	if err := os.MkdirAll(socketDir, 0o750); err != nil {
		return err
	}
	return errors.Join(os.Chown(socketDir, 0, gid), os.Chmod(socketDir, 0o750))
}
