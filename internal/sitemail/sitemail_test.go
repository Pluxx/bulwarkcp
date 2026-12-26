package sitemail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"net"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	relay = Relay{Host: "mail.example.org", Port: 587, Security: STARTTLS, Username: "me", Password: "secret", Sender: "server@panel.example", HourlyLimit: 3}
	site  = Site{Name: "shop", UID: 1001, Domains: []string{"shop.example", "*.wild.example"}}
	noon  = time.Date(2026, 12, 26, 12, 5, 0, 0, time.UTC)
)

func read(t *testing.T, message string, e Envelope) (letter, string, error) {
	t.Helper()
	body := bufio.NewReader(&plainLines{r: strings.NewReader(message)})
	fields, err := readHeader(body)
	if err != nil {
		return letter{}, "", err
	}
	m, err := compose(fields, e, site, relay, noon)
	rest, _ := io.ReadAll(body)
	return m, string(rest), err
}

func TestIdentity(t *testing.T) {
	const to = "To: a@b.example\n"
	for name, c := range map[string]struct {
		header     string
		envelope   Envelope
		from       string // of the header
		replyTo    string
		returnPath string
	}{
		"own domain":              {header: "From: Shop <info@shop.example>\n", from: `"Shop" <info@shop.example>`, returnPath: "info@shop.example"},
		"case":                    {header: "FROM: <info@SHOP.example>\n", from: `<info@SHOP.example>`, returnPath: "info@SHOP.example"},
		"wildcard":                {header: "From: x@a.wild.example\n", from: `<x@a.wild.example>`, returnPath: "x@a.wild.example"},
		"above the wildcard":      {header: "From: x@wild.example\n", from: `<server@panel.example>`, replyTo: "x@wild.example", returnPath: "server@panel.example"},
		"none":                    {from: `<server@panel.example>`, returnPath: "server@panel.example"},
		"other site":              {header: "From: Bank <boss@bank.example>\n", from: `"Bank" <server@panel.example>`, replyTo: "boss@bank.example", returnPath: "server@panel.example"},
		"ends the same":           {header: "From: x@evilshop.example\n", from: `<server@panel.example>`, replyTo: "x@evilshop.example", returnPath: "server@panel.example"},
		"own answer address":      {header: "From: x@bank.example\nReply-To: y@else.example\n", from: `<server@panel.example>`, replyTo: "y@else.example", returnPath: "server@panel.example"},
		"two":                     {header: "From: info@shop.example\nFrom: boss@bank.example\n", from: `<server@panel.example>`, returnPath: "server@panel.example"},
		"two in one":              {header: "From: info@shop.example, boss@bank.example\n", from: `<server@panel.example>`, returnPath: "server@panel.example"},
		"address as the name":     {header: "From: \"boss@bank.example\" <info@shop.example>\n", from: `<info@shop.example>`, returnPath: "info@shop.example"},
		"hidden in a second line": {header: "From: info@shop.example\r\n (x)\r\n , boss@bank.example\n", from: `<server@panel.example>`, returnPath: "server@panel.example"},
		"only an option":          {envelope: Envelope{From: "bounce@shop.example", Name: "Shop"}, from: `"Shop" <bounce@shop.example>`, returnPath: "bounce@shop.example"},
		"own option":              {header: "From: info@shop.example\n", envelope: Envelope{From: "bounce@shop.example"}, from: `<info@shop.example>`, returnPath: "bounce@shop.example"},
		"foreign option":          {header: "From: info@shop.example\n", envelope: Envelope{From: "boss@bank.example"}, from: `<info@shop.example>`, returnPath: "info@shop.example"},
		"broken option":           {envelope: Envelope{From: "x@shop.example>\r\nRCPT TO:<y@z.example"}, from: `<server@panel.example>`, returnPath: "server@panel.example"},
		"old character set":       {header: "From: =?windows-1252?Q?M=FCller?= <info@shop.example>\n", from: `"M?ller" <info@shop.example>`, returnPath: "info@shop.example"},
	} {
		t.Run(name, func(t *testing.T) {
			c.envelope.FromHeader = true
			m, _, err := read(t, to+c.header+"Sender: boss@bank.example\nReturn-Path: <boss@bank.example>\nResent-From: boss@bank.example\n\nx", c.envelope)
			if err != nil {
				t.Fatal(err)
			}
			header, err := textproto.NewReader(bufio.NewReader(strings.NewReader(m.header))).ReadMIMEHeader()
			if err != nil {
				t.Fatal(err)
			}
			if got := header["From"]; len(got) != 1 || got[0] != c.from {
				t.Errorf("From %q", got)
			}
			if got := strings.Trim(header.Get("Reply-To"), "<>"); got != c.replyTo || len(header["Reply-To"]) > 1 {
				t.Errorf("Reply-To %q", header["Reply-To"])
			}
			if m.from != c.returnPath {
				t.Errorf("return path %q", m.from)
			}
			if header.Get("Sender")+header.Get("Return-Path")+header.Get("Resent-From") != "" {
				t.Error("another sender got through")
			}
		})
	}
}

func TestReceivers(t *testing.T) {
	for name, c := range map[string]struct {
		header  string
		args    []string
		options bool // without -t
		want    string
		wrong   string
	}{
		"all fields":          {header: "To: A <a@x.example>, \"B, C\" <b@x.example>\nCc: c@x.example\nBCC: d@x.example", args: []string{"e@x.example"}, want: "e@x.example a@x.example b@x.example c@x.example d@x.example"},
		"without -t":          {header: "To: a@x.example\nBcc: d@x.example", args: []string{"e@x.example"}, options: true, want: "e@x.example"},
		"twice":               {header: "To: a@x.example, A@X.example", want: "a@x.example"},
		"empty and a rest":    {header: "To: \nCc: a@x.example;", want: "a@x.example"},
		"colon in a name":     {header: "To: \"a: b\" <a@x.example>", want: "a@x.example"},
		"group":               {header: "To: undisclosed-recipients:;\nBcc: a@x.example", want: "a@x.example"},
		"none":                {header: "Subject: x", wrong: "no recipient"},
		"not an address":      {header: "To: everybody", wrong: "field To"},
		"command in an entry": {header: "To: a@x.example", args: []string{"b@x.example>\r\nDATA"}, wrong: "not an email address"},
		"quoted":              {header: "To: \"a b\"@x.example", wrong: "not an email address"},
		"too many":            {header: "To: a@x.example" + manyAddresses(50), wrong: "50 recipients"},
	} {
		t.Run(name, func(t *testing.T) {
			m, _, err := read(t, c.header+"\n\nx", Envelope{Recipients: c.args, FromHeader: !c.options})
			if c.wrong != "" {
				if err == nil || !strings.Contains(err.Error(), c.wrong) || strings.Contains(err.Error(), "example") {
					t.Fatalf("%v", err)
				}
				return
			}
			if err != nil || strings.Join(m.recipients, " ") != c.want {
				t.Fatalf("%q %v", m.recipients, err)
			}
			if strings.Contains(strings.ToLower(m.header), "bcc") || strings.Contains(m.header, "d@x.example") {
				t.Errorf("a hidden recipient is visible:\n%s", m.header)
			}
		})
	}
}

func manyAddresses(n int) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(", n" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "@x.example")
	}
	return b.String()
}

func TestHeaderThatOthersReadDifferentlyIsRefused(t *testing.T) {
	for name, header := range map[string]string{
		"space before the colon": "Bcc : a@x.example",
		"no colon":               "hello",
		"starts folded":          " To: a@x.example",
		"control character":      "Subject: a\x00b",
		"other letters":          "Fröm: a@x.example",
		"too long":               "X: " + strings.Repeat("a", maxHeader),
		"too many":               strings.Repeat("X: a\n", maxFields+1) + "Y: b",
	} {
		if _, _, err := read(t, header+"\n\nx", Envelope{Recipients: []string{"a@x.example"}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	m, body, err := read(t, "From x Sat Dec 26\nSubject: a\rBcc: hidden@x.example\r\n\r\nline\rend\n.\r\nQUIT", Envelope{Recipients: []string{"a@x.example"}})
	if err != nil || strings.Contains(m.header, "hidden") || !strings.Contains(m.header, "Subject: a\n") || body != "line\nend\n.\nQUIT" {
		t.Errorf("%q %q %v", m.header, body, err)
	}
}

func TestPiecesNeedTheirEnd(t *testing.T) {
	send := func(end bool, parts ...string) *pieces {
		var b bytes.Buffer
		for _, p := range parts {
			_ = writePiece(&b, []byte(p))
		}
		if end {
			_ = writePiece(&b, nil)
		}
		return &pieces{r: &b, limit: 10}
	}
	if got, err := io.ReadAll(send(true, "abc", "de")); err != nil || string(got) != "abcde" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := io.ReadAll(send(false, "abc")); !errors.Is(err, errCut) {
		t.Errorf("a program that died: %v", err)
	}
	if _, err := io.ReadAll(&pieces{r: strings.NewReader("\x00\x00\x00\x05ab"), limit: 10}); !errors.Is(err, errCut) {
		t.Errorf("half a piece: %v", err)
	}
	if _, err := io.ReadAll(send(true, "abcdef", "ghijk")); !errors.Is(err, errTooLarge) {
		t.Errorf("too large: %v", err)
	}
	if _, err := io.ReadAll(&pieces{r: strings.NewReader("\xff\xff\xff\xffab"), limit: 10}); !errors.Is(err, errProtocol) {
		t.Errorf("huge piece: %v", err)
	}
}

func TestLimitHoldsInEveryHour(t *testing.T) {
	l := ledger{t.TempDir()}
	take := func(at time.Time) bool { return l.take(3, 1, at) == nil }
	if !take(noon) || !take(noon.Add(30*time.Minute)) || !take(noon.Add(50*time.Minute)) || take(noon.Add(55*time.Minute)) || take(noon.Add(time.Hour)) {
		t.Error("the limit is not kept")
	}
	if !take(noon.Add(71*time.Minute)) || take(noon.Add(72*time.Minute)) {
		t.Error("the first place is not free again")
	}
	if other := (ledger{t.TempDir()}); other.take(3, 2, noon) != nil || other.take(3, 2, noon) == nil || other.take(3, 1, noon) != nil {
		t.Error("recipients are not what counts")
	}
	if err := errors.Join(l.sent(noon), l.failed(&Refusal{Text: "x", SignIn: true}, noon)); err != nil {
		t.Fatal(err)
	}
	c, err := ReadCounts(l.dir)
	if err != nil || !c.SignIn || c.LastError == "" {
		t.Fatalf("%+v %v", c, err)
	}
	if day := c.Day(noon.Add(2 * time.Hour)); day != (Numbers{Taken: 4, Sent: 1, Failed: 1, Refused: 3}) {
		t.Errorf("%+v", day)
	}
	if day := c.Day(noon.Add(30 * time.Hour)); day != (Numbers{}) || c.LastError != "" || len(c.Steps) != 0 {
		t.Errorf("nothing is forgotten: %+v %+v", day, c)
	}
	if c, err := ReadCounts(t.TempDir() + "/none"); err != nil || c.Day(noon) != (Numbers{}) {
		t.Error("a site that never sent anything")
	}
}

func TestArguments(t *testing.T) {
	e, err := parseArgs([]string{"-t", "-i", "-oi", "-fbounce@shop.example", "-F", "Shop", "-O", "x=y", "--", "-a@x.example"})
	if err != nil || !e.FromHeader || e.From != "bounce@shop.example" || e.Name != "Shop" || !slices.Equal(e.Recipients, []string{"-a@x.example"}) {
		t.Errorf("%+v %v", e, err)
	}
	if e, err := parseArgs([]string{"-f", "<a@b.example>", "c@d.example"}); err != nil || e.From != "a@b.example" || len(e.Recipients) != 1 {
		t.Errorf("%+v %v", e, err)
	}
	for _, wrong := range [][]string{{}, {"-i"}, {"-bs"}, {"-f"}, {"-C/etc/passwd", "a@b.example"}, {"-t", "-X"}} {
		if _, err := parseArgs(wrong); err == nil {
			t.Errorf("%q accepted", wrong)
		}
	}
}

// provider is a mail server for one connection.
type provider struct {
	t         *testing.T
	security  string
	noTLS     bool
	mechanism string
	refuse    string // a command that it refuses
	log       []string
	message   string
	complete  bool
}

func certificateFor(t *testing.T, name string) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func (p *provider) serve(conn net.Conn, settings *tls.Config) {
	defer conn.Close()
	secure := p.security == TLS
	if secure {
		conn = tls.Server(conn, settings)
	}
	r, w := bufio.NewReader(conn), conn
	say := func(s string) { _, _ = io.WriteString(w, s+"\r\n") }
	say("220 hello")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		p.log = append(p.log, line)
		verb := strings.ToUpper(strings.Fields(line + " x")[0])
		if verb == p.refuse {
			say("550 no, secret@address.example")
			continue
		}
		switch verb {
		case "EHLO":
			say("250-me")
			if secure {
				say("250 AUTH " + p.mechanism)
			} else if p.noTLS {
				say("250 AUTH PLAIN LOGIN")
			} else {
				say("250 STARTTLS")
			}
		case "STARTTLS":
			say("220 go")
			conn = tls.Server(conn, settings)
			r, w, secure = bufio.NewReader(conn), conn, true
		case "AUTH":
			if strings.HasPrefix(line, "AUTH LOGIN") {
				for _, question := range []string{"Username:", "Password:"} {
					say("334 " + base64.StdEncoding.EncodeToString([]byte(question)))
					answer, _ := r.ReadString('\n')
					text, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(answer))
					p.log = append(p.log, string(text))
				}
			}
			say("235 ok")
		case "DATA":
			say("354 go")
			var b strings.Builder
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if line == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(line, "."))
			}
			p.message, p.complete = b.String(), true
			say("250 taken")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (p *provider) run(certificateName string, body io.Reader) error {
	p.t.Helper()
	cert, pool := certificateFor(p.t, certificateName)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		p.t.Fatal(err)
	}
	defer l.Close()
	var wait sync.WaitGroup
	wait.Go(func() {
		if conn, err := l.Accept(); err == nil {
			p.serve(conn, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		}
	})
	r := relay
	r.Host, r.Port, r.Security = "localhost", l.Addr().(*net.TCPAddr).Port, p.security
	ctx, cancel := context.WithTimeout(p.t.Context(), 5*time.Second)
	defer cancel()
	err = deliver(ctx, r, letter{from: "info@shop.example", recipients: []string{"a@x.example", "b@x.example"}, header: "Subject: x\n\n"}, body, pool)
	wait.Wait()
	return err
}

func TestDelivery(t *testing.T) {
	for _, c := range []struct{ security, mechanism, auth string }{{STARTTLS, "LOGIN PLAIN", "AUTH PLAIN "}, {TLS, "LOGIN XOAUTH2", "AUTH LOGIN"}} {
		p := &provider{t: t, security: c.security, mechanism: c.mechanism}
		if err := p.run("localhost", strings.NewReader("one\n.\n..two\n")); err != nil {
			t.Fatal(c.security, err)
		}
		if p.message != "Subject: x\r\n\r\none\r\n.\r\n..two\r\n" {
			t.Errorf("%q", p.message)
		}
		all := strings.Join(p.log, "\n")
		for _, want := range []string{c.auth, "MAIL FROM:<info@shop.example>", "RCPT TO:<a@x.example>", "RCPT TO:<b@x.example>"} {
			if !strings.Contains(all, want) {
				t.Errorf("%s: no %s in\n%s", c.security, want, all)
			}
		}
	}
}

func TestNothingLeavesWithoutASafeConnection(t *testing.T) {
	for name, c := range map[string]struct {
		provider provider
		host     string
		want     string
		signIn   bool
	}{
		"no encryption":     {provider{noTLS: true}, "localhost", "no encryption", false},
		"wrong certificate": {provider{}, "other.example", "certificate", false},
		"wrong with TLS":    {provider{security: TLS}, "other.example", "certificate", false},
		"wrong password":    {provider{mechanism: "PLAIN", refuse: "AUTH"}, "localhost", "refused the user name or password (550)", true},
		"no way to sign in": {provider{mechanism: "GSSAPI"}, "localhost", "offers none", true},
		"recipient":         {provider{mechanism: "PLAIN", refuse: "RCPT"}, "localhost", "refused the recipient (550)", false},
	} {
		p := c.provider
		p.t = t
		if p.security == "" {
			p.security = STARTTLS
		}
		text, signIn := textOf(p.run(c.host, strings.NewReader("x")))
		if !strings.Contains(text, c.want) || signIn != c.signIn || strings.Contains(text, "address.example") || p.complete {
			t.Errorf("%s: %q", name, text)
		}
		if log := strings.Join(p.log, "\n"); c.want == "no encryption" && strings.Contains(log, "AUTH") {
			t.Errorf("the password went out in the clear:\n%s", log)
		}
	}
}

func TestHalfAMessageIsNotDelivered(t *testing.T) {
	p := &provider{t: t, security: STARTTLS, mechanism: "PLAIN"}
	if err := p.run("localhost", io.MultiReader(strings.NewReader("one\n"), &pieces{r: strings.NewReader("\x00\x00")})); !errors.Is(err, errCut) || p.complete {
		t.Errorf("%v, delivered %v", err, p.complete)
	}
}
