package api

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// records looks up what a domain says about itself. Nothing found is no error.
type records interface {
	MX(ctx context.Context, domain string) ([]string, error)
	TXT(ctx context.Context, domain string) ([]string, error)
	CAA(ctx context.Context, domain string) ([]caaRecord, error)
}

type caaRecord struct {
	flags      byte
	tag, value string
}

const noMailServer = "." // how a domain says that it takes no mail (RFC 7505)

// mailDNS is replaced in tests.
var mailDNS records = serverDNS{}

// serverDNS asks the DNS servers of this server. The dot at the end of the names keeps its search domains out.
type serverDNS struct{}

func (serverDNS) MX(ctx context.Context, domain string) ([]string, error) {
	rows, err := net.DefaultResolver.LookupMX(ctx, domain+".")
	return mapAll(rows, func(m *net.MX) string {
		return fmt.Sprintf("%d %s", m.Pref, cmp.Or(strings.TrimSuffix(m.Host, "."), noMailServer))
	}), unlessMissing(err)
}

func (serverDNS) TXT(ctx context.Context, domain string) ([]string, error) {
	rows, err := net.DefaultResolver.LookupTXT(ctx, strings.TrimSuffix(domain, ".")+".")
	return rows, unlessMissing(err)
}

func unlessMissing(err error) error {
	if missing, ok := errors.AsType[*net.DNSError](err); ok && missing.IsNotFound {
		return nil
	}
	return err
}

const (
	typeCAA     = dnsmessage.Type(257)
	dnsPatience = 2 * time.Second // for one server
	maxAnswer   = 64 << 10
)

// CAA sends the question itself, because the standard library doesn't know this kind of record.
func (serverDNS) CAA(ctx context.Context, domain string) ([]caaRecord, error) {
	text, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil, fmt.Errorf("find the DNS servers: %w", err)
	}
	failure := errors.New("there is no DNS server")
	for _, server := range dnsServers(string(text)) {
		found, err := askCAA(ctx, server, domain)
		if err == nil || ctx.Err() != nil {
			return found, err
		}
		failure = err
	}
	return nil, failure
}

func dnsServers(resolvConf string) (out []string) {
	for line := range strings.Lines(resolvConf) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "nameserver" {
			if a, err := netip.ParseAddr(f[1]); err == nil {
				out = append(out, netip.AddrPortFrom(a, 53).String())
			}
		}
	}
	return out
}

func askCAA(ctx context.Context, server, domain string) ([]caaRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, dnsPatience)
	defer cancel()
	name, err := dnsmessage.NewName(domain + ".")
	if err != nil {
		return nil, err
	}
	question := dnsmessage.Question{Name: name, Type: typeCAA, Class: dnsmessage.ClassINET}
	id := uint16(rand.Uint32()) //nolint:gosec // the lower half is enough
	raw, err := (&dnsmessage.Message{Header: dnsmessage.Header{ID: id, RecursionDesired: true}, Questions: []dnsmessage.Question{question}}).Pack()
	if err != nil {
		return nil, err
	}
	for _, network := range []string{"udp", "tcp"} {
		answer, err := exchange(ctx, network, server, raw)
		if err != nil {
			return nil, fmt.Errorf("ask %s: %w", server, err)
		}
		found, cut, err := readCAA(answer, id, question)
		if err != nil || !cut {
			return found, err
		}
	}
	return nil, errors.New("the DNS answer is cut off")
}

func exchange(ctx context.Context, network, server string, question []byte) ([]byte, error) {
	conn, err := new(net.Dialer).DialContext(ctx, network, server)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if end, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(end); err != nil {
			return nil, err
		}
	}
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	answer := make([]byte, maxAnswer)
	if network == "udp" {
		if _, err := conn.Write(question); err != nil {
			return nil, err
		}
		n, err := conn.Read(answer)
		return answer[:n], err
	}
	if _, err := conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(question))), question...)); err != nil { //nolint:gosec // one short question
		return nil, err
	}
	if _, err := io.ReadFull(conn, answer[:2]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(answer))
	_, err = io.ReadFull(conn, answer[:n])
	return answer[:n], err
}

func readCAA(answer []byte, id uint16, asked dnsmessage.Question) (found []caaRecord, cut bool, err error) {
	var p dnsmessage.Parser
	h, err := p.Start(answer)
	if err != nil {
		return nil, false, fmt.Errorf("read the DNS answer: %w", err)
	}
	q, err := p.Question()
	if err != nil || h.ID != id || !h.Response || q.Type != asked.Type || !strings.EqualFold(q.Name.String(), asked.Name.String()) {
		return nil, false, errors.New("the DNS answer belongs to another question")
	}
	switch {
	case h.Truncated:
		return nil, true, nil
	case h.RCode == dnsmessage.RCodeNameError:
		return nil, false, nil
	case h.RCode != dnsmessage.RCodeSuccess:
		return nil, false, fmt.Errorf("the DNS server answered %s", h.RCode)
	}
	if err := p.SkipAllQuestions(); err != nil {
		return nil, false, err
	}
	for {
		head, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			return found, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if head.Type != typeCAA { // an alias on the way there
			if err := p.SkipAnswer(); err != nil {
				return nil, false, err
			}
			continue
		}
		body, err := p.UnknownResource()
		if err != nil {
			return nil, false, err
		}
		if len(body.Data) < 2 || len(body.Data) < 2+int(body.Data[1]) {
			return nil, false, errors.New("the DNS answer has a broken record")
		}
		end := 2 + int(body.Data[1])
		found = append(found, caaRecord{body.Data[0], string(body.Data[2:end]), string(body.Data[end:])})
	}
}
