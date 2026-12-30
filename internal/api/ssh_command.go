package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/sshlogin"
	"bulwarkcp/internal/store/db"
)

const (
	maxSSHCommands        = 24
	maxSSHCommandsPerSite = 6
	sshCommandsPerMinute  = 60 // of one key: deployments run many short ones
	sshCommandStart       = 20 * time.Second
)

// sshCommand is one command without a terminal. Unlike a terminal it keeps output and errors apart, and its input has an end.
type sshCommand struct {
	conn    *net.UnixConn
	line    string // the public key
	key     db.FindShellKeysRow
	sending sync.Mutex // whole frames
	streams [3]*net.UnixConn
}

func (c *sshCommand) actor() string { return "SSH key " + c.key.Name }

func (c *sshCommand) send(kind byte, content []byte) error {
	c.sending.Lock()
	defer c.sending.Unlock()
	return sshlogin.Write(c.conn, kind, content)
}

// readCommand takes the parts that follow the first frame.
func readCommand(conn *net.UnixConn) (string, error) {
	var text strings.Builder
	buffer := make([]byte, sshlogin.MaxContent)
	for {
		kind, part, err := sshlogin.Read(conn, buffer)
		switch {
		case err != nil:
			return "", err
		case kind != sshlogin.KindCommand || text.Len()+len(part) > sshlogin.MaxCommand:
			return "", sshlogin.ErrFrame
		case len(part) == 0:
			return text.String(), nil
		}
		text.Write(part)
	}
}

func (s *Server) sshCommand(ctx context.Context, conn *net.UnixConn, hello sshlogin.Hello) {
	text, err := readCommand(conn)
	if err != nil || strings.ContainsRune(text, 0) {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	line, fingerprint, err := parseSSHKey(hello.Key)
	if err != nil {
		farewell(conn, "This key runs no commands.")
		return
	}
	c := &sshCommand{conn: conn, line: line}
	if c.key, err = s.commandSite(ctx, line); c.key.ID == 0 {
		farewell(conn, s.sshRefusal(err))
		return
	}
	if !s.sshCommands.logins.allow(strconv.FormatInt(c.key.ID, 10), sshCommandsPerMinute) {
		farewell(conn, "Too many commands. Wait a minute.")
		return
	}
	if err == nil {
		err = s.sshCommands.enter(c.key.SiteID, maxSSHCommandsPerSite, maxSSHCommands, "Too many commands are running. Wait until one has ended.")
	}
	s.auditSSH(ctx, "RunSSHCommand", c.actor(), c.key, hello.IP, map[string]string{"fingerprint": fingerprint, "program": programOf(text)}, err)
	if err != nil {
		farewell(conn, s.sshRefusal(err))
		return
	}
	defer s.sshCommands.leave(c.key.SiteID)
	code, reason := s.runSSHCommand(ctx, c, text)
	if reason != "" {
		farewell(conn, reason)
		return
	}
	_ = conn.SetWriteDeadline(time.Now().Add(sshFarewell))
	_ = c.send(sshlogin.KindExit, []byte(strconv.Itoa(code)))
}

// commandSite is shellSite for a key that also runs commands.
func (s *Server) commandSite(ctx context.Context, line string) (db.FindShellKeysRow, error) {
	key, err := s.shellSite(ctx, line)
	if err == nil && key.Commands == 0 {
		err = problem(http.StatusForbidden, "forbidden", "This key opens a shell only. Add one that is also for commands. For files you can use SFTP with the user of the site.")
	}
	return key, err
}

var plainProgram = lazyre.New(`^[A-Za-z0-9_./-]{1,64}$`)

// programOf is all that the audit log gets of a command: the rest can hold passwords, and so can a first word like "TOKEN=…".
func programOf(command string) string {
	word, _, _ := strings.Cut(strings.TrimSpace(command), " ")
	if !plainProgram.MatchString(word) {
		return ""
	}
	return path.Base(word)
}

// runSSHCommand returns the exit code, or why the command was ended. Nothing piles up: whoever doesn't read makes the other side wait.
func (s *Server) runSSHCommand(ctx context.Context, c *sshCommand, text string) (code int, reason string) {
	const failed = "The command could not be started. The details are in the panel's log."
	id := rand.Text()
	socket := s.sshCommands.socket(id)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err == nil {
		defer l.Close()
		err = os.Chmod(socket, 0o600)
	}
	if err != nil {
		s.Log.Error("SSH command", "error", err)
		return 0, failed
	}
	running, stop := context.WithCancel(ops.WithActor(ctx, c.actor()))
	defer stop()
	type result struct {
		code int
		err  error
	}
	ended := make(chan result, 1)
	go func() {
		out, err := s.Agent.SiteCommand(running, ops.SiteCommandIn{Name: c.key.Site, Socket: id})
		if err != nil {
			_ = l.Close() // nobody will connect any more. After a quick command, its streams may still wait here
		}
		ended <- result{out.Code, err}
	}()
	defer c.closeStreams()
	if err := c.accept(l, s.sshCommands.peer); err != nil {
		stop()
		if r := <-ended; r.err != nil {
			err = r.err
		}
		if ctx.Err() == nil {
			s.Log.Error("SSH command", "site", c.key.Site, "error", err)
		}
		return 0, failed
	}
	_ = l.Close()
	var printing sync.WaitGroup
	printing.Go(func() { c.print(1, sshlogin.KindData, stop) })
	printing.Go(func() { c.print(2, sshlogin.KindError, stop) })
	go func() {
		defer stop() // the login is gone
		c.feed(text)
	}()
	beat := time.NewTicker(s.ssh.every())
	defer beat.Stop()
	for {
		select {
		case r := <-ended:
			// No process is left that could write, so what follows is short, unless the login doesn't read.
			_ = c.conn.SetWriteDeadline(time.Now().Add(time.Minute))
			if r.err != nil {
				_ = c.conn.SetWriteDeadline(time.Now().Add(sshFarewell))
				c.closeStreams()
			}
			printing.Wait() // a reason must not land within another frame
			if r.err != nil {
				return 0, cmp.Or(reason, s.commandFailure(ctx, r.err))
			}
			return r.code, ""
		case <-beat.C:
			if reason != "" {
				continue
			}
			key, err := s.commandSite(ctx, c.line)
			switch {
			case hungUp(c.conn):
				stop()
			case err != nil:
				reason = s.sshRefusal(err)
			case key.ID != c.key.ID || key.SiteID != c.key.SiteID:
				reason = "This key was removed."
			}
			if reason != "" {
				stop()
			}
		}
	}
}

func (s *Server) commandFailure(ctx context.Context, err error) string {
	if ctx.Err() != nil {
		return "The panel is restarting. The command was ended."
	}
	s.Log.Warn("SSH command", "error", err)
	return "The command was ended. One can run for an hour."
}

// accept waits for the three streams. Only the agent may bring them.
func (c *sshCommand) accept(l *net.UnixListener, agent func(*net.UnixConn) bool) error {
	_ = l.SetDeadline(time.Now().Add(sshCommandStart))
	for c.streams[0] == nil || c.streams[1] == nil || c.streams[2] == nil {
		conn, err := l.AcceptUnix()
		if err != nil {
			return err
		}
		number := []byte{0}
		_ = conn.SetReadDeadline(time.Now().Add(sshCommandStart))
		if !agent(conn) {
			_ = conn.Close()
			continue
		}
		if _, err := conn.Read(number); err != nil || number[0] > 2 || c.streams[number[0]] != nil {
			_ = conn.Close()
			return errors.New("the agent brought a stream that doesn't fit")
		}
		_ = conn.SetReadDeadline(time.Time{})
		c.streams[number[0]] = conn
	}
	return nil
}

func (c *sshCommand) closeStreams() {
	for _, stream := range c.streams {
		if stream != nil {
			_ = stream.Close()
		}
	}
}

// print passes one stream on until the command and all that it started have closed it.
func (c *sshCommand) print(stream int, kind byte, stop func()) {
	buffer := make([]byte, sshlogin.MaxContent)
	for {
		n, err := c.streams[stream].Read(buffer)
		if n > 0 && c.send(kind, buffer[:n]) != nil {
			stop()
			return
		}
		if err != nil {
			return
		}
	}
}

// feed sends the command, and then what the login reads. It returns when the login is gone.
func (c *sshCommand) feed(text string) {
	input := c.streams[0]
	_, failed := input.Write(append([]byte(text), 0))
	buffer := make([]byte, sshlogin.MaxContent)
	for {
		kind, content, err := sshlogin.Read(c.conn, buffer)
		switch {
		case err != nil:
			return
		case kind == sshlogin.KindInputEnd:
			_ = input.CloseWrite()
		case kind != sshlogin.KindData:
			return
		case failed == nil: // a command may end its input early and go on
			_, failed = input.Write(content)
		}
	}
}

// peerIsRoot is true for the agent.
func peerIsRoot(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	root := false
	err = raw.Control(func(fd uintptr) {
		peer, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		root = err == nil && peer.Uid == 0
	})
	return err == nil && root
}

// sshCommands counts the running commands, apart from the shells. The two functions are for tests.
type sshCommands struct {
	sshShells

	socketOf func(id string) string
	agent    func(*net.UnixConn) bool
}

func (c *sshCommands) socket(id string) string {
	if c.socketOf != nil {
		return c.socketOf(id)
	}
	return sshlogin.CommandSocket(id)
}

func (c *sshCommands) peer(conn *net.UnixConn) bool {
	if c.agent != nil {
		return c.agent(conn)
	}
	return peerIsRoot(conn)
}
