// Package sshlogin is what both ends of the SSH login for sites agree on: sshd runs Program as a shared account, and that passes
// the bytes between its terminal and the panel. They speak in frames: kind, length and content.
package sshlogin

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/user"
)

const (
	Account = "webspace"
	// Home belongs to root, so the account can't have files that sshd or a shell would read. It also tells our account from
	// one with the same name that was there before.
	Home = "/usr/lib/bulwarkcp"
	// Program is also the shell of the account, so that nothing there ever reads a command.
	Program = Home + "/bulwarkcp-ssh-login"
	Socket  = "/run/bulwarkcp-api/ssh.sock"
	// MaxContent limits one frame.
	MaxContent = 16 << 10
	header     = 3
	// MaxCommand is below what Linux takes as one argument.
	MaxCommand = 120 << 10
)

// Kinds of frames.
const (
	KindHello = 'h' // the first frame, from the login
	KindData  = 'd' // what was typed or printed
	KindSize  = 's' // from the login, when its window changes
	// For a single command instead of a shell. It follows the first frame in parts, and an empty one ends it.
	KindCommand  = 'c'
	KindInputEnd = 'z' // from the login: nothing more to read
	KindError    = 'x' // what the command wrote as errors
	KindExit     = 'q' // the last frame when the command ended by itself: its exit code
	KindEnd      = 'e' // the last frame, from the panel: empty when the shell ended by itself, else the reason
)

// CommandSocket is where the panel waits for the streams of one command.
func CommandSocket(id string) string { return "/run/bulwarkcp-api/command-" + id + ".sock" }

type Size struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// Hello says who signs in. The panel believes it because only the shared account reaches the socket, which runs nothing else.
type Hello struct {
	Key  string `json:"key"` // as sshd checked it, in the form of authorized_keys
	IP   string `json:"ip"`
	Size Size   `json:"size"`
	// Command says that a command follows.
	Command bool `json:"command,omitempty"`
}

var ErrFrame = errors.New("a message has the wrong form")

// Write sends one frame with a single call.
func Write(w io.Writer, kind byte, content []byte) error {
	if len(content) > MaxContent {
		return ErrFrame
	}
	frame := make([]byte, header, header+len(content))
	frame[0] = kind
	binary.BigEndian.PutUint16(frame[1:], uint16(len(content))) //nolint:gosec // checked above
	_, err := w.Write(append(frame, content...))
	return err
}

// WriteJSON sends one frame with v as its content.
func WriteJSON(w io.Writer, kind byte, v any) error {
	content, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return Write(w, kind, content)
}

// Read returns the next frame. Its content is in buffer, which holds MaxContent bytes, until the next call.
func Read(r io.Reader, buffer []byte) (kind byte, content []byte, err error) {
	var head [header]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	size := int(binary.BigEndian.Uint16(head[1:]))
	if size > MaxContent || size > len(buffer) {
		return 0, nil, ErrFrame
	}
	if _, err := io.ReadFull(r, buffer[:size]); err != nil {
		return 0, nil, fmt.Errorf("read a message: %w", err)
	}
	return head[0], buffer[:size], nil
}

// LookupAccount returns the shared account. One of the same name that the panel didn't create is an error.
func LookupAccount() (*user.User, error) {
	u, err := user.Lookup(Account)
	if err != nil {
		return nil, err
	}
	if u.HomeDir != Home {
		return nil, fmt.Errorf("the account %s on this server doesn't belong to BulwarkCP", Account)
	}
	return u, nil
}
