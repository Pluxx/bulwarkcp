package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/render"
)

// The state between firewall.apply and firewall.confirm lives in files, because it has to survive a crash of the agent:
//
//	rules.nft     the confirmed rules, loaded at boot by bulwarkcp-firewall.service; missing before the first confirm
//	pending.json  who may confirm the rules that are loaded now; exists only until confirm or revert
//
// A systemd timer reverts to rules.nft, so nothing depends on the agent once the timer runs.
const (
	firewallDir     = "/etc/bulwarkcp/firewall"
	firewallRules   = firewallDir + "/rules.nft"
	firewallPending = firewallDir + "/pending.json"
	firewallLock    = firewallDir + "/lock"
	revertUnit      = "bulwarkcp-firewall-revert-"
	revertAfter     = 60 * time.Second
)

type pendingRules struct {
	ID        string `json:"id"`
	TokenHash string `json:"token_sha256"`
	// Boot is the boot ID: after a restart the confirmed rules are loaded and nothing is pending.
	Boot  string `json:"boot"`
	Rules string `json:"rules"`
}

func init() {
	Helpers["firewall-revert"] = func(args []string) error {
		if len(args) != 1 {
			return errors.New("usage: firewall-revert <id>")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return revertFirewall(ctx, directNft, args[0])
	}
	// The stored rules name the SSH ports of the day they were confirmed. This adds today's.
	Helpers["firewall-ssh"] = func([]string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return addSSHPorts(ctx, directNft)
	}
	Helpers["firewall-again"] = func([]string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return loadFirewallAgain(ctx, directNft, unitEnabled(ctx))
	}
}

func unitEnabled(ctx context.Context) func(unit string) bool {
	return func(unit string) bool {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"is-enabled", "--quiet", unit}})
		return err == nil
	}
}

// nftRunner runs nft with a script on stdin: through a unit in the agent, directly in a helper.
type nftRunner func(ctx context.Context, script string, args ...string) (string, error)

func hostNft(ctx context.Context, script string, args ...string) (string, error) {
	return exec.Host(ctx, exec.Cmd{Bin: exec.Nft, Args: args, Stdin: strings.NewReader(script)},
		"CapabilityBoundingSet=CAP_NET_ADMIN", "NoNewPrivileges=yes", "ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes")
}

func directNft(ctx context.Context, script string, args ...string) (string, error) {
	return exec.Run(ctx, exec.Cmd{Bin: exec.Nft, Args: args, Stdin: strings.NewReader(script)})
}

// lockFirewall also excludes the revert helper, which is another process.
func lockFirewall() (unlock func(), err error) {
	if err := os.MkdirAll(firewallDir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(firewallLock, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

func bootID() (string, error) {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id)), err
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (p pendingRules) accepts(token string) bool {
	return subtle.ConstantTimeCompare([]byte(p.TokenHash), []byte(tokenHash(token))) == 1
}

func newPending(token, rules string) (pendingRules, error) {
	id := make([]byte, 8)
	_, _ = rand.Read(id) // never fails
	boot, err := bootID()
	return pendingRules{ID: hex.EncodeToString(id), TokenHash: tokenHash(token), Boot: boot, Rules: rules}, err
}

// readPending returns nil when nothing waits for a confirmation.
func readPending() (*pendingRules, error) {
	data, err := os.ReadFile(firewallPending)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p pendingRules
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", firewallPending, err)
	}
	boot, err := bootID()
	if err != nil || p.Boot != boot {
		return nil, err
	}
	return &p, nil
}

func writePending(p pendingRules) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return fsx.WriteFile(firewallPending, data, 0o600, 0)
}

// scheduleRevert starts the timer that outlives the agent.
func scheduleRevert(ctx context.Context, id string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.SystemdRun, Args: []string{
		"--quiet", "--collect", "--unit=" + revertUnit + id, "--on-active=" + revertAfter.String(), "--timer-property=AccuracySec=1s",
		"--", self, "firewall-revert", id,
	}})
	return err
}

func cancelRevert(ctx context.Context, id string) {
	// A timer that stays is harmless: it finds nothing pending under its ID.
	_, _ = exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"stop", "--", revertUnit + id + ".timer"}})
}

// revertFirewall does nothing when the rules with this ID were confirmed or replaced.
func revertFirewall(ctx context.Context, nft nftRunner, id string) error {
	unlock, err := lockFirewall()
	if err != nil {
		return err
	}
	defer unlock()
	pending, err := readPending()
	if err != nil {
		return err
	}
	if pending == nil || pending.ID != id {
		return nil
	}
	return restoreConfirmed(ctx, nft)
}

// loadFirewallAgain is for the moment after nftables.service has cleared all tables. Rules on trial stay on trial: with the confirmed ones
// a person would test something else than what they confirm.
func loadFirewallAgain(ctx context.Context, nft nftRunner, enabled func(unit string) bool) error {
	unlock, err := lockFirewall()
	if err != nil {
		return err
	}
	defer unlock()
	return firewallAgain(ctx, nft, enabled)
}

func firewallAgain(ctx context.Context, nft nftRunner, enabled func(unit string) bool) error {
	pending, err := readPending()
	switch {
	case err != nil:
	case pending != nil:
		_, err = nft(ctx, pending.Rules, "-f", "-")
	case enabled(render.FirewallUnit):
		if err = loadIfThere(ctx, nft, firewallRules); err == nil {
			err = addSSHPorts(ctx, nft)
		}
	}
	if enabled(render.BlocksUnit) {
		err = errors.Join(err, loadIfThere(ctx, nft, blocksFile))
	}
	return errors.Join(err, followFirewall(ctx, nft))
}

func loadIfThere(ctx context.Context, nft nftRunner, file string) error {
	rules, err := os.ReadFile(file)
	if err != nil {
		return ignoreMissing(err)
	}
	_, err = nft(ctx, string(rules), "-f", "-")
	return err
}

// restoreConfirmed loads the confirmed rules, or removes the table when there are none. The caller holds the lock.
func restoreConfirmed(ctx context.Context, nft nftRunner) error {
	rules, err := os.ReadFile(firewallRules)
	confirmed := err == nil
	if errors.Is(err, fs.ErrNotExist) {
		rules, err = []byte(removeTable), nil
	}
	if err != nil {
		return err
	}
	if _, err := nft(ctx, string(rules)+vpnFollows(confirmed), "-f", "-"); err != nil {
		return fmt.Errorf("restore the confirmed firewall rules: %w", err)
	}
	// The pending rules are gone now, whatever happens next.
	if err = os.Remove(firewallPending); confirmed {
		err = errors.Join(err, addSSHPorts(ctx, nft))
	}
	return err
}
