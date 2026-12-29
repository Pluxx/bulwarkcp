package sftplink

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/validate"
)

func anywhere(string, string, syscall.RawConn) error { return nil }

// server echoes what its SFTP service gets, in capitals.
func server(t *testing.T, authorized func() string) (repository string) {
	t.Helper()
	seed, _, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if c.User() != "me" || string(password) != "right" {
				return nil, errors.New("no")
			}
			return nil, nil
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if FormatKey(key) != authorized() {
				return nil, errors.New("no")
			}
			return nil, nil
		},
	}
	config.AddHostKey(signer(t, seed))
	config.AddHostKey(certified(t, signer(t, seed)))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serve(conn, config)
		}
	}()
	return "sftp://me@" + listener.Addr().String() + "/backups"
}

// certified is the same key with a host certificate, which clients prefer unless told otherwise.
func certified(t *testing.T, host ssh.Signer) ssh.Signer {
	t.Helper()
	certificate := &ssh.Certificate{Key: host.PublicKey(), CertType: ssh.HostCert, ValidPrincipals: []string{"127.0.0.1"}, ValidBefore: ssh.CertTimeInfinity}
	if err := certificate.SignCert(rand.Reader, host); err != nil {
		t.Fatal(err)
	}
	out, err := ssh.NewCertSigner(certificate, host)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func signer(t *testing.T, seed string) ssh.Signer {
	t.Helper()
	private, err := keyOf(seed)
	if err != nil {
		t.Fatal(err)
	}
	return private
}

func serve(conn net.Conn, config *ssh.ServerConfig) {
	defer conn.Close()
	_, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for next := range channels {
		channel, asked, err := next.Accept()
		if err != nil {
			return
		}
		for r := range asked {
			ok := r.Type == "subsystem" && strings.HasSuffix(string(r.Payload), "sftp")
			_ = r.Reply(ok, nil)
			if ok {
				got, _ := io.ReadAll(channel)
				_, _ = channel.Write(bytes.ToUpper(got))
				channel.Close()
			}
		}
	}
}

func TestLink(t *testing.T) {
	authorized := ""
	seed, public, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	authorized = public
	repository := server(t, func() string { return authorized })
	link := Link{Guard: anywhere}
	known, fingerprint, err := link.HostKey(t.Context(), repository)
	if err != nil || !strings.HasPrefix(known, "ssh-ed25519 ") || !strings.HasPrefix(fingerprint, "SHA256:") {
		t.Fatal(known, fingerprint, err)
	}
	_, other, _ := NewKey()
	otherSeed, _, _ := NewKey()
	for name, test := range map[string]struct {
		env  map[string]string
		want error
	}{
		"password":       {map[string]string{HostKeyVar: known, PasswordVar: "right"}, nil},
		"key":            {map[string]string{HostKeyVar: known, KeyVar: seed}, nil},
		"wrong password": {map[string]string{HostKeyVar: known, PasswordVar: "wrong"}, ErrSignIn},
		"wrong key":      {map[string]string{HostKeyVar: known, KeyVar: otherSeed}, ErrSignIn},
		"other server":   {map[string]string{HostKeyVar: other, PasswordVar: "right"}, ErrHostKey},
		"other kind":     {map[string]string{HostKeyVar: rsaKey, PasswordVar: "right"}, ErrHostKey},
	} {
		var out bytes.Buffer
		err := link.Run(t.Context(), repository, func(n string) string { return test.env[n] }, strings.NewReader("hello"), &out)
		if !errors.Is(err, test.want) || test.want == nil && (err != nil || out.String() != "HELLO") {
			t.Errorf("%s: %v, %q", name, err, out.String())
		}
	}
	if err := link.Run(t.Context(), repository, func(n string) string { return map[string]string{PasswordVar: "right"}[n] }, nil, nil); err == nil {
		t.Error("connected without knowing the key of the server")
	}
	if _, _, err := New().HostKey(t.Context(), repository); !errors.Is(err, validate.ErrStorageIsHere) {
		t.Errorf("a server on this machine: %v", err)
	}
}

const rsaKey = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCgIyIHOMxH8qjKOfcwvotWnvLc13MOY167FcQztMIntRnPjdgciZnT/CSIClEDPBQgrxjZbIcwg7Jqv3MF6yG+Awkryq0HF5tH5ne7UbgfMWSqWCNrguSak+WpVFCELZtLEp5eoRfp8F3AigsCWVgqeLg/+tkwIDX0sOBfsr5C0hTn35C2miKLZX03hasQt7t3TXZ1oFa1HXvrxJJHjEcwmLJicn1HsLxj9QhTTkE4cD8jq6lz4Bvouklu8XlKYw0Vjy+7X0IzaCZr8LeFLcxuHEIvzH2J2tJg36CgdLSLfXZGjBNgxXpWpBMkspRiHYC/xn5zvznMMqZsJaa7jXGp"
