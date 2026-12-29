// Command bulwarkcp-worker runs jobs and scheduled work. It runs without privileges.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/acme/issuer"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/dnszone/provider"
	"bulwarkcp/internal/jobs"
	_ "bulwarkcp/internal/lowmem"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/wake"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	box, err := secrets.Load("")
	if err != nil {
		return err
	}
	st, err := store.Open("/var/lib/bulwarkcp/panel.db")
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.WaitMigrated(ctx); err != nil {
		return err
	}
	wakeups, err := wake.Listen(ctx, wake.Worker)
	if err != nil {
		return err
	}
	deps := &jobs.Deps{Store: st, Box: box, Agent: &ops.Client{Socket: "/run/bulwarkcp/agent.sock"}, Log: log}
	jobs.OpenDNS = provider.Open
	jobs.ACME = issuer.Issuer{ChallengeDir: acme.ChallengeDir}
	log.Info("started", "version", version)
	go jobs.RunSchedule(ctx, deps)
	return (&jobs.Worker{Deps: deps}).Run(ctx, wakeups)
}
