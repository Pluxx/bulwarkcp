package api

import (
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/sshlogin"
)

func (s *sshServer) commandSocket(id string) string {
	return filepath.Join(filepath.Dir(s.socket), id[:8])
}

// runLocally does what the agent and the shell of the site do.
func runLocally(socket string) (int, error) {
	cmd := exec.Command("bash", "-c", `IFS= read -r -d '' command && exec bash --norc -c "$command"`)
	for number := range byte(3) {
		conn, err := net.Dial("unix", socket)
		if err != nil {
			return 0, err
		}
		defer conn.Close()
		if _, err := conn.Write([]byte{number}); err != nil {
			return 0, err
		}
		file, err := conn.(*net.UnixConn).File()
		if err != nil {
			return 0, err
		}
		defer file.Close()
		switch number {
		case 0:
			cmd.Stdin = file
		case 1:
			cmd.Stdout = file
		case 2:
			cmd.Stderr = file
		}
	}
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), nil
	}
	return 0, err
}

type commandAnswer struct{ out, problems, exit, reason string }

func (s *sshServer) command(key, command, input string) (a commandAnswer) {
	s.t.Helper()
	conn, err := net.Dial("unix", s.socket)
	if err != nil {
		s.t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	_ = sshlogin.WriteJSON(conn, sshlogin.KindHello, sshlogin.Hello{Key: key, IP: "192.0.2.7", Command: true})
	for rest := command; rest != ""; {
		n := min(len(rest), sshlogin.MaxContent)
		_ = sshlogin.Write(conn, sshlogin.KindCommand, []byte(rest[:n]))
		rest = rest[n:]
	}
	_ = sshlogin.Write(conn, sshlogin.KindCommand, nil)
	go func() {
		for rest := input; rest != ""; {
			n := min(len(rest), sshlogin.MaxContent)
			if sshlogin.Write(conn, sshlogin.KindData, []byte(rest[:n])) != nil {
				return
			}
			rest = rest[n:]
		}
		_ = sshlogin.Write(conn, sshlogin.KindInputEnd, nil)
	}()
	buffer := make([]byte, sshlogin.MaxContent)
	var out, problems strings.Builder
	for {
		kind, content, err := sshlogin.Read(conn, buffer)
		a.out, a.problems = out.String(), problems.String()
		if err != nil {
			a.reason = "broken: " + err.Error()
			return a
		}
		switch kind {
		case sshlogin.KindData:
			out.Write(content)
		case sshlogin.KindError:
			problems.Write(content)
		case sshlogin.KindExit:
			a.exit = string(content)
			return a
		case sshlogin.KindEnd:
			a.reason = string(content)
			return a
		}
	}
}

func (s *sshServer) allowCommands(id int64) {
	s.t.Helper()
	if _, err := s.Store.DB.ExecContext(s.t.Context(), "UPDATE ssh_keys SET commands = 1 WHERE id = ?", id); err != nil {
		s.t.Fatal(err)
	}
}

func TestSSHCommand(t *testing.T) {
	s := newSSHServer(t)
	key, id := s.shellKey(s.site("alpha"))
	if got := s.command(key, "id", ""); !strings.Contains(got.reason, "opens a shell only") {
		t.Fatalf("a key for a shell ran a command: %+v", got)
	}
	s.allowCommands(id)
	if got := s.command(key, `cat; echo "it's $((1+1)) %h" >&2; exit 7`, "in\x00put"); got != (commandAnswer{out: "in\x00put", problems: "it's 2 %h\n", exit: "7"}) {
		t.Fatalf("%+v", got)
	}
	long := "printf %s '" + strings.Repeat("a\n", 50<<10) + "' | wc -c"
	if got := s.command(key, long, ""); strings.TrimSpace(got.out) != "102400" || got.exit != "0" {
		t.Fatalf("a long command: %+v", got)
	}
	big := strings.Repeat("0123456789abcdef", 1<<19) // 8 MB through both directions at once
	if got := s.command(key, "cat", big); got.out != big || got.exit != "0" {
		t.Fatalf("%d bytes came back, exit %q, %s", len(got.out), got.exit, got.reason)
	}
	if got := s.command(key, "exec <&-; echo done", big); got.out != "done\n" || got.exit != "0" {
		t.Fatalf("a command that doesn't read: %+v", got)
	}
	if got := s.command("ssh-ed25519 nonsense", "id", ""); got.exit != "" {
		t.Fatalf("a wrong key: %+v", got)
	}
}

func TestSSHCommandEndsWithItsRight(t *testing.T) {
	s := newSSHServer(t)
	s.ssh.beat = 50 * time.Millisecond
	key, id := s.shellKey(s.site("alpha"))
	s.allowCommands(id)
	time.AfterFunc(300*time.Millisecond, func() {
		_, _ = s.Store.DB.Exec("UPDATE ssh_keys SET commands = 0 WHERE id = ?", id)
	})
	if got := s.command(key, "echo start; exec sleep 1.5", ""); got.exit != "" || !strings.Contains(got.reason, "opens a shell only") {
		t.Fatalf("%+v", got)
	}
}

func TestProgramOf(t *testing.T) {
	for command, want := range map[string]string{
		"rsync --server .": "rsync", " /usr/bin/php x": "php", "TOKEN=secret deploy": "", "'my prog' x": "", "": "", "a\nb": "",
	} {
		if got := programOf(command); got != want {
			t.Errorf("%q: %q", command, got)
		}
	}
}
