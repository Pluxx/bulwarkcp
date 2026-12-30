package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/sshlogin"
	"bulwarkcp/internal/store/db"
)

const (
	maxSSHConnections   = 64
	maxSSHShells        = 24
	maxSSHShellsPerSite = 3
	sshLoginsPerMinute  = 20 // of one key: each one is in the audit log
	sshHelloTimeout     = 10 * time.Second
	sshFarewell         = 5 * time.Second

	maxShellKeysPerSite = 10
	maxShellKeys        = 5000      // as in ops.yaml
	maxShellKeyBytes    = 1500      // RSA with 8192 bits fits
	maxShellKeysBytes   = 900 << 10 // of all, so that they fit into one message to the agent
)

// sshShells counts the open shells. They have limits of their own, so that customers can't use up the terminals in the browser.
type sshShells struct {
	mu     sync.Mutex
	total  int
	bySite map[int64]int
	logins limiter
	beat   time.Duration // for tests; 0: heartbeat
}

func (l *sshShells) every() time.Duration {
	if l.beat > 0 {
		return l.beat
	}
	return heartbeat
}

func (l *sshShells) enter(siteID int64, perSite, all int, full string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.bySite[siteID] >= perSite || l.total >= all {
		return problem(http.StatusTooManyRequests, "too_many", "%s", full)
	}
	if l.bySite == nil {
		l.bySite = map[int64]int{}
	}
	l.total++
	l.bySite[siteID]++
	return nil
}

func (l *sshShells) leave(siteID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.total--
	if l.bySite[siteID]--; l.bySite[siteID] == 0 {
		delete(l.bySite, siteID)
	}
}

// mayAddShellKey checks what only a key for a shell needs. AddSSHKey asks for the confirmation, as for every key.
func (s *Server) mayAddShellKey(ctx context.Context, line string) error {
	p := who(ctx)
	switch {
	case p.Customer != nil && p.Customer.Shell == 0:
		return problem(http.StatusForbidden, "customer_limit", "Your account doesn't include SSH. Ask your administrator.")
	case !features.Enabled(ctx, s.Store, "ssh"):
		return problem(http.StatusForbidden, "feature_off", "SSH for sites is switched off. An owner can switch it on under Settings, Features.")
	case len(line) > maxShellKeyBytes:
		return badInput("public_key", "This key is too long for a shell; use an Ed25519 key.")
	}
	return nil
}

// errKeyInUse doesn't say how the key is used, which would tell about the sites of others.
var errKeyInUse = badInput("public_key", "This key is in use elsewhere. A shell needs a key of its own; make a new one with ssh-keygen.")

// checkShellKey runs after the key was stored, within the same transaction. The key alone decides which site it opens.
func checkShellKey(ctx context.Context, q *db.Queries, siteID int64, line string) error {
	rows, err := q.FindShellKeys(ctx, line)
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return errKeyInUse
	}
	// Public keys are no secret. Somebody who signs in with this one for their own site must not land in the site of another.
	holders, err := q.SitesWithKey(ctx, line)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(holders, func(site int64) bool { return !who(ctx).CanSite(site) }) {
		return errKeyInUse
	}
	if rows[0].Barred > 0 {
		return problem(http.StatusConflict, "conflict", "A customer of this site may not use SSH, so no key can open a shell here. Allow it for the customer first.")
	}
	all, err := q.ListShellKeys(ctx)
	if err != nil {
		return err
	}
	size := 0
	for _, key := range all {
		size += len(key)
	}
	if len(all) > maxShellKeys || size > maxShellKeysBytes {
		return badInput("public_key", "The server has too many keys for shells. Remove some first.")
	}
	own, err := q.ListSshKeys(ctx, siteID)
	if err != nil {
		return err
	}
	shells := 0
	for _, key := range own {
		shells += int(key.Shell)
	}
	if shells > maxShellKeysPerSite {
		return badInput("public_key", "A site can have at most %d keys for a shell.", maxShellKeysPerSite)
	}
	return nil
}

// shellSite returns the site that a key opens now. It is asked again while the shell is open.
func (s *Server) shellSite(ctx context.Context, line string) (db.FindShellKeysRow, error) {
	none := db.FindShellKeysRow{}
	if !features.Enabled(ctx, s.Store, "ssh") {
		return none, problem(http.StatusForbidden, "feature_off", "SSH for sites is switched off.")
	}
	rows, err := s.Store.FindShellKeys(ctx, line)
	if err != nil {
		return none, err
	}
	if len(rows) != 1 {
		return none, problem(http.StatusForbidden, "forbidden", "This key doesn't open a shell any more.")
	}
	key := rows[0]
	switch {
	case key.State == "suspended":
		return key, problem(http.StatusConflict, "conflict", "This site is suspended.")
	case key.State == "trashed":
		return key, problem(http.StatusConflict, "conflict", "This site was deleted.")
	case key.Barred > 0:
		return key, problem(http.StatusForbidden, "forbidden", "SSH is not allowed for this site.")
	}
	return key, nil
}

// ServeSSH answers the logins that sshd starts, until ctx ends and all of them are told. allowed looks at the process at the
// other end.
func (s *Server) ServeSSH(ctx context.Context, l *net.UnixListener, allowed func(*net.UnixConn) bool) {
	defer context.AfterFunc(ctx, func() { _ = l.Close() })()
	places := make(chan struct{}, maxSSHConnections)
	var open sync.WaitGroup
	defer open.Wait()
	for {
		conn, err := l.AcceptUnix()
		if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // such as too many open files
			s.Log.Error("accept an SSH login", "error", err)
			time.Sleep(time.Second)
			continue
		}
		if !allowed(conn) {
			_ = conn.Close()
			continue
		}
		select {
		case places <- struct{}{}:
			open.Go(func() {
				defer func() { <-places }()
				s.sshLogin(ctx, conn)
			})
		default:
			_ = conn.Close()
		}
	}
}

func (s *Server) sshLogin(ctx context.Context, conn *net.UnixConn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(sshHelloTimeout))
	var hello sshlogin.Hello
	kind, content, err := sshlogin.Read(conn, make([]byte, sshlogin.MaxContent))
	if err != nil || kind != sshlogin.KindHello || json.Unmarshal(content, &hello) != nil {
		return
	}
	if hello.Command {
		s.sshCommand(ctx, conn, hello)
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	shell, err := s.openSSHShell(ctx, conn, hello)
	if err != nil {
		farewell(conn, s.sshRefusal(err))
		return
	}
	defer s.ssh.leave(shell.key.SiteID)
	defer func() {
		if ctx.Err() != nil { // systemd ends all shells with the panel
			_ = shell.device.Close()
			return
		}
		s.endShell(shell.device, shell.number, shell.actor())
	}()
	defer conn.Close() // the person needn't wait for the end of the programs
	if reason, intact := s.runSSHShell(ctx, shell); intact {
		farewell(conn, reason)
	}
}

func farewell(conn *net.UnixConn, reason string) {
	_ = conn.SetWriteDeadline(time.Now().Add(sshFarewell))
	_ = sshlogin.Write(conn, sshlogin.KindEnd, []byte(reason))
}

// sshRefusal is what the person reads. Details of other errors are only in the log.
func (s *Server) sshRefusal(err error) string {
	if p := new(Problem); errors.As(err, &p) {
		return p.Message
	}
	s.Log.Error("SSH for a site", "error", err)
	return "The shell could not be opened. The details are in the panel's log."
}

type sshShell struct {
	conn   *net.UnixConn
	line   string // the public key
	key    db.FindShellKeysRow
	device *os.File
	number int // of the other end
	used   atomic.Int64
}

func (sh *sshShell) actor() string { return "SSH key " + sh.key.Name }
func (sh *sshShell) touch()        { sh.used.Store(time.Now().Unix()) }

func (s *Server) openSSHShell(ctx context.Context, conn *net.UnixConn, hello sshlogin.Hello) (*sshShell, error) {
	line, fingerprint, err := parseSSHKey(hello.Key)
	if err != nil {
		return nil, problem(http.StatusForbidden, "forbidden", "This key doesn't open a shell.")
	}
	key, err := s.shellSite(ctx, line)
	if key.ID == 0 {
		return nil, err
	}
	if !s.ssh.logins.allow(strconv.FormatInt(key.ID, 10), sshLoginsPerMinute) {
		return nil, problem(http.StatusTooManyRequests, "too_many", "Too many logins. Wait a minute.")
	}
	shell := &sshShell{conn: conn, line: line, key: key}
	if err == nil {
		err = s.startSSHShell(ctx, shell, hello.Size)
	}
	s.auditSSH(ctx, "OpenSSHShell", shell.actor(), key, hello.IP, map[string]string{"fingerprint": fingerprint}, err)
	return shell, err
}

func (s *Server) startSSHShell(ctx context.Context, shell *sshShell, size sshlogin.Size) (err error) {
	siteID := shell.key.SiteID
	if err := s.ssh.enter(siteID, maxSSHShellsPerSite, maxSSHShells, "Too many shells are open. Close one first."); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			s.ssh.leave(siteID)
		}
	}()
	if shell.device, shell.number, err = openDevice(); err != nil {
		return err
	}
	if err = resize(shell.device, possibleSize(size)); err == nil {
		// Without the cancellation: a shell that starts while the panel stops has to be ended, not forgotten.
		_, err = s.Agent.SiteTerminal(ops.WithActor(context.WithoutCancel(ctx), shell.actor()), ops.SiteTerminalIn{Name: shell.key.Site, Terminal: shell.number})
	}
	if err != nil {
		s.endShell(shell.device, shell.number, shell.actor())
		return err
	}
	shell.touch()
	return nil
}

func possibleSize(size sshlogin.Size) apigen.TerminalSize {
	if size.Cols <= 0 || size.Rows <= 0 {
		return apigen.TerminalSize{Cols: 80, Rows: 24}
	}
	return apigen.TerminalSize{Cols: min(max(size.Cols, 2), 500), Rows: min(max(size.Rows, 2), 300)}
}

// auditSSH records the opening, also a refused one, but never what is typed.
func (s *Server) auditSSH(ctx context.Context, action, actor string, key db.FindShellKeysRow, ip string, detail map[string]string, failure error) {
	if _, err := netip.ParseAddr(ip); err != nil {
		ip = ""
	}
	if failure != nil {
		detail["error"] = "failed"
		if p := new(Problem); errors.As(failure, &p) {
			detail["error"] = p.Code
		}
	}
	err := s.Store.AddAudit(context.WithoutCancel(ctx), db.AddAuditParams{
		At: time.Now().Unix(), ActorType: "system", Actor: actor, Action: action, Target: key.Site,
		SiteID: &key.SiteID, Ip: ip, Detail: toJSON(detail), Ok: flag(failure == nil),
	})
	if err != nil {
		s.Log.Error("audit", "action", action, "error", err)
	}
}

// runSSHShell passes the bytes on until one side ends or the key loses its right. intact is false when the last message was cut
// off or nobody is there to read another one.
func (s *Server) runSSHShell(ctx context.Context, shell *sshShell) (reason string, intact bool) {
	input, output := make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(input)
		shell.receive()
	}()
	go func() { output <- shell.send() }()
	beat := time.NewTicker(s.ssh.every())
	defer beat.Stop()
	for reason == "" {
		select {
		case err := <-output: // the shell has ended
			return "", err == nil
		case <-input: // the login has ended
			return "", false
		case <-ctx.Done():
			reason = "The panel is restarting. Sign in again in a moment."
		case <-beat.C:
			if hungUp(shell.conn) {
				return "", false
			}
			reason = s.sshLost(ctx, shell)
		}
	}
	_ = shell.conn.SetWriteDeadline(time.Now().Add(sshFarewell))
	_ = shell.device.SetReadDeadline(time.Now())
	return reason, <-output == nil
}

// sshLost says why an open shell has to end, or returns "".
func (s *Server) sshLost(ctx context.Context, shell *sshShell) string {
	key, err := s.shellSite(ctx, shell.line)
	switch {
	case err != nil:
		return s.sshRefusal(err)
	case key.ID != shell.key.ID || key.SiteID != shell.key.SiteID:
		return "This key was removed."
	case time.Since(time.Unix(shell.used.Load(), 0)) > terminalIdle:
		return "Closed after 30 minutes without use."
	}
	return ""
}

// receive ends with the login, or when that sends something else than input. A program that doesn't read makes it wait, and
// with it the person.
func (sh *sshShell) receive() {
	buffer := make([]byte, sshlogin.MaxContent)
	for {
		kind, content, err := sshlogin.Read(sh.conn, buffer)
		if err != nil {
			return
		}
		sh.touch()
		switch kind {
		case sshlogin.KindData:
			_, err = sh.device.Write(content)
		case sshlogin.KindSize:
			var size sshlogin.Size
			if err = json.Unmarshal(content, &size); err == nil {
				err = resize(sh.device, possibleSize(size))
			}
		default:
			err = sshlogin.ErrFrame
		}
		if err != nil {
			return
		}
	}
}

// send returns nil once the shell has ended, or an error when the login took no more output.
func (sh *sshShell) send() error {
	buffer := make([]byte, sshlogin.MaxContent)
	for {
		n, err := sh.device.Read(buffer)
		if n > 0 {
			sh.touch()
			if err := sshlogin.Write(sh.conn, sshlogin.KindData, buffer[:n]); err != nil {
				return err
			}
		}
		if err != nil {
			return nil //nolint:nilerr // that is how a terminal without a program reads
		}
	}
}

// hungUp notices that the login is gone also while receive waits for a program that doesn't read.
func hungUp(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return true
	}
	gone := false
	err = raw.Control(func(fd uintptr) {
		poll := []unix.PollFd{{Fd: int32(fd)}} //nolint:gosec // a file descriptor; hangups are always reported
		n, err := unix.Poll(poll, 0)
		gone = err == nil && n > 0
	})
	return err != nil || gone
}
