// Command bulwarkcp-ssh-login is all that the shared SSH account of the sites can run, also in place of its shell. It has no
// rights of its own: the panel decides by the key and opens the shell, and this passes the bytes on. A program apart from
// bulwarkcp, because one runs for each open shell: it takes a tenth of the memory, and it can't even open the panel's database.
package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"sync"

	"golang.org/x/sys/unix"

	_ "bulwarkcp/internal/lowmem"
	"bulwarkcp/internal/sshlogin"
)

// Whole sentences, because a person reads them.
var (
	errShellOnly = errors.New("This login opens a shell only. For files use SFTP with the user of the site.") //nolint:staticcheck // see above
	errPanelGone = errors.New("The panel doesn't answer. Try again in a moment.")                             //nolint:staticcheck // see above
)

func main() {
	err := login()
	if exit, ok := errors.AsType[exitCode](err); ok {
		os.Exit(int(exit))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// login ignores its arguments: sshd passes the command as it would to a shell.
func login() error {
	command := os.Getenv("SSH_ORIGINAL_COMMAND")
	if command == "" && os.Getenv("SSH_TTY") == "" {
		return errShellOnly
	}
	key, err := usedKey(os.Getenv("SSH_USER_AUTH"))
	if err != nil {
		return err
	}
	ip, _, _ := strings.Cut(os.Getenv("SSH_CONNECTION"), " ")
	if command != "" {
		return runCommand(sshlogin.Hello{Key: key, IP: ip, Command: true}, command)
	}
	size, err := windowSize(os.Stdin)
	if err != nil {
		return errShellOnly
	}
	conn, err := net.Dial("unix", sshlogin.Socket)
	if err != nil {
		return errPanelGone
	}
	defer conn.Close()
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, unix.SIGWINCH)
	restore, err := rawTerminal(os.Stdin)
	if err != nil {
		return err
	}
	defer restore()
	return relay(conn, sshlogin.Hello{Key: key, IP: ip, Size: size}, os.Stdin, os.Stdout, resized, func() (sshlogin.Size, error) { return windowSize(os.Stdin) })
}

// usedKey reads what sshd wrote about this login: one line, because a key is the only way in.
func usedKey(file string) (string, error) {
	f, err := os.Open(file) //nolint:gosec // sshd names it
	if err != nil {
		return "", errors.New("sshd did not say which key was used")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, sshlogin.MaxContent/2))
	if err != nil {
		return "", err
	}
	key, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "publickey ")
	if !ok || strings.Contains(key, "\n") {
		return "", errors.New("this login needs exactly one key")
	}
	return key, nil
}

// relay ends when the panel ends the shell. An error is what the person should read.
func relay(conn io.ReadWriter, hello sshlogin.Hello, in io.Reader, out io.Writer, resized <-chan os.Signal, size func() (sshlogin.Size, error)) error {
	if err := sshlogin.WriteJSON(conn, sshlogin.KindHello, hello); err != nil {
		return errPanelGone
	}
	var sending sync.Mutex // whole frames
	go func() {
		for range resized {
			if now, err := size(); err == nil {
				sending.Lock()
				_ = sshlogin.WriteJSON(conn, sshlogin.KindSize, now)
				sending.Unlock()
			}
		}
	}()
	go func() {
		buffer := make([]byte, 4<<10)
		for {
			n, err := in.Read(buffer)
			if n > 0 {
				sending.Lock()
				failed := sshlogin.Write(conn, sshlogin.KindData, buffer[:n])
				sending.Unlock()
				if failed != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	buffer, newLine := make([]byte, sshlogin.MaxContent), ""
	for {
		kind, content, err := sshlogin.Read(conn, buffer)
		if err != nil || kind == sshlogin.KindEnd && len(content) > 0 {
			_, _ = io.WriteString(out, newLine) // the reason must not stand behind a prompt
		}
		switch {
		case err != nil:
			return errors.New("the connection to the panel ended")
		case kind == sshlogin.KindEnd && len(content) > 0:
			return errors.New(string(content))
		case kind == sshlogin.KindEnd:
			return nil
		case kind != sshlogin.KindData:
			return sshlogin.ErrFrame
		}
		if _, err := out.Write(content); err != nil {
			return fmt.Errorf("write to the terminal: %w", err)
		}
		newLine = "\r\n"
	}
}

func windowSize(terminal *os.File) (sshlogin.Size, error) {
	size, err := unix.IoctlGetWinsize(int(terminal.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return sshlogin.Size{}, err
	}
	return sshlogin.Size{Cols: int(size.Col), Rows: int(size.Row)}, nil
}

// rawTerminal hands every key on as it is, because the terminal of the site's shell interprets them.
func rawTerminal(terminal *os.File) (restore func(), err error) {
	fd := int(terminal.Fd())
	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return nil, err
	}
	raw := *before
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag = raw.Cflag&^(unix.CSIZE|unix.PARENB) | unix.CS8
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &raw); err != nil {
		return nil, err
	}
	return func() { _ = unix.IoctlSetTermios(fd, unix.TCSETS, before) }, nil
}
