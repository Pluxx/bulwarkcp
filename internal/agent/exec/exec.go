// Package exec is the only place that starts processes. Binaries are fixed, arguments are a list, output is bounded.
package exec

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/coding"
)

// Bin is an absolute path to a program the agent may start. Only this package defines them.
type Bin struct{ path string }

func (b Bin) String() string { return b.path }

var (
	Self            = Bin{"/usr/lib/bulwarkcp/bulwarkcp-agent"}
	Systemctl       = Bin{"/usr/bin/systemctl"}
	SystemdRun      = Bin{"/usr/bin/systemd-run"}
	SystemdTmpfiles = Bin{"/usr/bin/systemd-tmpfiles"}
	SystemdAnalyze  = Bin{"/usr/bin/systemd-analyze"}
	Journalctl      = Bin{"/usr/bin/journalctl"}
	Nginx           = Bin{"/usr/sbin/nginx"}
	Sshd            = Bin{"/usr/sbin/sshd"}
	Useradd         = Bin{"/usr/sbin/useradd"}
	Userdel         = Bin{"/usr/sbin/userdel"}
	Usermod         = Bin{"/usr/sbin/usermod"}
	Groupadd        = Bin{"/usr/sbin/groupadd"}
	Loginctl        = Bin{"/usr/bin/loginctl"}
	Setfacl         = Bin{"/usr/bin/setfacl"}
	Du              = Bin{"/usr/bin/du"}
	Rmmod           = Bin{"/usr/sbin/rmmod"}
	Modprobe        = Bin{"/usr/sbin/modprobe"}
	Nft             = Bin{"/usr/sbin/nft"}
	IP              = Bin{"/usr/bin/ip"}
	Wg              = Bin{"/usr/bin/wg"}
	AptGet          = Bin{"/usr/bin/apt-get"}
	AptMark         = Bin{"/usr/bin/apt-mark"}
	Timedatectl     = Bin{"/usr/bin/timedatectl"}
	Mkswap          = Bin{"/usr/sbin/mkswap"}
	MkfsExt4        = Bin{"/usr/sbin/mkfs.ext4"}
	Smartctl        = Bin{"/usr/sbin/smartctl"}
	Fail2banClient  = Bin{"/usr/bin/fail2ban-client"}
	Cscli           = Bin{"/usr/bin/cscli"}
	Dpkg            = Bin{"/usr/bin/dpkg"}
	DpkgQuery       = Bin{"/usr/bin/dpkg-query"}
	DpkgDeb         = Bin{"/usr/bin/dpkg-deb"}
	Gpgv            = Bin{"/usr/bin/gpgv"}
	Curl            = Bin{"/usr/bin/curl"}
	Tar             = Bin{"/usr/bin/tar"}
	Mariadb         = Bin{"/usr/bin/mariadb"}
	MariadbDump     = Bin{"/usr/bin/mariadb-dump"}
	Psql            = Bin{"/usr/bin/psql"}
	PgDump          = Bin{"/usr/bin/pg_dump"}
	Restic          = Bin{"/usr/bin/restic"}
	Rclone          = Bin{"/opt/bulwarkcp/rclone/rclone"}
	Git             = Bin{"/usr/bin/git"}
	Docker          = Bin{"/usr/bin/docker"}
	DockerdRootless = Bin{"/usr/bin/dockerd-rootless.sh"}
	Rootlesskit     = Bin{"/usr/bin/rootlesskit"} // its AppArmor profile knows it by this path
	Env             = Bin{"/usr/bin/env"}
	Bash            = Bin{"/usr/bin/bash"} // only for the benchmark script of the package
	SiteMail        = Bin{"/usr/lib/bulwarkcp/bulwarkcp-mail"}
	SiteShell       = Bin{"/usr/lib/bulwarkcp/site-shell"}
	CodingConsole   = Bin{"/usr/lib/bulwarkcp/coding/console"}
	CodingPoints    = Bin{"/usr/lib/bulwarkcp/coding/points"}

	// Only inside the unit of a review.
	Claude      = Bin{coding.Program("claude-code")}
	Codex       = Bin{coding.Program("codex")}
	OpenCode    = Bin{coding.Program("opencode")}
	Antigravity = Bin{coding.Program("antigravity")}
	Vibe        = Bin{coding.Program("mistral-vibe")}
	Pi          = Bin{coding.Program("pi")}
)

const maxOutput = 4 << 20

// Cmd describes one process.
type Cmd struct {
	Bin  Bin
	Args []string
	// Stdin is optional. Secrets go here, or with Run into Env, never into Args: other users can read those.
	Stdin  io.Reader
	Stdout io.Writer // replaces the captured output
	Stderr io.Writer // the same
	Env    []string
	Dir    string
	User   string       // run as this user with only its own groups; empty means root
	Log    func(string) // receives output lines while running
	OKExit map[int]bool // exit codes other than 0 that are not errors
}

// Error carries the exit code and the end of the output.
type Error struct {
	Name   string
	Code   int
	Output string
}

func (e *Error) Error() string {
	msg := strings.TrimSpace(Printable(e.Output))
	if len(msg) > 2000 {
		msg = "…" + msg[len(msg)-2000:]
	}
	return fmt.Sprintf("%s failed (exit %d): %s", e.Name, e.Code, msg)
}

// Printable drops what could control a terminal: sites and other servers have a say in the output, and root reads it in one.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
}

// limited keeps the first part of the output and drops the rest, so a noisy process cannot fill memory.
type limited struct {
	buf  bytes.Buffer
	line func(string)
	part []byte
}

func (l *limited) Write(p []byte) (int, error) {
	if room := maxOutput - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(room, len(p))])
	}
	if l.line != nil {
		l.part = append(l.part, p...)
		for {
			i := bytes.IndexAny(l.part, "\r\n")
			if i < 0 {
				break
			}
			if s := strings.TrimSpace(Printable(string(l.part[:i]))); s != "" {
				l.line(s)
			}
			l.part = l.part[i+1:]
		}
		if len(l.part) > bufio.MaxScanTokenSize {
			l.part = nil
		}
	}
	return len(p), nil
}

// Run starts the process inside the agent's own sandbox: no network, no kernel settings.
func Run(ctx context.Context, c Cmd) (string, error) {
	if c.Bin != Systemctl || c.Stdin != nil || c.Stdout != nil {
		return run(ctx, c, nil)
	}
	for tries := 0; ; tries++ {
		text, err := run(ctx, c, nil)
		if err == nil || tries == 5 || !lostManager.MatchString(text) {
			return text, err
		}
		select {
		case <-ctx.Done():
			return text, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// lostManager is what systemctl says when systemd replaces itself during the call, as updates of systemd and libc do. What
// the agent asks of it can be asked twice.
var lostManager = regexp.MustCompile(`(?m)(Connection reset by peer|Transport endpoint is not connected|without replying|D-Bus connection terminated\.)$`)

// helperCapability marks the agent's helpers. A process can look into another one of its user through /proc/<pid>/root only if it
// holds every capability of the other, and here that would lead into the agent's own folders. So this one must differ from that of
// a site's own commands, see siteops.isolation. It only allows a timer that wakes the computer up.
const helperCapability = unix.CAP_WAKE_ALARM

// run asks the process group to end when ctx does, unless cancel knows a better way.
func run(ctx context.Context, c Cmd, cancel func(*os.Process) error) (string, error) {
	cmd := exec.CommandContext(ctx, c.Bin.path, c.Args...) //nolint:gosec // Bin is one of a fixed list, and there is no shell
	cmd.Dir = "/"
	if c.Dir != "" {
		cmd.Dir = c.Dir
	}
	cmd.Env = append([]string{"PATH=/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8", "LC_ALL=C.UTF-8"}, c.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	var through *stage
	if c.User != "" {
		id, err := identityOf(c.User)
		if err != nil {
			return "", err
		}
		cmd.Env = append(cmd.Env, "HOME="+id.home, "USER="+c.User)
		if through, err = asUser(cmd, id); err != nil {
			return "", err
		}
		defer through.close()
	}
	done := make(chan struct{})
	defer close(done)
	cmd.Cancel = func() error { return endGroup(cmd.Process.Pid, done) }
	cmd.WaitDelay = 2 * killDelay
	if cancel != nil {
		cmd.Cancel = func() error { return cancel(cmd.Process) }
	}
	cmd.Stdin = c.Stdin
	out := &limited{line: c.Log}
	cmd.Stdout, cmd.Stderr = out, out
	if c.Stdout != nil {
		cmd.Stdout = c.Stdout
	}
	if c.Stderr != nil {
		cmd.Stderr = c.Stderr
	}
	var stopped atomic.Bool
	err := cmd.Start()
	if through != nil {
		through.started()
	}
	if err == nil {
		if through != nil {
			go killIfStopped(cmd.Process.Pid, &stopped)
		}
		err = cmd.Wait()
		if ctx.Err() != nil && cancel == nil { // the first process has ended; others of its group may ignore SIGTERM
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
	text := out.buf.String()
	if ctx.Err() != nil {
		return text, ctx.Err()
	}
	if err != nil && stopped.Load() {
		return text, ErrStopped
	}
	if err != nil && through != nil {
		if failure := through.failure(); failure != nil {
			return text, failure
		}
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if c.OKExit[exit.ExitCode()] {
			return text, nil
		}
		return text, &Error{Name: name(c.Bin), Code: exit.ExitCode(), Output: text}
	}
	return text, err
}

// Become replaces this process with a site's program. Only for commands from a unit file, which root wrote.
func Become(command []string) error {
	if os.Geteuid() == 0 {
		return errors.New("refusing to run as root")
	}
	return fmt.Errorf("start %s: %w", command[0], syscall.Exec(command[0], command, os.Environ())) //nolint:gosec // see above
}

// killDelay is what a process group gets between SIGTERM and SIGKILL.
var killDelay = 5 * time.Second

// endGroup continues a stopped group, so that it can clean up, and kills what is left later.
func endGroup(pid int, done <-chan struct{}) error {
	err := syscall.Kill(-pid, syscall.SIGTERM)
	_ = syscall.Kill(-pid, syscall.SIGCONT)
	time.AfterFunc(killDelay, func() {
		select {
		case <-done:
		default:
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	})
	return err
}

// ErrStopped means that somebody sent SIGSTOP to a process that runs as another user.
var ErrStopped = errors.New("another process of the same user stopped this work")

// killIfStopped is for processes of users who can't be trusted: every process of the same user may stop them, and a stopped
// one would hold its place and its locks until the deadline.
func killIfStopped(pid int, stopped *atomic.Bool) {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WSTOPPED|unix.WEXITED|unix.WNOWAIT, nil) // blocks; run still reaps it
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err == nil && info.Code == cldStopped {
			stopped.Store(true)
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
		return
	}
}

const cldStopped = 5 // CLD_STOPPED

func name(b Bin) string { return b.path[strings.LastIndexByte(b.path, '/')+1:] }

type identity struct {
	uid, gid int
	home     string
}

func identityOf(username string) (identity, error) {
	u, err := user.Lookup(username)
	if err != nil {
		return identity{}, err
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err := errors.Join(err1, err2); err != nil {
		return identity{}, err
	}
	if uid <= 0 || gid <= 0 || uid > maxID || gid > maxID {
		return identity{}, errors.New("refusing to run as root")
	}
	return identity{uid, gid, u.HomeDir}, nil
}
