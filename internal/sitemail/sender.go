package sitemail

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

// Receive is what systemd starts for each connection, with the socket as the input. It ends after one message.
func Receive(socket *os.File) error {
	if err := hide(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), TimeLimit)
	defer cancel()
	uid, err := peerUID(socket) // before FileConn, which works with a copy
	if err != nil {
		return err
	}
	conn, err := net.FileConn(socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	s, err := setUp(uid)
	if err != nil {
		return errors.Join(err, answer(conn, err))
	}
	return answer(conn, s.handle(ctx, conn))
}

type sender struct {
	relay  Relay
	site   Site
	ledger ledger
	roots  *x509.CertPool // nil: those of the server
}

func setUp(uid int) (s sender, err error) {
	if err := errors.Join(credential(RelayCredential, &s.relay), credential(SiteCredential, &s.site)); err != nil {
		return s, err
	}
	if err := s.relay.Check(); err != nil {
		return s, err
	}
	if s.site.UID <= 0 || uid != s.site.UID { // the rights of the socket keep others out already
		return s, refuse("This is the way out for the mail of another site.")
	}
	s.ledger.dir = os.Getenv("STATE_DIRECTORY")
	if !filepath.IsAbs(s.ledger.dir) {
		return s, errors.New("there is no place for the counts")
	}
	return s, onlyTo(s.relay.Port)
}

func credential(name string, out any) error {
	raw, err := os.ReadFile(filepath.Join(os.Getenv("CREDENTIALS_DIRECTORY"), name)) //nolint:gosec // systemd sets the folder
	if err != nil {
		return fmt.Errorf("read the settings: %w", err)
	}
	return json.Unmarshal(raw, out)
}

func (s sender) handle(ctx context.Context, conn io.ReadWriter) error {
	if _, err := conn.Write([]byte{ready}); err != nil {
		return err
	}
	now := time.Now()
	m, body, err := s.read(conn, now)
	if err != nil {
		return s.note(err, now)
	}
	if err := s.ledger.take(s.relay.HourlyLimit, len(m.recipients), now); err != nil { // counted as refused
		return err
	}
	if err := deliver(ctx, s.relay, m, body, s.roots); err != nil {
		return s.note(err, time.Now())
	}
	_ = s.ledger.sent(time.Now()) // the message is on its way, so this isn't the site's concern
	return nil
}

func (s sender) read(conn io.Reader, now time.Time) (letter, io.Reader, error) {
	envelope, err := readEnvelope(conn)
	if err != nil {
		return letter{}, nil, err
	}
	body := bufio.NewReader(&plainLines{r: &pieces{r: conn, limit: MaxMessage}})
	fields, err := readHeader(body)
	if err != nil {
		return letter{}, nil, err
	}
	m, err := compose(fields, envelope, s.site, s.relay, now)
	return m, body, err
}

func (s sender) note(cause error, now time.Time) error {
	return errors.Join(cause, s.ledger.failed(cause, now))
}

func answer(w io.Writer, failure error) error {
	reply := Reply{OK: failure == nil}
	if failure != nil {
		reply.Message, _ = textOf(failure)
	}
	return json.NewEncoder(w).Encode(reply)
}

type TestInput struct {
	To string `json:"to"`
}

// Test sends one message with the settings of the owner. No site is involved.
func Test(in io.Reader, out io.Writer) error {
	if err := hide(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return answer(out, sendTest(ctx, in))
}

func sendTest(ctx context.Context, in io.Reader) error {
	var job TestInput
	if json.NewDecoder(io.LimitReader(in, maxReply)).Decode(&job) != nil || !PlainAddress(job.To) {
		return refuse("There is no address for the test message.")
	}
	var relay Relay
	if err := credential(RelayCredential, &relay); err != nil {
		return err
	}
	if err := relay.Check(); err != nil {
		return err
	}
	if err := onlyTo(relay.Port); err != nil {
		return err
	}
	return deliver(ctx, relay, testLetter(relay, job.To, time.Now()), &emptyReader{}, nil)
}

func testLetter(relay Relay, to string, now time.Time) letter {
	m, _ := compose([]field{{"To", " <" + to + ">"}, {"Subject", " Test message from BulwarkCP"}, {"Auto-Submitted", " auto-generated"},
		{"Content-Type", " text/plain; charset=utf-8"}}, Envelope{Recipients: []string{to}}, Site{}, relay, now)
	m.header += "This server can send messages through your mail provider.\n"
	return m
}

type emptyReader struct{}

func (emptyReader) Read([]byte) (int, error) { return 0, io.EOF }
