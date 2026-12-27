package sitemail

import (
	"bufio"
	"crypto/rand"
	"errors"
	"io"
	"mime"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"bulwarkcp/internal/lazyre"
)

const (
	maxHeader = 256 << 10
	maxFields = 1000
	maxName   = 100
)

var (
	fieldName = lazyre.New(`\A[!-9;-~]{1,100}\z`)
	address   = lazyre.New("\\A[A-Za-z0-9!#$%&'*+/=?^_{|}~.\x60-]{1,64}@[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?\\z")
)

// PlainAddress takes only what can stand in an SMTP command without quotes.
func PlainAddress(s string) bool { return len(s) <= 254 && address.MatchString(s) }

type field struct{ name, raw string } // raw is all after the colon, with folded lines

func (f field) is(name string) bool { return strings.EqualFold(f.name, name) }

// value joins folded lines.
func (f field) value() string { return strings.TrimSpace(strings.ReplaceAll(f.raw, "\n", "")) }

// readHeader stops after the empty line. It refuses what other programs could read differently.
func readHeader(r *bufio.Reader) (fields []field, err error) {
	total := 0
	for {
		line, err := readLine(r, maxHeader-total)
		ended := errors.Is(err, io.EOF)
		if err != nil && !ended {
			return nil, err
		}
		total += len(line) + 1
		if line == "" {
			return fields, nil
		}
		switch {
		case hasControl(line):
			return nil, refuse("The header of the message contains control characters.")
		case line[0] == ' ' || line[0] == '\t':
			if len(fields) == 0 {
				return nil, refuse("The message does not start with a header.")
			}
			if strings.TrimSpace(line) != "" {
				fields[len(fields)-1].raw += "\n" + line
			}
		case len(fields) == 0 && strings.HasPrefix(line, "From "): // the separator of mailbox files
		default:
			name, value, ok := strings.Cut(line, ":")
			if !ok || !fieldName.MatchString(name) {
				return nil, refuse("A line in the header of the message is not of the form \"Name: value\".")
			}
			if len(fields) == maxFields {
				return nil, refuse("The header of the message is too long.")
			}
			fields = append(fields, field{name, value})
		}
		if ended {
			return fields, nil
		}
	}
}

func readLine(r *bufio.Reader, limit int) (string, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > limit {
			return "", refuse("The header of the message is too long.")
		}
		line = append(line, part...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return strings.TrimSuffix(string(line), "\n"), err
	}
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r != '\t' && (r < ' ' || r == 0x7f) })
}

// dropped are the fields that the panel writes itself, that must stay secret, or that tell about the server. Whoever sends again names
// others as the sender.
func dropped(name string) bool {
	switch strings.ToLower(name) {
	case "from", "sender", "return-path", "bcc", "x-php-originating-script", "x-php-script":
		return true
	}
	return strings.HasPrefix(strings.ToLower(name), "resent-")
}

// letter is a message that is ready for the provider, except for its body.
type letter struct {
	from       string // for bounces
	recipients []string
	header     string // lines end with "\n", with the empty one at the end
}

func compose(fields []field, e Envelope, site Site, relay Relay, now time.Time) (letter, error) {
	recipients, err := receivers(fields, e)
	if err != nil {
		return letter{}, err
	}
	from, replyTo := identity(fields, e, site, relay)
	out := letter{from: from.Address, recipients: recipients}
	if site.owns(from.Address) && PlainAddress(e.From) && site.owns(e.From) {
		out.from = e.From
	}
	has := func(name string) bool {
		for _, f := range fields {
			if f.is(name) {
				return true
			}
		}
		return false
	}
	var b strings.Builder
	b.WriteString("From: " + from.String() + "\n")
	if replyTo != "" && !has("Reply-To") {
		b.WriteString("Reply-To: <" + replyTo + ">\n")
	}
	if !has("Date") {
		b.WriteString("Date: " + now.Format(time.RFC1123Z) + "\n")
	}
	if !has("Message-ID") {
		b.WriteString("Message-ID: <" + strings.ToLower(rand.Text()) + from.Address[strings.LastIndexByte(from.Address, '@'):] + ">\n")
	}
	if !has("To") && !has("Cc") {
		b.WriteString("To: undisclosed-recipients:;\n")
	}
	for _, f := range fields {
		if !dropped(f.name) {
			b.WriteString(f.name + ":" + f.raw + "\n")
		}
	}
	out.header = b.String() + "\n"
	return out, nil
}

func receivers(fields []field, e Envelope) ([]string, error) {
	list := e.Recipients
	if e.FromHeader {
		for _, f := range fields {
			if !f.is("To") && !f.is("Cc") && !f.is("Bcc") {
				continue
			}
			found, err := addressList(f.value())
			if err != nil {
				return nil, refuse("The field " + f.name + " of the message is not a list of email addresses.")
			}
			list = append(list, found...)
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, a := range list {
		if !PlainAddress(a) {
			return nil, refuse("A recipient is not an email address that can be used here.")
		}
		if key := strings.ToLower(a); !seen[key] {
			seen[key], out = true, append(out, a)
		}
	}
	switch {
	case len(out) == 0:
		return nil, refuse("The message has no recipient.")
	case len(out) > MaxRecipients:
		return nil, refuse("The message has more than 50 recipients. Send several messages.")
	}
	return out, nil
}

// names also takes older character sets, whose letters outside of ASCII are of no use here.
var names = mail.AddressParser{WordDecoder: &mime.WordDecoder{CharsetReader: func(_ string, r io.Reader) (io.Reader, error) {
	text, err := io.ReadAll(r)
	return strings.NewReader(strings.Map(func(c rune) rune {
		if c == utf8.RuneError || c > unicode.MaxASCII {
			return '?'
		}
		return c
	}, string(text))), err
}}}

// addressList also takes a separator after the last address, as many forms write it.
func addressList(text string) (out []string, err error) {
	if strings.Trim(text, " \t,;") == "" {
		return nil, nil
	}
	list, err := names.ParseList(text)
	if err != nil {
		list, err = names.ParseList(strings.TrimRight(text, " \t,;"))
	}
	for _, a := range list {
		out = append(out, a.Address)
	}
	return out, err
}

// identity decides who the message is from. A site may use only its own domains. For everything else the owner's address stands there, and the
// one that the site wanted gets the answers.
func identity(fields []field, e Envelope, site Site, relay Relay) (from mail.Address, replyTo string) {
	wanted, named := mail.Address{Name: e.Name, Address: e.From}, 0
	for _, f := range fields {
		if !f.is("From") {
			continue
		}
		if named++; named > 1 {
			wanted = mail.Address{}
			break
		}
		wanted = mail.Address{}
		if a, err := names.Parse(f.value()); err == nil {
			wanted = *a
		}
	}
	from = mail.Address{Name: displayName(wanted.Name), Address: relay.Sender}
	if !PlainAddress(wanted.Address) {
		return from, ""
	}
	if site.owns(wanted.Address) {
		from.Address = wanted.Address
		return from, ""
	}
	if strings.EqualFold(wanted.Address, relay.Sender) {
		return from, ""
	}
	return from, wanted.Address
}

// displayName drops a name that looks like an address, because many programs show only the name.
func displayName(name string) string {
	if !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) || strings.Contains(name, "@") {
		return ""
	}
	if r := []rune(name); len(r) > maxName {
		name = string(r[:maxName])
	}
	return strings.TrimSpace(name)
}
