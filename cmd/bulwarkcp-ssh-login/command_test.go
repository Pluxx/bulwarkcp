package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/sshlogin"
)

func TestRelayCommand(t *testing.T) {
	panel, login := net.Pipe()
	defer panel.Close()
	command := "echo 'a\"b' $HOME %h\n" + strings.Repeat("x", 100<<10)
	var out, problems bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- relayCommand(login, sshlogin.Hello{Key: "k", Command: true}, command, strings.NewReader("input"), &out, &problems)
	}()
	got, input, buffer := "", "", make([]byte, sshlogin.MaxContent)
	for ended := false; !ended; {
		kind, content, err := sshlogin.Read(panel, buffer)
		if err != nil {
			t.Fatal(err)
		}
		switch kind {
		case sshlogin.KindHello:
			var hello sshlogin.Hello
			if json.Unmarshal(content, &hello) != nil || !hello.Command {
				t.Fatalf("hello %s", content)
			}
		case sshlogin.KindCommand:
			got += string(content)
		case sshlogin.KindData:
			input += string(content)
		case sshlogin.KindInputEnd:
			ended = true
		}
	}
	if got != command || input != "input" {
		t.Fatalf("a command of %d bytes, input %q", len(got), input)
	}
	_ = sshlogin.Write(panel, sshlogin.KindData, []byte("out"))
	_ = sshlogin.Write(panel, sshlogin.KindError, []byte("err"))
	_ = sshlogin.Write(panel, sshlogin.KindExit, []byte("23"))
	if err := <-done; !errors.Is(err, exitCode(23)) || out.String() != "out" || problems.String() != "err" {
		t.Fatalf("%v, %q, %q", err, &out, &problems)
	}
}

func TestRelayCommandRefused(t *testing.T) {
	panel, login := net.Pipe()
	defer panel.Close()
	go func() {
		go func() { _, _ = io.Copy(io.Discard, panel) }()
		_ = sshlogin.Write(panel, sshlogin.KindEnd, []byte("This site is suspended."))
	}()
	if err := relayCommand(login, sshlogin.Hello{}, "id", strings.NewReader(""), io.Discard, io.Discard); err == nil || err.Error() != "This site is suspended." {
		t.Fatal(err)
	}
}

func TestLostReaderIsNoticed(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	gone := make(chan struct{})
	go func() { waitUntilUnread(w); close(gone) }()
	select {
	case <-gone:
		t.Fatal("somebody still reads")
	case <-time.After(50 * time.Millisecond):
	}
	r.Close()
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("not noticed")
	}
}
