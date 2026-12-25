package protocol

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const textPiece = 64 << 10 // bytes of text in one line

// Handler is what a pack does. Its errors are Failures; anything else is reported as ErrInternal without its text.
type Handler interface {
	Hello() Hello
	Step(ctx context.Context, s *Step, out Stream) (Done, error)
	Fill(ctx context.Context, f *Fill) (Done, error)
}

// Stream takes what can be shown before a step ends. Both functions are called one after the other, never at once.
type Stream struct {
	Text func(string)
	Note func(string)
}

// Serve answers the one request that r holds. The context of the handler ends when the panel closes its side.
// The returned error is for the exit code and names no content.
func Serve(ctx context.Context, r io.Reader, w io.Writer, h Handler) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &server{w: w, cancel: cancel}
	in := bufio.NewReaderSize(r, 64<<10)
	raw, err := lines{in}.next()
	if err != nil {
		s.fail(ErrBadRequest)
		return fmt.Errorf("read the request: %w", err)
	}
	var version struct {
		Protocol int `json:"protocol"`
	}
	if json.Unmarshal(raw, &version) == nil && version.Protocol != Version {
		s.fail(ErrProtocol)
		return errors.New("the request has another protocol")
	}
	var req Request
	if err := decode(raw, &req); err != nil {
		s.fail(ErrBadRequest)
		return fmt.Errorf("read the request: %w", err)
	}
	if err := req.check(); err != nil {
		s.fail(ErrBadRequest)
		return fmt.Errorf("read the request: %w", err)
	}
	if req.Type != TypeHello { // someone may ask for hello by hand and close the input right away
		go func() {
			_, _ = in.ReadByte() // nothing more is expected, so this ends with the connection
			cancel()
		}()
	}
	s.answer(ctx, &req, h)
	return s.err
}

type server struct {
	w        io.Writer
	cancel   context.CancelFunc
	streamed int
	pieced   int
	endless  bool
	err      error // of the first line that couldn't be written; nothing is sent after it
}

func (s *server) answer(ctx context.Context, req *Request, h Handler) {
	defer func() {
		if recover() != nil { // its text could hold anything
			s.fail(ErrInternal)
			s.err = errors.New("the handler panicked")
		}
	}()
	var done Done
	var err error
	switch req.Type {
	case TypeHello:
		hello := h.Hello()
		s.send(Answer{Type: TypeHello, Hello: &hello})
		return
	case TypeStep:
		done, err = h.Step(ctx, req.Step, Stream{
			Text: func(text string) { s.pieces(TypeText, text) },
			Note: func(text string) { s.pieces(TypeNote, text) },
		})
	case TypeFill:
		done, err = h.Fill(ctx, req.Fill)
	}
	done.Usage = done.Usage.clamp()
	if s.endless { // the handler only saw that it was canceled
		err = ErrTooLong
	}
	if err == nil {
		if err = s.finish(req, done); err == nil {
			return
		}
	}
	f := *ErrInternal
	if known, ok := errors.AsType[*Failure](err); ok {
		f = *known
	}
	f.Usage = f.Usage.clamp().Add(done.Usage).clamp()
	s.fail(&f)
}

// finish returns why an answer can't be sent, so that at least its price arrives.
func (s *server) finish(req *Request, done Done) error {
	if done.check(req) != nil {
		return ErrNoResult // such as a tool that wasn't offered, which small models invent
	}
	line, err := encode(Answer{Type: TypeDone, Done: &done})
	if errors.Is(err, errLineTooLong) {
		return ErrTooLong
	}
	if err != nil {
		return ErrNoResult
	}
	s.write(line)
	return nil
}

func (s *server) pieces(kind, text string) {
	text = strings.ToValidUTF8(text, "\uFFFD")
	s.streamed += len(text)
	s.pieced++
	if s.streamed > MaxStreamed || s.pieced > maxPieces {
		s.endless = true
		s.cancel()
		return
	}
	for len(text) > textPiece {
		cut := textPiece
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		s.send(Answer{Type: kind, Text: text[:cut]})
		text = text[cut:]
	}
	if text != "" || kind == TypeNote {
		s.send(Answer{Type: kind, Text: text})
	}
}

func (s *server) fail(f *Failure) { s.send(Answer{Type: TypeFail, Fail: f}) }

func (s *server) send(a Answer) {
	line, err := encode(a)
	if err != nil {
		s.stop(err)
		return
	}
	s.write(line)
}

func (s *server) write(line []byte) {
	if s.err != nil {
		return
	}
	if _, err := s.w.Write(line); err != nil {
		s.stop(fmt.Errorf("write the answer: %w", err))
	}
}

func (s *server) stop(err error) {
	if s.err == nil {
		s.err = err
	}
	s.cancel()
}
