package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/sshlogin"
)

// exitCode is that of the command, which this program ends with.
type exitCode int

func (c exitCode) Error() string { return "exit " + strconv.Itoa(int(c)) }

// runCommand sends the command as data. Nothing here reads or runs it.
func runCommand(hello sshlogin.Hello, command string) error {
	if len(command) > sshlogin.MaxCommand {
		return errors.New("This command is too long.") //nolint:staticcheck // a person reads it
	}
	conn, err := net.Dial("unix", sshlogin.Socket)
	if err != nil {
		return errPanelGone
	}
	defer conn.Close()
	go func() {
		waitUntilUnread(os.Stdout)
		_ = conn.Close()
	}()
	return relayCommand(conn, hello, command, os.Stdin, os.Stdout, os.Stderr)
}

// waitUntilUnread returns when nobody reads a pipe any more. That is all sshd shows of a lost connection: the end of the input alone is normal,
// and a command that prints nothing would go on.
func waitUntilUnread(pipe *os.File) {
	for {
		fds := []unix.PollFd{{Fd: int32(pipe.Fd())}} //nolint:gosec // a small number
		if _, err := unix.Poll(fds, -1); !errors.Is(err, unix.EINTR) {
			return
		}
	}
}

func relayCommand(conn io.ReadWriter, hello sshlogin.Hello, command string, in io.Reader, out, problems io.Writer) error {
	if err := sendCommand(conn, hello, command); err != nil {
		return errPanelGone
	}
	go func() {
		buffer := make([]byte, sshlogin.MaxContent)
		for {
			n, err := in.Read(buffer)
			if n > 0 && sshlogin.Write(conn, sshlogin.KindData, buffer[:n]) != nil {
				return
			}
			if err != nil {
				_ = sshlogin.Write(conn, sshlogin.KindInputEnd, nil)
				return
			}
		}
	}()
	buffer := make([]byte, sshlogin.MaxContent)
	for {
		kind, content, err := sshlogin.Read(conn, buffer)
		if err != nil {
			return errors.New("the connection to the panel ended")
		}
		switch kind {
		case sshlogin.KindData:
			_, err = out.Write(content)
		case sshlogin.KindError:
			_, err = problems.Write(content)
		case sshlogin.KindEnd:
			return errors.New(string(content))
		case sshlogin.KindExit:
			code, err := strconv.ParseUint(string(content), 10, 8)
			if err != nil {
				return sshlogin.ErrFrame
			}
			return exitCode(code)
		default:
			return sshlogin.ErrFrame
		}
		if err != nil {
			return fmt.Errorf("write the output: %w", err)
		}
	}
}

func sendCommand(conn io.Writer, hello sshlogin.Hello, command string) error {
	if err := sshlogin.WriteJSON(conn, sshlogin.KindHello, hello); err != nil {
		return err
	}
	for len(command) > 0 {
		n := min(len(command), sshlogin.MaxContent)
		if err := sshlogin.Write(conn, sshlogin.KindCommand, []byte(command[:n])); err != nil {
			return err
		}
		command = command[n:]
	}
	return sshlogin.Write(conn, sshlogin.KindCommand, nil)
}
