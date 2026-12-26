package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

// A change of the SSH sign-in is in force at once, and login-pending.json knows the way back. It is taken back by a timer of systemd,
// so nothing depends on the agent, or by a unit when the server starts.
const (
	sshPending    = sshDir + "/login-pending.json"   // also in ssh-revert-service.tmpl
	sshConfirmed  = sshDir + "/login-confirmed.json" // the record of the last change that somebody kept
	sshLock       = sshDir + "/login.lock"
	sshRevertUnit = "bulwarkcp-ssh-revert-"
	sshRevert     = 2 * time.Minute
	sshRetry      = 30 * time.Second // also in ssh-revert-service.tmpl
)

type pendingLogin struct {
	ID        string `json:"id"`
	TokenHash string `json:"token_sha256"`
	Until     int64  `json:"until"`
	Boot      string `json:"boot"`
	// Previous is the content of the confirmed file, nil when there was none.
	Previous *string `json:"previous"`
	// Ports of the confirmed settings stay open in the firewall while the change waits.
	Ports []uint16 `json:"ports"`
	// Unit held these ports. It is empty for a server that somebody had stopped.
	Unit string `json:"unit"`
}

// due is a change whose time is over, also because the server has restarted.
func (p *pendingLogin) due() bool {
	boot, err := bootID()
	return time.Now().Unix() > p.Until || err == nil && p.Boot != boot
}

func (p *pendingLogin) accepts(token string) bool {
	return pendingRules{TokenHash: p.TokenHash}.accepts(token)
}

func init() {
	Helpers["ssh-revert"] = func(args []string) error {
		if len(args) > 1 {
			return errors.New("usage: ssh-revert [id]")
		}
		ctx, cancel := context.WithTimeout(context.Background(), undoTimeout)
		defer cancel()
		id := ""
		if len(args) == 1 {
			id = args[0]
		}
		return revertSSH(ctx, directNft, id)
	}
}

// lockSSH also excludes the revert helper. Whoever needs the lock of the firewall as well takes this one first.
func lockSSH(ctx context.Context) (unlock func(), err error) {
	for {
		if unlock, err = tryLockSSH(); err != nil || unlock != nil {
			return unlock, err
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("the SSH settings are still being changed: %w", ctx.Err())
		case <-time.After(startPoll):
		}
	}
}

// tryLockSSH returns nil without an error while somebody else has the lock.
func tryLockSSH() (unlock func(), err error) {
	if err := ensureConfigDir(sshDir); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(sshLock, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return func() { f.Close() }, nil
	}
	f.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EINTR) {
		return nil, nil
	}
	return nil, fmt.Errorf("lock the SSH settings: %w", err)
}

// newPendingLogin goes back to what was confirmed last, also when it replaces a change that still waits.
func newPendingLogin(token string, waiting *pendingLogin, before sshLook) (pendingLogin, error) {
	base, err := newPending(token, "")
	if err != nil {
		return pendingLogin{}, err
	}
	p := pendingLogin{ID: base.ID, TokenHash: base.TokenHash, Until: time.Now().Add(sshRevert).Unix(), Boot: base.Boot}
	if waiting != nil {
		p.Previous, p.Ports, p.Unit = waiting.Previous, waiting.Ports, waiting.Unit
		return p, nil
	}
	p.Ports, p.Unit = listeningSSHPorts(before.config, before.socket), before.unit()
	content, err := os.ReadFile(render.SSHLoginPath)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	text := string(content)
	p.Previous = &text
	return p, nil
}

// readPendingLogin returns nil when nothing waits for a confirmation.
func readPendingLogin() (*pendingLogin, error) { return readLoginRecord(sshPending) }

func readLoginRecord(file string) (*pendingLogin, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := new(pendingLogin)
	if err := json.Unmarshal(data, p); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return p, nil
}

func writePendingLogin(p *pendingLogin) error {
	if p == nil {
		return removePendingLogin()
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return fsx.WriteFile(sshPending, data, 0o600, 0)
}

func removePendingLogin() error {
	if err := os.Remove(sshPending); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func scheduleSSHRevert(ctx context.Context, id string) error {
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.SystemdRun, Args: []string{
		"--quiet", "--collect", "--unit=" + sshRevertUnit + id, "--on-active=" + sshRevert.String(), "--timer-property=AccuracySec=1s",
		"--property=Restart=on-failure", "--property=RestartSec=" + sshRetry.String(),
		"--", exec.Self.String(), "ssh-revert", id,
	}})
	return err
}

func cancelSSHRevert(ctx context.Context, id string) {
	// A timer that stays is harmless: it finds nothing pending under its ID.
	_, _ = exec.Run(ctx, exec.Cmd{Bin: exec.Systemctl, Args: []string{"stop", "--", sshRevertUnit + id + ".timer"}})
}

// tryAgain is for a change that nobody can confirm, because it has failed: its way back doesn't wait for the timer.
func tryAgain(ctx context.Context, p *pendingLogin) error {
	p.Until = time.Now().Unix() - 1
	return errors.Join(writePendingLogin(p), systemctl(ctx, "start", "--no-block", sshRevertUnit+p.ID+".service"))
}

// revertSSH does nothing when the change with this ID was confirmed or replaced. Without an ID it takes back what is due, after a restart.
func revertSSH(ctx context.Context, nft nftRunner, id string) error {
	unlock, err := lockSSH(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	pending, err := readPendingLogin()
	if err != nil {
		return err
	}
	if pending == nil || id != "" && pending.ID != id || id == "" && !pending.due() {
		return nil
	}
	return restoreSSH(ctx, nft, pending)
}

// readCurrentLogin takes back a change whose time is over, in case its timer couldn't, and returns one that still waits. The caller holds
// the lock.
func readCurrentLogin(ctx context.Context) (*pendingLogin, error) {
	pending, err := readPendingLogin()
	if err != nil || pending == nil || !pending.due() {
		return pending, err
	}
	return nil, restoreSSH(ctx, hostNft, pending)
}

// restoreSSH brings the confirmed settings back. The caller holds the lock. The record stays until a server answers on the old port, so
// that the next try does all of it again.
func restoreSSH(ctx context.Context, nft nftRunner, p *pendingLogin) error {
	err := restoreSSHFile(p.Previous)
	if err == nil {
		err = bringSSHBack(ctx, p)
	}
	if err == nil {
		err = settleSSHPorts(ctx, nft)
	}
	if err == nil {
		err = removePendingLogin()
	}
	if err != nil {
		return notRestored(err)
	}
	if err := syncSSHGuard(ctx); err != nil { // last, because the record counts there. Too much is closed at worst.
		fmt.Fprintln(os.Stderr, "way back for SSH:", err)
	}
	return nil
}

func notRestored(err error) error {
	return proto.Errorf(codeNotRestored, "The previous SSH settings aren't back yet: %v. The panel tries again every %.0f seconds.", err, sshRetry.Seconds())
}

// bringSSHBack also starts a server that the change has ended: one that can't listen on its port gives up, and systemd leaves it so.
func bringSSHBack(ctx context.Context, p *pendingLogin) error {
	loaded := loadSSH(ctx)
	if p.Unit == "" {
		return loaded
	}
	if waitForSSH(ctx, p.Ports, sshReloadTries) == nil {
		return loaded
	}
	_ = systemctl(ctx, "reset-failed", render.SSHSocket, render.SSHService)
	started := errors.Join(systemctl(ctx, "daemon-reload"), systemctl(ctx, "restart", p.Unit)) // a stopped socket still has the port of the change
	return errors.Join(started, waitForSSH(ctx, p.Ports, sshStartTries))
}

func restoreSSHFile(previous *string) error {
	if previous != nil {
		return fsx.WriteFile(render.SSHLoginPath, []byte(*previous), 0o644, 0)
	}
	if err := os.Remove(render.SSHLoginPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// loadSSH makes a running SSH server read its settings. Connections stay: they are processes of their own, which systemd leaves alone.
func loadSSH(ctx context.Context) error {
	config, err := sshdConfig(ctx, "")
	if err != nil {
		return err
	}
	socket, err := sshSocket(ctx)
	if err != nil {
		return err
	}
	if !socket.active || slices.Equal(config.ports(), socket.ports) {
		return systemctl(ctx, "try-reload-or-restart", render.SSHService)
	}
	// A generator of Ubuntu writes the ports of sshd into the socket. A server that was started by it starts again with it.
	_ = systemctl(ctx, "reset-failed", render.SSHSocket, render.SSHService) // systemd gives up on what starts often
	if err := systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	return systemctl(ctx, "restart", render.SSHSocket)
}

// setupSSHRevert installs what takes back an unconfirmed change when the server starts.
func setupSSHRevert(ctx context.Context) error {
	files, err := render.SSHRevert()
	if err != nil {
		return err
	}
	var tx fsx.Txn
	for _, f := range files {
		if _, err := tx.Write(f.Path, []byte(f.Content), f.Mode, 0); err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}
	if !tx.Dirty {
		return nil
	}
	if err := errors.Join(systemctl(ctx, "daemon-reload"), systemctl(ctx, "enable", render.SSHRevertUnit)); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	return nil
}
