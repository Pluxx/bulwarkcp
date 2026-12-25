package protocol

import (
	"bufio"
	"context"
	"errors"
	"net"
	"sync"
	"time"
)

const (
	dialLimit  = 5 * time.Second
	helloLimit = 10 * time.Second
	writeLimit = 30 * time.Second
	goodbye    = 5 * time.Second // to hear what was used until a request was canceled
	maxAnswers = 200_000         // lines
)

// Client asks a pack. Each request is a connection of its own, for which systemd starts one process.
type Client struct {
	Socket string
}

// Hello asks what the pack can do.
func (c Client) Hello(ctx context.Context) (Hello, error) {
	limited, cancel := context.WithTimeout(ctx, helloLimit)
	defer cancel()
	a, err := c.ask(limited, Request{Type: TypeHello}, Stream{})
	switch {
	case errors.Is(ctx.Err(), context.Canceled): // the caller knows why
		return Hello{}, ctx.Err()
	case limited.Err() != nil:
		return Hello{}, ErrTimeout
	case err != nil:
		return Hello{}, err
	}
	if a.Hello.Protocol != Version {
		return Hello{}, ErrProtocol
	}
	return *a.Hello, nil
}

// Step asks for one step of a conversation. Done.Usage has to be booked even when there is an error: a refused, cut-off or
// canceled answer costs money, too.
//
// The functions of out may be nil. They run one after the other on the goroutine of the caller, and not any more once ctx has
// ended. While one of them blocks, the pack goes on and its result is kept, but Step can't return before the function does.
// So whatever a function waits for needs a time limit of its own.
func (c Client) Step(ctx context.Context, s Step, out Stream) (Done, error) {
	return c.done(ctx, Request{Type: TypeStep, Step: &s}, out)
}

// Fill asks for one answer in a fixed shape. For Done.Usage the same goes as for Step.
func (c Client) Fill(ctx context.Context, f Fill) (Done, error) {
	return c.done(ctx, Request{Type: TypeFill, Fill: &f}, Stream{})
}

func (c Client) done(ctx context.Context, req Request, out Stream) (Done, error) {
	limited, cancel := context.WithTimeout(ctx, CallLimit)
	defer cancel()
	a, err := c.ask(limited, req, out)
	f, failed := errors.AsType[*Failure](err)
	if failed || err == nil && limited.Err() != nil { // an answer that came too late was not shown
		used := Done{}
		if failed {
			used.Usage = f.Usage
		} else {
			used.Usage = a.Done.Usage
		}
		switch {
		case errors.Is(ctx.Err(), context.Canceled): // the caller knows why
			return used, ctx.Err()
		case limited.Err() != nil:
			return used, ErrTimeout
		}
		return used, err
	}
	if err != nil {
		return Done{}, err
	}
	return *a.Done, nil
}

// ask returns the last answer, or a Failure.
func (c Client) ask(ctx context.Context, req Request, out Stream) (Answer, error) {
	req.Protocol = Version
	if err := req.check(); err != nil {
		return Answer{}, errors.Join(ErrBadRequest, err)
	}
	line, err := encode(req)
	if errors.Is(err, errLineTooLong) {
		return Answer{}, ErrFull
	}
	if err != nil {
		return Answer{}, errors.Join(ErrBadRequest, err)
	}
	dialer := net.Dialer{Timeout: dialLimit}
	conn, err := dialer.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return Answer{}, errors.Join(ErrUnavailable, err)
	}
	defer conn.Close()
	// Half of the connection stays open for a moment, so that the pack can still say what was used.
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetReadDeadline(time.Now().Add(goodbye))
		_ = conn.SetWriteDeadline(time.Now())
		if half, ok := conn.(*net.UnixConn); ok {
			_ = half.CloseWrite()
		}
	})
	defer stop()
	_ = conn.SetWriteDeadline(time.Now().Add(writeLimit))
	if _, err := conn.Write(line); err != nil && ctx.Err() == nil {
		// A pack that refuses the request early may have said why.
		_ = conn.SetReadDeadline(time.Now().Add(goodbye))
		if _, readErr := read(ctx, conn, &req, out); readErr != nil && !errors.Is(readErr, ErrUnavailable) {
			return Answer{}, readErr
		}
		return Answer{}, errors.Join(ErrUnavailable, err)
	}
	return read(ctx, conn, &req, out)
}

// read shows what arrives while another goroutine keeps on receiving. MaxStreamed and maxAnswers limit what can wait.
func read(ctx context.Context, conn net.Conn, req *Request, out Stream) (last Answer, err error) {
	var waiting queue
	arrived, ended := make(chan struct{}, 1), make(chan struct{})
	go func() {
		defer close(ended)
		last, err = receive(conn, req, func(a Answer) {
			waiting.add(a)
			select {
			case arrived <- struct{}{}:
			default:
			}
		})
	}()
	for {
		select {
		case <-arrived:
			waiting.show(ctx, out)
		case <-ended:
			waiting.show(ctx, out)
			return last, err
		}
	}
}

// queue holds the pieces that a slow reader hasn't seen yet.
type queue struct {
	mu     sync.Mutex
	pieces []Answer
}

func (q *queue) add(a Answer) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pieces = append(q.pieces, a)
}

func (q *queue) show(ctx context.Context, out Stream) {
	q.mu.Lock()
	pieces := q.pieces
	q.pieces = nil
	q.mu.Unlock()
	for _, a := range pieces {
		f := out.Text
		if a.Type == TypeNote {
			f = out.Note
		}
		if f != nil && ctx.Err() == nil {
			f(a.Text)
		}
	}
}

// receive returns the last answer and hands over all before it.
func receive(conn net.Conn, req *Request, piece func(Answer)) (Answer, error) {
	in := lines{bufio.NewReaderSize(conn, 64<<10)}
	streamed := 0
	for range maxAnswers {
		raw, err := in.next()
		if errors.Is(err, errLineTooLong) {
			return Answer{}, errors.Join(ErrBroken, err)
		}
		if err != nil {
			return Answer{}, errors.Join(ErrUnavailable, err)
		}
		var a Answer
		if err := decode(raw, &a); err != nil {
			return Answer{}, errors.Join(ErrBroken, err)
		}
		if err := a.check(req); err != nil {
			return Answer{}, errors.Join(a.broken(), err)
		}
		switch a.Type {
		case TypeFail:
			return Answer{}, a.Fail
		case TypeHello, TypeDone:
			return a, nil
		}
		if streamed += len(a.Text); streamed > MaxStreamed {
			return Answer{}, ErrBroken
		}
		piece(a)
	}
	return Answer{}, ErrBroken
}

// broken keeps the usage of an answer that is good for nothing else.
func (a *Answer) broken() *Failure {
	f := *ErrBroken
	if a.Done != nil {
		f.Usage = a.Done.Usage.clamp()
	} else if a.Fail != nil {
		f.Usage = a.Fail.Usage.clamp()
	}
	return &f
}
