package server

import (
	"context"
	"errors"
	"fmt"
	"os/user"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/sshlogin"
)

const shellKeysFile = sshDir + "/shell_keys"

// setupShellAccount creates the account that all sites share for SSH. It has no password, and instead of a shell the
// login of the panel. An optional feature must not stop an update, so a problem is only printed.
func setupShellAccount(ctx context.Context) error {
	_, err := user.Lookup(sshlogin.Account)
	if errors.As(err, new(user.UnknownUserError)) {
		_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Useradd, Args: []string{
			"--system", "--user-group", "--no-create-home", "--home-dir", sshlogin.Home, "--shell", sshlogin.Program,
			"--comment", "SSH for sites of BulwarkCP", sshlogin.Account,
		}})
	}
	if err == nil {
		_, err = sshlogin.LookupAccount()
	}
	if err != nil {
		fmt.Printf("SSH for sites can't be used: %v\n", err)
	}
	return ctx.Err()
}

// SiteShellKeys only limits who reaches the login. The panel looks a key up again each time, so a stale list opens nothing.
func (a *Agent) SiteShellKeys(ctx context.Context, in ops.SiteShellKeysIn) (out ops.SiteShellKeysOut, err error) {
	unlock, err := a.locks.lock(ctx, "ssh:shell-keys")
	if err != nil {
		return out, err
	}
	defer unlock()
	var tx fsx.Txn
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	if len(in.Keys) == 0 {
		_, err = tx.Remove(shellKeysFile)
	} else {
		err = writeShellKeys(&tx, in.Keys)
	}
	if err != nil {
		return out, err
	}
	tx.Commit()
	return out, nil
}

// writeShellKeys lets only the account read the file: sshd opens it with the account's rights, and sites have no business there.
func writeShellKeys(tx *fsx.Txn, keys []string) error {
	account, err := sshlogin.LookupAccount()
	if errors.As(err, new(user.UnknownUserError)) {
		return proto.Errorf("conflict", "the account %s is missing; run \"dpkg-reconfigure bulwarkcp\"", sshlogin.Account)
	}
	if err != nil {
		return proto.Errorf("conflict", "%v; rename it, then run \"dpkg-reconfigure bulwarkcp\"", err)
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return err
	}
	if err := ensureConfigDir(sshDir); err != nil {
		return err
	}
	_, err = tx.Write(shellKeysFile, []byte(shellKeyLines(keys)), 0o640, gid)
	return err
}

func shellKeyLines(keys []string) string {
	var text strings.Builder
	for _, key := range keys {
		text.WriteString("restrict,pty " + strings.TrimSpace(key) + "\n")
	}
	return text.String()
}
