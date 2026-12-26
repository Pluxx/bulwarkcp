package sitemail

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
)

// The site gets a byte as soon as it is its turn, then sends an Envelope and the message in pieces, each after its length. A piece of length 0
// is the end, so a program that dies halfway never sends half a message. The answer is a Reply.

const (
	ready       = '+'
	maxEnvelope = 64 << 10
	maxPiece    = 64 << 10
	maxReply    = 4 << 10
)

// Envelope holds the options of the sendmail command.
type Envelope struct {
	From       string   `json:"from,omitempty"`
	Name       string   `json:"name,omitempty"`
	Recipients []string `json:"recipients,omitempty"`
	FromHeader bool     `json:"from_header,omitempty"` // -t: the header names recipients, too
}

type Reply struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

var (
	errCut      = refuse("The message ended too early, so it was not sent.")
	errTooLarge = refuse("The message is larger than 25 MB.")
	errProtocol = refuse("The request was not understood.")
)

func writePiece(w io.Writer, data []byte) error {
	if err := binary.Write(w, binary.BigEndian, uint32(len(data))); err != nil { //nolint:gosec // at most maxPiece
		return err
	}
	_, err := w.Write(data)
	return err
}

func readPiece(r io.Reader, limit int) ([]byte, error) {
	var size uint32
	if err := binary.Read(r, binary.BigEndian, &size); err != nil {
		return nil, errCut
	}
	if int64(size) > int64(limit) {
		return nil, errProtocol
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, errCut
	}
	return data, nil
}

func readEnvelope(r io.Reader) (e Envelope, err error) {
	raw, err := readPiece(r, maxEnvelope)
	if err != nil {
		return e, err
	}
	if json.Unmarshal(raw, &e) != nil {
		return e, errProtocol
	}
	return e, nil
}

// pieces joins the parts of a message. Only the end that the site announced is io.EOF.
type pieces struct {
	r     io.Reader
	left  int64
	total int64
	limit int64
	done  bool
}

func (p *pieces) Read(b []byte) (int, error) {
	if p.done {
		return 0, io.EOF
	}
	if p.left == 0 {
		var size uint32
		if err := binary.Read(p.r, binary.BigEndian, &size); err != nil {
			return 0, errCut
		}
		if size == 0 {
			p.done = true
			return 0, io.EOF
		}
		if size > maxPiece {
			return 0, errProtocol
		}
		if p.total += int64(size); p.total > p.limit {
			return 0, errTooLarge
		}
		p.left = int64(size)
	}
	n, err := p.r.Read(b[:min(int64(len(b)), p.left)])
	p.left -= int64(n)
	if errors.Is(err, io.EOF) && (p.left > 0 || n == 0) {
		err = errCut
	}
	if errors.Is(err, io.EOF) {
		err = nil // the next call finds out that the end is missing
	}
	return n, err
}

// plainLines turns every kind of line end into "\n". A lone "\r" counts, because some servers take it for one: otherwise it could hide a
// header, or the end of the message.
type plainLines struct {
	r       io.Reader
	afterCR bool
}

func (p *plainLines) Read(b []byte) (int, error) {
	for {
		n, err := p.r.Read(b)
		out := 0
		for _, c := range b[:n] {
			if c == '\n' && p.afterCR {
				p.afterCR = false
				continue
			}
			if p.afterCR = c == '\r'; p.afterCR {
				c = '\n'
			}
			b[out] = c
			out++
		}
		if out > 0 || err != nil || n == 0 {
			return out, err
		}
	}
}
