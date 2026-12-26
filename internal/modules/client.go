package modules

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"
)

const (
	// CallLimit is the longest that one call may take. The runner ends by itself.
	CallLimit = 45 * time.Second

	dialLimit  = 5 * time.Second
	writeLimit = 10 * time.Second
	goodbye    = 3 * time.Second // for the runner to say that its time is over
)

// ErrUnavailable means that nothing is wrong with the module: the runner isn't set up, or too many calls run at once.
var ErrUnavailable = errors.New("the runner for modules does not answer")

// Client asks the runner. Each call is a connection of its own, for which systemd starts one process.
type Client struct{ Socket string }

// Ask returns a checked answer: known kinds, limits, plain text, links only to req.Hosts. A failure of the script comes as *Failure.
func (c Client) Ask(ctx context.Context, req Request) (Answer, error) {
	req.Protocol = Version
	if err := req.Check(); err != nil {
		return Answer{}, fmt.Errorf("ask a module: %w", err)
	}
	line, err := encode(req)
	if err != nil {
		return Answer{}, fmt.Errorf("ask a module: %w", err)
	}
	limited, cancel := context.WithTimeout(ctx, CallLimit+goodbye)
	defer cancel()
	raw, err := c.exchange(limited, line)
	switch {
	case ctx.Err() != nil:
		return Answer{}, ctx.Err()
	case limited.Err() != nil:
		return Answer{}, &Failure{Code: "limit", Message: "The module took too long."}
	case err != nil:
		return Answer{}, err
	}
	return readAnswer(raw, &req)
}

func (c Client) exchange(ctx context.Context, line []byte) ([]byte, error) {
	dialer := net.Dialer{Timeout: dialLimit}
	conn, err := dialer.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })() // the runner ends as well when nobody listens any more
	_ = conn.SetWriteDeadline(time.Now().Add(writeLimit))
	if _, err := conn.Write(line); err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	raw, err := readLine(bufio.NewReaderSize(conn, 64<<10))
	switch {
	case errors.Is(err, errTooLong):
		return nil, unusable(err)
	case errors.Is(err, syscall.ECONNRESET): // nobody read the request, such as systemd with too many connections
		return nil, errors.Join(ErrUnavailable, err)
	case err != nil:
		return nil, &Failure{Code: "limit", Message: "The module was stopped, probably because it needed too much memory."}
	}
	return raw, nil
}

func readAnswer(raw []byte, req *Request) (Answer, error) {
	var a Answer
	if err := decode(raw, &a); err != nil {
		return Answer{}, unusable(err)
	}
	if a.Failure != nil {
		a.Failure.Message = clip(oneLine(a.Failure.Message), maxFailure)
	}
	a.clean()
	if err := a.Check(req); err != nil {
		return Answer{}, unusable(err)
	}
	if a.Failure != nil {
		return Answer{}, a.Failure
	}
	return a, nil
}

// unusable: what err quotes from the answer is clean or escaped.
func unusable(err error) *Failure {
	return &Failure{Code: "script", Message: "The answer of the module can't be shown: " + err.Error() + "."}
}

var errTooLong = errors.New("it is too large")

func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > maxLine {
			return nil, errTooLong
		}
		line = append(line, part...)
		switch {
		case err == nil:
			return line, nil
		case errors.Is(err, io.EOF):
			return nil, io.ErrUnexpectedEOF
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, err
		}
	}
}
