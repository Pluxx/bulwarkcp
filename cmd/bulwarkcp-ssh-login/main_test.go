package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/sshlogin"
)

func TestLoginRefusesEverythingButATerminal(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"command":  {"SSH_ORIGINAL_COMMAND": "id", "SSH_TTY": "/dev/pts/0"},
		"sftp":     {"SSH_ORIGINAL_COMMAND": "internal-sftp"},
		"no pty":   {"SSH_ORIGINAL_COMMAND": "", "SSH_TTY": ""},
		"not sshd": {"SSH_ORIGINAL_COMMAND": "", "SSH_TTY": "/dev/pts/0", "SSH_USER_AUTH": ""},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range env {
				t.Setenv(k, v)
			}
			if err := login(); err == nil || strings.Contains(err.Error(), "panel") {
				t.Errorf("got as far as the panel: %v", err)
			}
		})
	}
}

func TestUsedKey(t *testing.T) {
	file := filepath.Join(t.TempDir(), "auth")
	for content, want := range map[string]string{
		"publickey ssh-ed25519 AAAA\n":                             "ssh-ed25519 AAAA",
		"publickey ssh-ed25519 AAAA\npublickey ssh-ed25519 BBBB\n": "",
		"password\n":                          "",
		"password\npublickey ssh-rsa AAAA\n":  "",
		"keyboard-interactive publickey ssh ": "",
		"":                                    "",
	} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := usedKey(file); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: got %q, %v", content, got, err)
		}
	}
}

func TestRelay(t *testing.T) {
	panel, login := net.Pipe()
	defer panel.Close()
	keys, typed := io.Pipe()
	defer typed.Close()
	resized := make(chan os.Signal, 1)
	var screen bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- relay(login, sshlogin.Hello{Key: "k", IP: "192.0.2.1", Size: sshlogin.Size{Cols: 80, Rows: 24}}, keys, &screen, resized,
			func() (sshlogin.Size, error) { return sshlogin.Size{Cols: 100, Rows: 40}, nil })
	}()
	buffer := make([]byte, sshlogin.MaxContent)
	expect := func(want byte, content string) {
		t.Helper()
		if kind, got, err := sshlogin.Read(panel, buffer); err != nil || kind != want || string(got) != content {
			t.Fatalf("%c %s %v, want %c %s", kind, got, err, want, content)
		}
	}
	hello, _ := json.Marshal(sshlogin.Hello{Key: "k", IP: "192.0.2.1", Size: sshlogin.Size{Cols: 80, Rows: 24}})
	expect(sshlogin.KindHello, string(hello))
	go func() { _, _ = typed.Write([]byte("\x03")) }()
	expect(sshlogin.KindData, "\x03")
	resized <- unix.SIGWINCH
	expect(sshlogin.KindSize, `{"cols":100,"rows":40}`)
	_ = sshlogin.Write(panel, sshlogin.KindData, []byte("$ "))
	_ = sshlogin.Write(panel, sshlogin.KindEnd, []byte("This site is suspended."))
	if err := <-done; err == nil || err.Error() != "This site is suspended." || screen.String() != "$ \r\n" {
		t.Errorf("%v, screen %q", err, &screen)
	}
}

func TestRelayWhenThePanelIsGone(t *testing.T) {
	panel, login := net.Pipe()
	go func() {
		_, _, _ = sshlogin.Read(panel, make([]byte, sshlogin.MaxContent))
		panel.Close()
	}()
	if relay(login, sshlogin.Hello{}, strings.NewReader(""), io.Discard, nil, nil) == nil {
		t.Error("a lost connection looks like a normal end")
	}
}
