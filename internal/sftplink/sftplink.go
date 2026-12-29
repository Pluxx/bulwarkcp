// Package sftplink connects to an SFTP server whose key is known. restic would need the ssh program for that, with keys and settings in files.
package sftplink

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/validate"
)

const timeout = 15 * time.Second

// The variables of a target.
const (
	HostKeyVar  = "SFTP_HOST_KEY" // as in a known_hosts file, without the name
	PasswordVar = "SFTP_PASSWORD"
	KeyVar      = "SFTP_KEY" // the seed of an Ed25519 key in Base64
)

var (
	ErrHostKey = errors.New("the server shows another key than the one that was accepted when this target was added. If you didn't change the server, somebody may be in between; else add the target again")
	ErrSignIn  = errors.New("the SFTP server refuses the sign-in")
	errSeen    = errors.New("seen")
)

// Address takes a target that validate.BackupRepository accepts.
func Address(repository string) (user, address string, err error) {
	u, err := url.Parse(repository)
	if err != nil || u.User == nil {
		return "", "", errors.New("not an SFTP address")
	}
	port := u.Port()
	if port == "" {
		port = "22"
	}
	return u.User.Username(), net.JoinHostPort(u.Hostname(), port), nil
}

// guard judges the address of the connection, because a name can lead anywhere.
func guard(_, address string, _ syscall.RawConn) error {
	to, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if validate.IsClosedToStorage(to.Addr()) {
		return validate.ErrStorageIsHere
	}
	return nil
}

// Link knows which addresses are refused; tests replace that.
type Link struct {
	Guard func(network, address string, c syscall.RawConn) error
}

func New() Link { return Link{Guard: guard} }

func (l Link) dial(ctx context.Context, address string, config *ssh.ClientConfig) (*ssh.Client, error) {
	dialer := net.Dialer{Timeout: timeout, Control: l.Guard}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	c, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return ssh.NewClient(c, channels, requests), conn.SetDeadline(time.Time{})
}

// plainKeys leaves out host certificates: nobody could compare their fingerprint, and a renewed one would count as another server.
var plainKeys = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}

// HostKey asks a server for its key and doesn't sign in.
func (l Link) HostKey(ctx context.Context, repository string) (line, fingerprint string, err error) {
	user, address, err := Address(repository)
	if err != nil {
		return "", "", err
	}
	var seen ssh.PublicKey
	client, err := l.dial(ctx, address, &ssh.ClientConfig{User: user, HostKeyAlgorithms: plainKeys, HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		seen = key
		return errSeen
	}})
	if client != nil {
		client.Close()
	}
	if seen == nil {
		return "", "", err
	}
	return FormatKey(seen), ssh.FingerprintSHA256(seen), nil
}

// FormatKey is one line without a comment.
func FormatKey(key ssh.PublicKey) string {
	return key.Type() + " " + base64.StdEncoding.EncodeToString(key.Marshal())
}

// NewKey makes a key for one target. The public half goes into authorized_keys of the storage.
func NewKey() (seed, public string, err error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(private.Seed()), FormatKey(signer.PublicKey()), nil
}

func keyOf(seed string) (ssh.Signer, error) {
	raw, err := base64.StdEncoding.DecodeString(seed)
	if err != nil || len(raw) != ed25519.SeedSize {
		return nil, errors.New("the key of the target is damaged")
	}
	return ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(raw))
}

func signIn(password, seed string) ([]ssh.AuthMethod, error) {
	if seed != "" {
		signer, err := keyOf(seed)
		if err != nil {
			return nil, err
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	}
	if password == "" {
		return nil, errors.New("the target has neither a password nor a key")
	}
	// Some servers ask for the password as a question.
	return []ssh.AuthMethod{ssh.Password(password), ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
		answers := make([]string, len(questions))
		for i := range answers {
			answers[i] = password
		}
		return answers, nil
	})}, nil
}

// algorithms keeps the server from showing another of its keys than the accepted one.
func algorithms(key ssh.PublicKey) []string {
	if key.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{key.Type()}
}

// Run connects in and out with the SFTP service of a target until the service ends.
func (l Link) Run(ctx context.Context, repository string, get func(name string) string, in io.Reader, out io.Writer) error {
	user, address, err := Address(repository)
	if err != nil {
		return err
	}
	known, _, _, _, err := ssh.ParseAuthorizedKey([]byte(get(HostKeyVar)))
	if err != nil {
		return errors.New("the target has no key of its server")
	}
	methods, err := signIn(get(PasswordVar), get(KeyVar))
	if err != nil {
		return err
	}
	shown := false
	client, err := l.dial(ctx, address, &ssh.ClientConfig{User: user, Auth: methods, HostKeyAlgorithms: algorithms(known), HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if FormatKey(key) != FormatKey(known) {
			return ErrHostKey
		}
		shown = true
		return nil
	}})
	switch {
	case errors.Is(err, ErrHostKey):
		return ErrHostKey
	case err != nil && noCommonKey(err):
		return ErrHostKey
	case err != nil && shown:
		return fmt.Errorf("%w: %w", ErrSignIn, err)
	case err != nil:
		return err
	}
	defer client.Close()
	defer context.AfterFunc(ctx, func() { client.Close() })() // ends the copying below
	return service(client, in, out)
}

// noCommonKey: the server no longer has a key of this kind.
func noCommonKey(err error) bool {
	return strings.Contains(err.Error(), "no common algorithm for host key")
}

func service(client *ssh.Client, in io.Reader, out io.Writer) error {
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	stdin, err := session.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return err
	}
	if err := session.RequestSubsystem("sftp"); err != nil {
		return fmt.Errorf("the server offers no SFTP: %w", err)
	}
	go func() {
		_, _ = io.Copy(stdin, in) // the service notices the end, and so does the copy below
		_ = stdin.Close()
	}()
	_, err = io.Copy(out, stdout)
	return err
}
