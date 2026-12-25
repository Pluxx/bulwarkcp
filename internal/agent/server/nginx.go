package server

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/proto"
)

const reloadTimeout = 10 * time.Second

// testNginx takes the vhost that somebody changes, or "", see nginxError.
func testNginx(ctx context.Context, own string) error {
	_, err := exec.Host(ctx, exec.Cmd{Bin: exec.Nginx, Args: []string{"-t", "-q"}})
	var failed *exec.Error
	if errors.As(err, &failed) {
		return proto.Errorf("failed", "nginx does not accept the config: %s", nginxError(failed.Output, own))
	}
	return err
}

// activateNginx tests first, so a broken config never reaches the running server.
func activateNginx(ctx context.Context, restart bool) error {
	if err := testNginx(ctx, ""); err != nil {
		return err
	}
	return loadNginx(ctx, restart)
}

// loadNginx makes nginx read its config. It needs a restart when a port moves between loopback and all addresses: a
// reload would open the new socket while the old one is still in use, and that fails.
func loadNginx(ctx context.Context, restart bool) error {
	state, err := unitProperties(ctx, "nginx.service", "ActiveState", "MainPID")
	if err != nil {
		return err
	}
	if restart || state["ActiveState"] != "active" {
		return systemctl(ctx, "restart", "nginx.service")
	}
	old := nginxWorkers(state["MainPID"])
	if err := systemctl(ctx, "reload", "nginx.service"); err != nil {
		return err
	}
	return waitForReload(ctx, state["MainPID"], old)
}

// waitForReload returns when no old worker accepts requests any more. nginx only logs a failed reload and goes on with
// its old workers, so waiting is also the way to notice that.
func waitForReload(ctx context.Context, master string, old []string) error {
	deadline := time.Now().Add(reloadTimeout)
	for {
		current := nginxWorkers(master)
		isOld := func(pid string) bool { return slices.Contains(old, pid) }
		if len(current) > 0 && !slices.ContainsFunc(current, isOld) {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("nginx did not load the new config; see its error log")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(startPoll / 4):
		}
	}
}

// nginxWorkers lists the workers that accept requests.
func nginxWorkers(master string) []string {
	children, _ := os.ReadFile("/proc/" + master + "/task/" + master + "/children")
	return slices.DeleteFunc(strings.Fields(string(children)), func(pid string) bool {
		title, err := os.ReadFile("/proc/" + pid + "/cmdline")
		return err != nil || !strings.HasPrefix(string(title), "nginx: worker process") || strings.Contains(string(title), "shutting down")
	})
}
