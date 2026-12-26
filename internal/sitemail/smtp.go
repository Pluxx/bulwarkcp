package sitemail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

const dialTime = 20 * time.Second

// deliver hands a message to the provider. Whatever goes wrong before the end closes the connection without the final dot, so the provider
// drops what it has.
func deliver(ctx context.Context, relay Relay, m letter, body io.Reader, roots *x509.CertPool) error {
	conn, err := (&net.Dialer{Timeout: dialTime}).DialContext(ctx, "tcp", net.JoinHostPort(relay.Host, strconv.Itoa(relay.Port)))
	if err != nil {
		return networkError(err)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	client, err := encrypted(conn, relay, roots)
	if err != nil {
		return err
	}
	if err := signIn(client, relay); err != nil {
		return err
	}
	if err := client.Mail(m.from); err != nil {
		return smtpError("sender", err)
	}
	for _, to := range m.recipients {
		if err := client.Rcpt(to); err != nil {
			return smtpError("recipient", err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return smtpError("message", err)
	}
	if _, err := io.Copy(w, io.MultiReader(strings.NewReader(m.header), body)); err != nil {
		var refusal *Refusal
		if errors.As(err, &refusal) { // from the side of the site
			return err
		}
		return networkError(err)
	}
	if err := w.Close(); err != nil {
		return smtpError("message", err)
	}
	_ = client.Quit()
	return nil
}

// encrypted never goes on without TLS and a valid certificate.
func encrypted(conn net.Conn, relay Relay, roots *x509.CertPool) (*smtp.Client, error) {
	settings := &tls.Config{ServerName: relay.Host, MinVersion: tls.VersionTLS12, RootCAs: roots}
	if relay.Security == TLS {
		conn = tls.Client(conn, settings)
	}
	client, err := smtp.NewClient(conn, relay.Host)
	if err != nil {
		return nil, smtpError("connection", err)
	}
	if err := client.Hello(relay.Sender[strings.LastIndexByte(relay.Sender, '@')+1:]); err != nil {
		return nil, smtpError("greeting", err)
	}
	if relay.Security == TLS {
		return client, nil
	}
	if ok, _ := client.Extension("STARTTLS"); !ok {
		return nil, refuse("The mail provider offers no encryption on this port, so nothing was sent.")
	}
	if err := client.StartTLS(settings); err != nil {
		return nil, smtpError("encryption", err)
	}
	if _, ok := client.TLSConnectionState(); !ok {
		return nil, refuse("The connection to the mail provider is not encrypted, so nothing was sent.")
	}
	return client, nil
}

func signIn(client *smtp.Client, relay Relay) error {
	if relay.Username == "" {
		return nil
	}
	_, offered := client.Extension("AUTH")
	ways := strings.Fields(strings.ToUpper(offered))
	var auth smtp.Auth
	for _, way := range ways {
		if way == "PLAIN" {
			auth = smtp.PlainAuth("", relay.Username, relay.Password, relay.Host)
			break
		}
		if way == "LOGIN" {
			auth = loginAuth{relay}
		}
	}
	if auth == nil {
		return &Refusal{Text: SignInFailed + ": it offers none with user name and password.", SignIn: true}
	}
	err := client.Auth(auth)
	var reply *textproto.Error
	if errors.As(err, &reply) && reply.Code >= 500 {
		return &Refusal{Text: fmt.Sprintf("%s: it refused the user name or password (%d).", SignInFailed, reply.Code), SignIn: true}
	}
	if err != nil {
		return smtpError("sign-in", err)
	}
	return nil
}

// loginAuth is the older way that some large providers still ask for. It is used over TLS only, see encrypted.
type loginAuth struct{ relay Relay }

func (a loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS || server.Name != a.relay.Host {
		return "", nil, errors.New("not encrypted")
	}
	return "LOGIN", nil, nil
}

func (a loginAuth) Next(question []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimRight(string(question), ": ")) {
	case "username", "user name":
		return []byte(a.relay.Username), nil
	case "password":
		return []byte(a.relay.Password), nil
	}
	return nil, errors.New("unknown question")
}

// smtpError keeps the text of the provider out: it often quotes addresses.
func smtpError(what string, err error) error {
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return refuse(fmt.Sprintf("The mail provider refused the %s (%d).", what, reply.Code))
	}
	return networkError(err)
}

func networkError(err error) error {
	var (
		name *net.DNSError
		cert *tls.CertificateVerificationError
	)
	switch {
	case errors.As(err, &cert):
		return refuse("The certificate of the mail provider is not valid for its name, so nothing was sent.")
	case errors.As(err, &name):
		return refuse("The name of the mail provider could not be found.")
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return refuse("The mail provider did not answer in time.")
	}
	return refuse("The connection to the mail provider failed.")
}

func isTimeout(err error) bool {
	var n net.Error
	return errors.As(err, &n) && n.Timeout()
}
