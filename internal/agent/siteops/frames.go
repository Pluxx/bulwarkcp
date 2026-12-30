package siteops

import (
	"encoding/binary"
	"errors"
	"io"
	"slices"
)

// Frames carry a file from one helper to another through a pipe, with what belongs to it. Each says its kind and length, so content can't be
// mistaken for anything else, and a pipe that breaks off differs from a file that is complete.
const (
	FrameHead byte = 'h'
	FrameData byte = 'd'
	FrameEnd  byte = 'e'

	maxFrame = 256 << 10
)

var errLongFrame = errors.New("a part of the stream is too long")

func WriteFrame(w io.Writer, kind byte, body []byte) error {
	if len(body) > maxFrame {
		return errLongFrame
	}
	head := binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(body)))
	if _, err := w.Write(head); err != nil || len(body) == 0 {
		return err
	}
	_, err := w.Write(body)
	return err
}

// DataWriter turns all that is written to it into data frames.
type DataWriter struct{ To io.Writer }

func (d DataWriter) Write(p []byte) (n int, err error) {
	for part := range slices.Chunk(p, maxFrame) {
		if err := WriteFrame(d.To, FrameData, part); err != nil {
			return n, err
		}
		n += len(part)
	}
	return n, nil
}

type FrameReader struct {
	from io.Reader
	head [5]byte
	body []byte
}

func NewFrameReader(from io.Reader) *FrameReader { return &FrameReader{from: from} }

// Next returns io.EOF only between two frames. body is valid until the next call.
func (f *FrameReader) Next() (kind byte, body []byte, err error) {
	if _, err := io.ReadFull(f.from, f.head[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(f.head[1:])
	if size > maxFrame {
		return 0, nil, errLongFrame
	}
	f.body = slices.Grow(f.body[:0], int(size))[:size]
	if _, err := io.ReadFull(f.from, f.body); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	return f.head[0], f.body, nil
}
