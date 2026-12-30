package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/sshlogin"
	"bulwarkcp/internal/store/db"
)

// sshServer is a panel with the feature on and an agent that opens the terminal like a shell would.
type sshServer struct {
	*testAPI
	socket string
	shells chan openedShell
	ended  atomic.Int32
	peer   atomic.Bool // whether the process at the other end is the right one
	stop   func()
}

type openedShell struct {
	site string
	tty  *os.File
}

func newSSHServer(t *testing.T) *sshServer {
	t.Helper()
	s := &sshServer{testAPI: newTestAPI(t), socket: filepath.Join(t.TempDir(), "ssh"), shells: make(chan openedShell, 8)}
	s.peer.Store(true)
	s.ssh.beat = 20 * time.Millisecond
	if err := features.Set(t.Context(), s.Store, "ssh", true); err != nil {
		t.Fatal(err)
	}
	agent := filepath.Join(t.TempDir(), "agent")
	a, err := net.Listen("unix", agent)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	go func() {
		for {
			conn, err := a.Accept()
			if err != nil {
				return
			}
			go s.agent(conn)
		}
	}()
	s.Agent = &ops.Client{Socket: agent}
	s.sshCommands.socketOf, s.sshCommands.agent = s.commandSocket, func(*net.UnixConn) bool { return true }
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		defer close(stopped)
		s.ServeSSH(ctx, l, func(*net.UnixConn) bool { return s.peer.Load() })
	}()
	s.stop = func() { cancel(); <-stopped }
	t.Cleanup(s.stop)
	return s
}

func (s *sshServer) agent(conn net.Conn) {
	defer conn.Close()
	var req proto.Request
	if proto.Read(conn, &req) != nil {
		return
	}
	switch req.Op {
	case "site.terminal":
		var in ops.SiteTerminalIn
		_ = json.Unmarshal(req.Input, &in)
		tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", in.Terminal), os.O_RDWR|unix.O_NOCTTY, 0)
		if err != nil {
			_ = proto.Write(conn, proto.Response{Done: true, Error: &proto.Error{Code: "failed", Message: err.Error()}})
			return
		}
		s.shells <- openedShell{in.Name, tty}
	case "site.command":
		var in ops.SiteCommandIn
		_ = json.Unmarshal(req.Input, &in)
		code, err := runLocally(s.commandSocket(in.Socket))
		if err != nil {
			_ = proto.Write(conn, proto.Response{Done: true, Error: &proto.Error{Code: "failed", Message: err.Error()}})
			return
		}
		out, _ := json.Marshal(ops.SiteCommandOut{Code: code})
		_ = proto.Write(conn, proto.Response{Done: true, Output: out})
		return
	case "site.terminal_end":
		s.ended.Add(1)
	}
	_ = proto.Write(conn, proto.Response{Done: true, Output: json.RawMessage("{}")})
}

func newKey(t *testing.T) string {
	t.Helper()
	public, _, _ := ed25519.GenerateKey(rand.Reader)
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

func (s *sshServer) shellKey(site db.Site) (line string, id int64) {
	s.t.Helper()
	line = newKey(s.t)
	id, err := s.Store.AddSshKey(s.t.Context(), db.AddSshKeyParams{SiteID: site.ID, Name: "laptop", PublicKey: line, Shell: 1})
	if err != nil {
		s.t.Fatal(err)
	}
	return line, id
}

func (s *sshServer) dial(key string) net.Conn {
	s.t.Helper()
	conn, err := net.Dial("unix", s.socket)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	_ = sshlogin.WriteJSON(conn, sshlogin.KindHello, sshlogin.Hello{Key: key, IP: "192.0.2.7", Size: sshlogin.Size{Cols: 90, Rows: 30}})
	return conn
}

func (s *sshServer) open(key string) (net.Conn, openedShell) {
	s.t.Helper()
	conn := s.dial(key)
	select {
	case shell := <-s.shells:
		s.t.Cleanup(func() { shell.tty.Close() })
		return conn, shell
	case <-time.After(5 * time.Second):
		s.t.Fatal("no shell was opened")
		return nil, openedShell{}
	}
}

// end reads up to the last frame and returns its text; "lost" when there is none.
func end(conn net.Conn) string {
	buffer := make([]byte, sshlogin.MaxContent)
	for {
		kind, content, err := sshlogin.Read(conn, buffer)
		if err != nil {
			return "lost"
		}
		if kind == sshlogin.KindEnd {
			return string(content)
		}
	}
}

func TestSSHKeyDecidesTheSite(t *testing.T) {
	s := newSSHServer(t)
	alpha, beta := s.site("alpha"), s.site("beta")
	first, _ := s.shellKey(alpha)
	second, _ := s.shellKey(beta)
	conn, shell := s.open(second)
	if shell.site != "beta" {
		t.Fatalf("the key of beta opened %s", shell.site)
	}
	if _, other := s.open(first + " comment"); other.site != "alpha" {
		t.Fatalf("the key of alpha opened %s", other.site)
	}
	size, err := unix.IoctlGetWinsize(int(shell.tty.Fd()), unix.TIOCGWINSZ)
	if err != nil || size.Col != 90 || size.Row != 30 {
		t.Errorf("size %+v, %v", size, err)
	}
	_ = sshlogin.WriteJSON(conn, sshlogin.KindSize, sshlogin.Size{Cols: 1 << 20, Rows: 1})
	_ = sshlogin.Write(conn, sshlogin.KindData, []byte("typed\r"))
	line := make([]byte, 64)
	if n, err := shell.tty.Read(line); err != nil || string(line[:n]) != "typed\n" {
		t.Fatalf("the shell got %q, %v", line[:n], err)
	}
	if size, _ = unix.IoctlGetWinsize(int(shell.tty.Fd()), unix.TIOCGWINSZ); size.Col != 500 || size.Row != 2 {
		t.Errorf("an impossible size became %+v", size)
	}
	_, _ = shell.tty.WriteString("answer")
	shell.tty.Close()
	output, buffer := "", make([]byte, sshlogin.MaxContent)
	for {
		kind, content, err := sshlogin.Read(conn, buffer)
		if err != nil {
			t.Fatal(err)
		}
		if kind == sshlogin.KindEnd {
			if len(content) != 0 {
				t.Errorf("a normal end has the reason %q", content)
			}
			break
		}
		output += string(content)
	}
	if !strings.HasSuffix(output, "answer") {
		t.Errorf("output %q", output)
	}
	eventually(t, func() bool { return s.ended.Load() == 1 })

	// The entry of a session follows its first output, so the last one can still be on its way.
	var entries []db.Audit
	eventually(t, func() bool {
		var err error
		if entries, err = s.Store.ListAudit(t.Context(), db.ListAuditParams{}); err != nil {
			t.Fatal(err)
		}
		return strings.Count(fmt.Sprint(entries), "OpenSSHShell") >= 2
	})
	opened := 0
	for _, e := range entries {
		if strings.Contains(fmt.Sprint(e), "typed") {
			t.Errorf("input is in the audit log: %+v", e)
		}
		if e.Action == "OpenSSHShell" && e.Actor == "SSH key laptop" && e.Ip == "192.0.2.7" && strings.Contains(e.Detail, "SHA256:") && *e.SiteID != 0 {
			opened++
		}
	}
	if opened != 2 {
		t.Errorf("%d openings in the audit log", opened)
	}
}

func TestSSHRefusals(t *testing.T) {
	s := newSSHServer(t)
	site := s.site("shop")
	key, id := s.shellKey(site)
	customer := s.user(auth.RoleCustomer, site.ID)
	allow := func(shell int64) {
		t.Helper()
		c, err := s.Store.GetCustomer(t.Context(), customer.ID)
		if err != nil {
			t.Fatal(err)
		}
		c.Shell = shell
		if err := s.Store.SetCustomer(t.Context(), auth.CustomerLimits(c)); err != nil {
			t.Fatal(err)
		}
	}
	state := func(state string) {
		t.Helper()
		if err := s.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: state, ID: site.ID}); err != nil {
			t.Fatal(err)
		}
	}
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := s.Store.DB.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(what, key string) {
		t.Helper()
		if reason := end(s.dial(key)); reason == "" || reason == "lost" {
			t.Errorf("%s: %q", what, reason)
		}
		if len(s.shells) != 0 {
			t.Fatalf("%s: a shell was opened", what)
		}
	}
	refused("a customer without SSH has the site", key)
	allow(1)
	run("UPDATE users SET disabled = 1 WHERE id = ?", customer.ID)
	refused("a customer of the site is disabled", key)
	run("UPDATE users SET disabled = 0 WHERE id = ?", customer.ID)
	state("suspended")
	refused("suspended", key)
	state("trashed")
	refused("in the trash", key)
	state("active")
	refused("unknown key", newKey(t))
	refused("two keys", key+"\n"+newKey(t))
	refused("options", `command="id" `+key)
	refused("nothing", "")
	run("UPDATE ssh_keys SET shell = 0 WHERE id = ?", id)
	refused("a key for SFTP only", key)
	run("UPDATE ssh_keys SET shell = 1 WHERE id = ?", id)
	if _, err := s.Store.AddSshKey(t.Context(), db.AddSshKeyParams{SiteID: s.site("other").ID, Name: "x", PublicKey: key, Shell: 1}); err != nil {
		t.Fatal(err)
	}
	refused("a key of two sites", key)
	run("DELETE FROM ssh_keys WHERE id <> ?", id)
	if err := features.Set(t.Context(), s.Store, "ssh", false); err != nil {
		t.Fatal(err)
	}
	refused("switched off", key)
	if err := features.Set(t.Context(), s.Store, "ssh", true); err != nil {
		t.Fatal(err)
	}

	s.peer.Store(false)
	if reason := end(s.dial(key)); reason != "lost" {
		t.Errorf("another user of the server got the answer %q", reason)
	}
	s.peer.Store(true)
	for name, raw := range map[string]string{"no hello": "d\x00\x01x", "too long": "h\xff\xff", "not JSON": "h\x00\x01{"} {
		conn, err := net.Dial("unix", s.socket)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = conn.Write([]byte(raw))
		if reason := end(conn); reason != "lost" {
			t.Errorf("%s: %q", name, reason)
		}
		conn.Close()
	}

	for range maxSSHShellsPerSite {
		s.open(key)
	}
	refused("too many shells", key)
}

func TestSSHEndsWithItsRight(t *testing.T) {
	for name, change := range map[string]func(s *sshServer, site db.Site, key int64) error{
		"suspended": func(s *sshServer, site db.Site, _ int64) error {
			return s.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "suspended", ID: site.ID})
		},
		"key deleted": func(s *sshServer, site db.Site, key int64) error {
			_, err := s.Store.DeleteSshKey(t.Context(), db.DeleteSshKeyParams{ID: key, SiteID: site.ID})
			return err
		},
		"switched off": func(s *sshServer, _ db.Site, _ int64) error { return features.Set(t.Context(), s.Store, "ssh", false) },
		"site given to a customer without SSH": func(s *sshServer, site db.Site, _ int64) error {
			s.user(auth.RoleCustomer, site.ID)
			return nil
		},
		"panel stops": func(s *sshServer, _ db.Site, _ int64) error { go s.stop(); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			s := newSSHServer(t)
			site := s.site("shop")
			key, id := s.shellKey(site)
			conn, _ := s.open(key)
			if err := change(s, site, id); err != nil {
				t.Fatal(err)
			}
			if reason := end(conn); reason == "" || reason == "lost" {
				t.Errorf("ended with %q", reason)
			}
			if name != "panel stops" { // then systemd ends the shell
				eventually(t, func() bool { return s.ended.Load() == 1 })
			}
		})
	}
}

func TestSSHEndsWhenIdle(t *testing.T) {
	s := newTestAPI(t)
	if err := features.Set(t.Context(), s.Store, "ssh", true); err != nil {
		t.Fatal(err)
	}
	line := newKey(t)
	if _, err := s.Store.AddSshKey(t.Context(), db.AddSshKeyParams{SiteID: s.site("shop").ID, Name: "laptop", PublicKey: line, Shell: 1}); err != nil {
		t.Fatal(err)
	}
	key, err := s.shellSite(t.Context(), line)
	if err != nil {
		t.Fatal(err)
	}
	shell := &sshShell{line: line, key: key}
	shell.touch()
	if reason := s.sshLost(t.Context(), shell); reason != "" {
		t.Errorf("a shell in use ends: %s", reason)
	}
	shell.used.Store(time.Now().Add(-terminalIdle - time.Minute).Unix())
	if s.sshLost(t.Context(), shell) == "" {
		t.Error("an unused shell stays open")
	}
}

// A program that doesn't read its input holds the reader up, but not the end of a shell whose login is gone.
func TestSSHLoginGoneWhileTheProgramIsBusy(t *testing.T) {
	s := newSSHServer(t)
	key, _ := s.shellKey(s.site("shop"))
	conn, shell := s.open(key)
	raw, err := unix.IoctlGetTermios(int(shell.tty.Fd()), unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	raw.Lflag &^= unix.ICANON | unix.ECHO
	if err := unix.IoctlSetTermios(int(shell.tty.Fd()), unix.TCSETS, raw); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(300 * time.Millisecond))
	for err == nil {
		err = sshlogin.Write(conn, sshlogin.KindData, make([]byte, sshlogin.MaxContent))
	}
	conn.Close()
	eventually(t, func() bool { return s.ended.Load() == 1 })
}

func TestAddShellKey(t *testing.T) {
	a := newTestAPI(t)
	shop, blog := a.site("shop"), a.site("blog")
	dev, customer := a.as(auth.RoleDeveloper, shop.ID, blog.ID), a.as(auth.RoleCustomer, blog.ID)
	add := func(p *person, site db.Site, key string, shell bool, status int, code string) string {
		t.Helper()
		out := p.want(status, code, "POST", sitePathOf(site, "/ssh-keys"), map[string]any{"name": "laptop", "public_key": key, "shell": shell})
		message, _ := out["message"].(string)
		return message
	}
	key := newKey(t)
	add(dev, shop, key, true, 403, "feature_off")
	if err := features.Set(t.Context(), a.Store, "ssh", true); err != nil {
		t.Fatal(err)
	}
	foreign, theirs := a.site("foreign"), newKey(t)
	add(a.as(auth.RoleAdmin), foreign, theirs, false, 202, "")
	add(dev, shop, theirs, true, 422, "invalid") // its owner would land in this site
	add(dev, shop, key, true, 202, "")
	if rows := dev.list(sitePathOf(shop, "/ssh-keys")); len(rows) != 1 || rows[0]["shell"] != true {
		t.Errorf("listed: %v", rows)
	}
	add(dev, blog, newKey(t), true, 409, "conflict") // its customer may not use SSH
	add(customer, blog, newKey(t), true, 403, "customer_limit")
	add(customer, blog, key, false, 202, "") // SFTP has one account for each site
	other := a.site("other")
	owner := a.as(auth.RoleOwner)
	deploys := a.site("deploys")
	commands := func(shell bool, status int, code string) {
		t.Helper()
		owner.want(status, code, "POST", sitePathOf(deploys, "/ssh-keys"), map[string]any{"name": "deploy", "public_key": newKey(t), "shell": shell, "commands": true})
	}
	commands(false, 422, "invalid")
	commands(true, 202, "")
	if message := add(owner, other, key, true, 422, "invalid"); strings.Contains(message, "shop") {
		t.Errorf("the refusal names another site: %s", message)
	}
	if rows := owner.list(sitePathOf(other, "/ssh-keys")); len(rows) != 0 {
		t.Errorf("a refused key was stored: %v", rows)
	}
	for range maxShellKeysPerSite - 1 {
		add(dev, shop, newKey(t), true, 202, "")
	}
	add(dev, shop, newKey(t), true, 422, "invalid")

	// Like a terminal in the browser: a fresh confirmation, and no token.
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sessions SET reauth_at = 0"); err != nil {
		t.Fatal(err)
	}
	add(owner, other, newKey(t), true, 403, "reauth_required")
	add(owner, other, newKey(t), false, 403, "reauth_required") // SFTP outlives the session just as well
	if _, err := a.Store.DB.ExecContext(t.Context(), "UPDATE sessions SET reauth_at = unixepoch()"); err != nil {
		t.Fatal(err)
	}
	add(owner, other, newKey(t), false, 202, "")
	_, token, err := a.Auth.NewAPIToken(t.Context(), owner.user.ID, nil, "ci", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	robot := &person{api: a, header: map[string][]string{"Authorization": {"Bearer " + token}}}
	add(robot, other, newKey(t), true, 403, "browser_only")
}
