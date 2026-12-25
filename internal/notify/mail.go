package notify

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"

	"bulwarkcp/internal/netguard"
)

type dialer = func(ctx context.Context, network, address string) (net.Conn, error)

// mail always encrypts: port 465 from the start, all others with STARTTLS.
func (s Sender) mail(ctx context.Context, c Config, m Message) error {
	port := c["port"]
	if port == "" {
		port = "587"
	}
	conn, err := s.dialer()(ctx, "tcp", net.JoinHostPort(c["host"], port))
	if err != nil {
		return errors.New(netguard.Explain(err))
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	settings := &tls.Config{ServerName: c["host"], MinVersion: tls.VersionTLS12}
	if port == "465" {
		conn = tls.Client(conn, settings)
	}
	client, err := smtp.NewClient(conn, c["host"])
	if err != nil {
		return mailError("greeting", err)
	}
	defer client.Close()
	if port != "465" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("The mail server offers no encryption on this port. Try port 465.") //nolint:staticcheck // shown to the user
		}
		if err := client.StartTLS(settings); err != nil {
			return mailError("encryption", err)
		}
	}
	if c["username"] != "" {
		if err := client.Auth(smtp.PlainAuth("", c["username"], c["password"], c["host"])); err != nil {
			return mailError("sign-in", err)
		}
	}
	from, err := mail.ParseAddress(c["from"])
	if err != nil {
		return errors.New("The sender isn't a valid address.") //nolint:staticcheck // shown to the user
	}
	to, err := mail.ParseAddressList(c["to"])
	if err != nil {
		return errors.New("The receivers aren't valid addresses.") //nolint:staticcheck // shown to the user
	}
	if err := client.Mail(from.Address); err != nil {
		return mailError("sender", err)
	}
	for _, a := range to {
		if err := client.Rcpt(a.Address); err != nil {
			return mailError("receiver", err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return mailError("message", err)
	}
	if _, err := w.Write(mailText(from, to, m)); err != nil {
		return mailError("message", err)
	}
	if err := w.Close(); err != nil {
		return mailError("message", err)
	}
	_ = client.Quit()
	return nil
}

func mailText(from *mail.Address, to []*mail.Address, m Message) []byte {
	names := make([]string, len(to))
	for i, a := range to {
		names[i] = a.String()
	}
	var b strings.Builder
	for _, h := range [][2]string{
		{"From", from.String()}, {"To", strings.Join(names, ", ")}, {"Subject", mime.QEncoding.Encode("utf-8", m.headline())}, {"Date", m.At.Format(time.RFC1123Z)},
		{"Auto-Submitted", "auto-generated"}, {"MIME-Version", "1.0"}, {"Content-Type", "text/plain; charset=utf-8"}, {"Content-Transfer-Encoding", "base64"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	text := base64.StdEncoding.EncodeToString([]byte(m.body() + "\n"))
	for len(text) > 76 {
		b.WriteString(text[:76] + "\r\n")
		text = text[76:]
	}
	b.WriteString(text + "\r\n")
	return []byte(b.String())
}

func mailError(step string, err error) error {
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return fmt.Errorf("The mail server refused the %s (%d).", step, reply.Code) //nolint:staticcheck,revive // shown to the user
	}
	return errors.New(netguard.Explain(err))
}
