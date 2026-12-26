package sitemail

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/user"
	"strings"
	"time"
)

// Exit codes from sysexits.h. PHP takes 75, "try again later", for a success, because other mail programs keep the message then. Nothing is kept
// here, so it is never used.
const (
	exitUsage       = 64
	exitUnavailable = 69
)

const (
	waitForTurn = 20 * time.Second // all places are taken
	turnPause   = 300 * time.Millisecond
)

// SocketOf is where a site hands in its messages.
func SocketOf(site string) string { return "/run/bulwarkcp-site/" + site + "/mail.sock" }

// Front stands in for the command sendmail.
func Front(args []string, stdin io.Reader, stderr io.Writer) int {
	envelope, err := parseArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, "sendmail:", err)
		return exitUsage
	}
	if err := submit(envelope, stdin); err != nil {
		fmt.Fprintln(stderr, "sendmail:", err)
		return exitUnavailable
	}
	return 0
}

// parseArgs knows what programs pass to sendmail. Options about queues and delivery have no meaning here.
func parseArgs(args []string) (e Envelope, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			e.Recipients = append(e.Recipients, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			e.Recipients = append(e.Recipients, arg)
			continue
		}
		value := func() string { // "-fme@example.com" or "-f me@example.com"
			if len(arg) > 2 {
				return arg[2:]
			}
			if i++; i < len(args) {
				return args[i]
			}
			err = fmt.Errorf("%s needs a value", arg)
			return ""
		}
		switch {
		case arg == "-t":
			e.FromHeader = true
		case arg == "-ti", arg == "-it":
			e.FromHeader = true
		case arg == "-i", arg == "-bm", arg == "-v", arg == "-n", arg == "-U", arg == "-G", strings.HasPrefix(arg, "-o"):
		case arg[1] == 'f' || arg[1] == 'r':
			e.From = strings.Trim(value(), "<>")
		case arg[1] == 'F':
			e.Name = value()
		case strings.IndexByte("BNORVXL", arg[1]) >= 0:
			_ = value()
		default:
			return e, fmt.Errorf("the option %.20q is not supported. Use sendmail -t -i", arg)
		}
		if err != nil {
			return e, err
		}
	}
	if len(e.Recipients) == 0 && !e.FromHeader {
		return e, errors.New("name the recipients, or use -t to take them from the message")
	}
	return e, nil
}

func submit(e Envelope, message io.Reader) error {
	me, err := user.Current()
	if err != nil {
		return fmt.Errorf("find out which site this is: %w", err)
	}
	site, ok := strings.CutPrefix(me.Username, "s_")
	if !ok {
		return errors.New("only sites can send mail this way")
	}
	conn, err := takeTurn(SocketOf(site), waitForTurn)
	if err != nil {
		return err
	}
	defer conn.Close()
	return hand(conn, e, message)
}

var (
	errOff  = errors.New("sending mail is not switched on for this site")
	errBusy = errors.New("too many messages of this site are being sent. Try again later")
)

// takeTurn waits while all places are taken: systemd then closes the connection without a word.
func takeTurn(socket string, patience time.Duration) (net.Conn, error) {
	for end := time.Now().Add(patience); ; time.Sleep(turnPause) {
		conn, err := net.Dial("unix", socket)
		if err != nil {
			return nil, errOff
		}
		_ = conn.SetDeadline(time.Now().Add(TimeLimit))
		first := make([]byte, 1)
		if _, err := io.ReadFull(conn, first); err == nil {
			if first[0] == ready {
				return conn, nil
			}
			return nil, errors.Join(readReply(io.MultiReader(strings.NewReader(string(first)), conn)), conn.Close())
		}
		conn.Close()
		if time.Now().After(end) {
			return nil, errBusy
		}
	}
}

func hand(conn io.ReadWriter, e Envelope, message io.Reader) error {
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if len(raw) > maxEnvelope {
		return errors.New("too many recipients")
	}
	if err := errors.Join(writePiece(conn, raw)); err != nil {
		return readReply(conn)
	}
	buffer := make([]byte, 32<<10)
	for {
		n, err := message.Read(buffer)
		if n > 0 && writePiece(conn, buffer[:n]) != nil { // refused before the end, and the answer says why
			return readReply(conn)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read the message: %w", err)
		}
	}
	_ = writePiece(conn, nil) // if this fails, the answer says why
	return readReply(conn)
}

func readReply(r io.Reader) error {
	var reply Reply
	if json.NewDecoder(io.LimitReader(r, maxReply)).Decode(&reply) != nil {
		return errors.New("the message was not sent: no answer")
	}
	if !reply.OK {
		return errors.New(reply.Message)
	}
	return nil
}
