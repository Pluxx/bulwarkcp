package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
	"bulwarkcp/internal/sshports"
)

// Reasons to refuse a change, see proto.Error.
const (
	codePortTaken    = "port_taken"
	codeNoAdminKey   = "no_admin_key"
	codeNoOtherAdmin = "no_other_admin"
	codeForeign      = "foreign_setting"
	codePortHigh     = "port_high"
	codeNotRestored  = "not_restored"
)

// sshLook is what is in force, or would be with the files as they are now.
type sshLook struct {
	config   sshdValues
	socket   socketState
	root     string // no, keys or yes
	password bool   // somebody can sign in with a password alone
	blocks   conditional
	admins   []adminLogin
}

func lookAtSSH(ctx context.Context) (l sshLook, err error) {
	if l.config, err = sshdConfig(ctx, ""); err != nil {
		return l, fmt.Errorf("ask the SSH server for its settings: %w", err)
	}
	if l.socket, err = sshSocket(ctx); err != nil {
		return l, err
	}
	accounts, err := serverAdmins()
	if err != nil {
		return l, fmt.Errorf("find the administrators of the server: %w", err)
	}
	l.admins, l.password, l.root, err = adminLogins(ctx, accounts)
	if err != nil {
		return l, err
	}
	if l.root == "" { // no account of that name
		l.root = "no"
	}
	l.password = l.password || l.config.password()
	l.blocks = conditionalSSH()
	return l, nil
}

// unit is what listens for SSH, or nothing for a server that somebody stopped, which then stays stopped. The ports alone don't tell: a
// server that hasn't read its files again listens on another one.
func (l sshLook) unit() string {
	uid, found := sshListener(listeningSSHPorts(l.config, l.socket))
	return l.socket.unit(found && uid == 0)
}

// foreign compares with the panel's own file, if there is one.
func (l sshLook) foreign(own []byte) bool {
	ports := listeningSSHPorts(l.config, l.socket)
	if l.blocks.found || len(ports) != 1 {
		return true
	}
	if own == nil {
		return false
	}
	v := parseSSHLogin(string(own))
	return v.rootLogin() != l.root || v.is("passwordauthentication", "yes") != l.password ||
		len(v["port"]) > 0 && !v.is("port", joinPorts(ports))
}

func parseSSHLogin(text string) sshdValues {
	v := sshdValues{}
	for line := range strings.Lines(text) {
		if key, value := sshdLine(line); key != "" {
			v[key] = append(v[key], value)
		}
	}
	return v
}

func (a *Agent) SSHShow(ctx context.Context, _ ops.SSHShowIn) (out ops.SSHShowOut, err error) {
	out.RootLogin, out.Admins = "no", []ops.AdminKeys{}
	if !exists(exec.Sshd.String()) {
		return out, nil
	}
	overdue := takeBackSSH(ctx)
	if overdue != nil {
		fmt.Fprintln(os.Stderr, "ssh.show:", overdue)
	}
	l, err := lookAtSSH(ctx)
	if err != nil {
		return out, errors.Join(overdue, err)
	}
	own, err := os.ReadFile(render.SSHLoginPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	if out.PendingUntil, err = pendingUntil(); err != nil {
		return out, err
	}
	out.Installed, out.RootLogin, out.PasswordLogin, out.Foreign = true, l.root, l.password || l.blocks.password, l.foreign(own)
	if l.blocks.root {
		out.RootLogin = "yes" // from some addresses, or for some users
	}
	if ports := listeningSSHPorts(l.config, l.socket); len(ports) > 0 {
		out.Port = int(ports[0])
	}
	for _, admin := range l.admins {
		out.Admins = append(out.Admins, ops.AdminKeys{User: admin.name, Keys: admin.keys})
	}
	return out, nil
}

// takeBackSSH spares the lock while nothing is due, which is nearly always. Who has it takes the change back already, and a try can take
// long, so nobody waits for it.
func takeBackSSH(ctx context.Context) error {
	pending, err := readPendingLogin()
	if err != nil || pending == nil || !pending.due() {
		return err
	}
	unlock, err := tryLockSSH()
	if err != nil || unlock == nil {
		return err
	}
	defer unlock()
	_, err = readCurrentLogin(ctx)
	return err
}

// pendingUntil lies in the past while a change is over, but the previous settings aren't back yet.
func pendingUntil() (int64, error) {
	pending, err := readPendingLogin()
	if err != nil || pending == nil {
		return 0, err
	}
	if pending.due() {
		return min(pending.Until, time.Now().Unix()-1), nil
	}
	return pending.Until, nil
}

func (a *Agent) SSHApply(ctx context.Context, in ops.SSHApplyIn) (out ops.SSHApplyOut, err error) {
	if !exists(exec.Sshd.String()) {
		return out, proto.Errorf("not_found", "There is no SSH server.")
	}
	unlock, err := lockSSH(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	waiting, err := readCurrentLogin(ctx)
	if err != nil {
		return out, err
	}
	before, err := lookAtSSH(ctx)
	if err != nil {
		return out, err
	}
	if !keepsSSHPort(in.Port, before, waiting) {
		if err := checkNewSSHPort(in.Port); err != nil {
			return out, err
		}
	}
	next, err := newPendingLogin(in.ConfirmToken, waiting, before)
	if err != nil {
		return out, err
	}
	// The order makes every crash safe: first the timer, then the way back, then the change.
	if err := scheduleSSHRevert(ctx, next.ID); err != nil {
		return out, fmt.Errorf("schedule the automatic way back: %w", err)
	}
	if err := writePendingLogin(&next); err != nil {
		cancelSSHRevert(ctx, next.ID)
		return out, err
	}
	if err := changeSSH(ctx, in, before, &next, waiting); err != nil {
		if ops.ErrorCode(err) != codeNotRestored { // then the timer is the next try
			cancelSSHRevert(context.WithoutCancel(ctx), next.ID)
		}
		return out, err
	}
	if waiting != nil {
		cancelSSHRevert(ctx, waiting.ID)
	}
	return ops.SSHApplyOut{Until: next.Until}, nil
}

// keepsSSHPort is also true for the port that a waiting change would go back to.
func keepsSSHPort(port int, before sshLook, waiting *pendingLogin) bool {
	ports := listeningSSHPorts(before.config, before.socket)
	if waiting != nil {
		ports = slices.Concat(ports, waiting.Ports)
	}
	return slices.Contains(ports, uint16(port))
}

func checkNewSSHPort(port int) error {
	if port >= sshports.FirstHigh {
		return proto.Errorf(codePortHigh, "Choose a port below %d. Any program on the server, also one of a site, can listen on a higher port while the SSH server restarts, and lock you out or pretend to be it.", sshports.FirstHigh)
	}
	if err := checkSSHPort(port); err != nil {
		return err
	}
	rules, err := readPending()
	if err != nil {
		return err
	}
	if rules != nil {
		return proto.Errorf("conflict", "A change of the firewall waits for its confirmation. Confirm it or let it go back first, then change the SSH port.")
	}
	return nil
}

// changeSSH leaves everything as it was when it refuses, and goes back to the confirmed settings when sshd doesn't come along.
func changeSSH(ctx context.Context, in ops.SSHApplyIn, before sshLook, next, waiting *pendingLogin) error {
	var tx fsx.Txn
	after, err := writeSSHLogin(ctx, &tx, in, before)
	if err == nil {
		err = checkSSHLogin(in, before, after)
	}
	if err != nil {
		return refuseSSH(ctx, &tx, next, waiting, err)
	}
	tx.Commit()
	if err = useSSHLogin(ctx, in.Port, next.Unit != ""); err == nil { // not what runs now: an unconfirmed change may have ended it
		return nil
	}
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	if failed := restoreSSH(undo, hostNft, next); failed != nil {
		return errors.Join(failed, err, tryAgain(undo, next)) // the code of the first one counts
	}
	return proto.Errorf("failed", "%v. The previous settings are back.", err)
}

// refuseSSH goes back to the waiting change, or to what is confirmed. The new record keeps the way back until that has worked.
func refuseSSH(ctx context.Context, tx *fsx.Txn, next, waiting *pendingLogin, reason error) error {
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	failed := errors.Join(tx.Rollback(), loadSSH(undo)) // a connection meanwhile may have started sshd with the new file
	if failed == nil {
		failed = writePendingLogin(waiting)
	}
	if failed == nil {
		return reason
	}
	return errors.Join(notRestored(failed), reason, tryAgain(undo, next))
}

// useSSHLogin opens the way for the new port before the server moves there.
func useSSHLogin(ctx context.Context, port int, running bool) error {
	if err := openSSHPort(ctx, hostNft, port); err != nil {
		return err
	}
	if err := syncSSHGuard(ctx); err != nil {
		return err
	}
	if err := loadSSH(ctx); err != nil || !running {
		return err
	}
	return waitForSSH(ctx, []uint16{uint16(port)}, sshStartTries)
}

// writeSSHLogin names the port only if the other files don't: sshd listens on every port that it finds.
func writeSSHLogin(ctx context.Context, tx *fsx.Txn, in ops.SSHApplyIn, before sshLook) (after sshLook, err error) {
	for _, port := range []int{0, in.Port} {
		file, err := render.SSHLogin(port, in.RootLogin, in.PasswordLogin)
		if err != nil {
			return after, err
		}
		if _, err := tx.Write(file.Path, []byte(file.Content), file.Mode, 0); err != nil {
			return after, err
		}
		if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Sshd, Args: []string{"-t"}}); err != nil {
			return after, fmt.Errorf("test the SSH settings: %w", sshdError(err))
		}
		config, err := sshdConfig(ctx, "")
		if err != nil {
			return after, err
		}
		if samePorts(config.ports(), before, in.Port) {
			break
		}
	}
	return lookAtSSH(ctx)
}

// samePorts also accepts a server that somebody lets listen on several ports, as long as this one stays among them.
func samePorts(now []uint16, before sshLook, want int) bool {
	return slices.Equal(now, []uint16{uint16(want)}) || slices.Contains(now, uint16(want)) && slices.Equal(now, before.config.ports())
}

// checkSSHLogin compares what sshd would do now with what was asked for, and makes sure that somebody can still get in.
func checkSSHLogin(in ops.SSHApplyIn, before, after sshLook) error {
	const elsewhere = "Another file of the SSH server decides about %s, for example with a Match block. Change it there first, in /etc/ssh/sshd_config or /etc/ssh/sshd_config.d."
	switch {
	case !samePorts(after.config.ports(), before, in.Port):
		return proto.Errorf(codeForeign, elsewhere, "the port")
	case after.root != in.RootLogin:
		return proto.Errorf(codeForeign, elsewhere, "root")
	case after.password != in.PasswordLogin:
		return proto.Errorf(codeForeign, elsewhere, "passwords")
	}
	isRoot := func(l adminLogin) bool { return l.uid == 0 }
	hasKey := func(l adminLogin) bool { return l.byKey }
	switch {
	case in.RootLogin == "no" && !slices.ContainsFunc(after.admins, func(l adminLogin) bool { return !isRoot(l) }):
		return proto.Errorf(codeNoOtherAdmin, "Only root can manage this server. Create a user who may use sudo and give it an SSH key first.")
	case !in.PasswordLogin && before.password && !slices.ContainsFunc(after.admins, hasKey):
		return proto.Errorf(codeNoAdminKey, "Nobody who can become root could sign in with an SSH key then. Add your key to the server first. A key that works only from certain addresses (from=) doesn't count.")
	case slices.ContainsFunc(before.admins, adminLogin.canSignIn) && !slices.ContainsFunc(after.admins, adminLogin.canSignIn):
		return proto.Errorf(codeNoAdminKey, "Nobody who can become root could sign in over SSH then. Add your key to the server first.")
	}
	return nil
}

func (a *Agent) SSHConfirm(ctx context.Context, in ops.SSHConfirmIn) (out ops.SSHConfirmOut, err error) {
	unlock, err := lockSSH(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	pending, err := readCurrentLogin(ctx)
	if err != nil {
		return out, err
	}
	if pending == nil {
		if last, err := readLoginRecord(sshConfirmed); err == nil && last != nil && last.accepts(in.ConfirmToken) {
			return out, nil // the answer to the first confirmation got lost
		}
		return out, proto.Errorf("not_found", "no SSH change waits for a confirmation; it goes back after %.0f seconds", sshRevert.Seconds())
	}
	if !pending.accepts(in.ConfirmToken) {
		return out, proto.Errorf("denied", "this token does not belong to the last change of the SSH settings")
	}
	if err := settleSSHPorts(ctx, hostNft); err != nil { // while the way back is still there
		return out, err
	}
	if err := os.Rename(sshPending, sshConfirmed); err != nil { //nolint:forbidigo // in a folder that only root can change
		return out, fmt.Errorf("keep the SSH settings: %w", err)
	}
	cancelSSHRevert(ctx, pending.ID)
	if err := syncSSHGuard(ctx); err != nil { // too much is closed at worst, until the next change of a site
		fmt.Fprintln(os.Stderr, "ssh.confirm:", err)
	}
	return out, nil
}
