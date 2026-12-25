// Command bulwarkcp-api serves the UI and the HTTP API. It runs without privileges.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/net/netutil"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/languages"
	"bulwarkcp/internal/localguard"
	_ "bulwarkcp/internal/lowmem"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/wake"
	"bulwarkcp/internal/webui"
)

const (
	maxConnections = 256 // per listener
	proxySocket    = "/run/bulwarkcp-api/api.sock"
	proxyGroup     = "bulwarkcp-web" // nginx's user is a member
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
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	wakeups, err := wake.Listen(ctx, wake.API)
	if err != nil {
		return err
	}
	hub := &events.Hub{Store: st}
	go func() {
		if err := hub.Run(ctx, wakeups); err != nil {
			log.Error("live events", "error", err)
			stop()
		}
	}()

	s := &api.Server{Store: st, Box: box, Auth: &auth.Passkeys{Service: &auth.Service{Store: st, Box: box}}, Agent: &ops.Client{Socket: "/run/bulwarkcp/agent.sock"}, Hub: hub, Log: log, Version: version}
	srv := &http.Server{
		Handler: s.Handler(webui.Handler(func(ctx context.Context) []string { return languages.Enabled(ctx, st) })), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute,
		MaxHeaderBytes: 32 << 10, ConnContext: api.TrustProxy, BaseContext: func(net.Listener) context.Context { return ctx },
	}
	tcp, err := panelListener()
	if err != nil {
		return err
	}
	unix, err := proxyListener()
	if err != nil {
		return err
	}
	failed := make(chan error, 2)
	for _, l := range []net.Listener{netutil.LimitListener(localguard.Listen(tcp, log), maxConnections), netutil.LimitListener(unix, maxConnections)} {
		go func() { failed <- srv.Serve(l) }()
	}
	logins := make(chan struct{})
	go func() {
		defer close(logins)
		serveSSH(ctx, s)
	}()
	if err := ready(); err != nil {
		return err
	}
	log.Info("listening", "address", listen, "version", version)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	grace, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(grace); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	select { // so that people with an open shell read why it ends
	case <-logins:
	case <-grace.Done():
	}
	return nil
}

// ready tells systemd that the database is migrated and the sockets are open.
func ready() error {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return nil
	}
	conn, err := net.Dial("unixgram", socket) //nolint:gosec // systemd sets it
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte("READY=1"))
	return err
}

func proxyListener() (net.Listener, error) {
	_ = os.Remove(proxySocket)
	l, err := net.Listen("unix", proxySocket)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(proxySocket, 0o600); err != nil {
		return nil, err
	}
	g, err := user.LookupGroup(proxyGroup)
	if err != nil {
		return l, nil //nolint:nilerr // no nginx integration: nobody else needs the socket
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return nil, err
	}
	return l, errors.Join(os.Chown(proxySocket, -1, gid), os.Chmod(proxySocket, 0o660))
}
