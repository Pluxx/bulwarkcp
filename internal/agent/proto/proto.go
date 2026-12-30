// Package proto frames messages between the unprivileged processes and the root agent:
// a 4-byte big-endian length followed by JSON.
package proto

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// MaxFrame bounds one message in either direction.
const MaxFrame = 1 << 20

var ErrFrameSize = errors.New("message is empty or larger than 1 MB")

// Request is the single message a client sends per connection.
type Request struct {
	Version string          `json:"v"`
	ID      string          `json:"id"`
	Actor   string          `json:"actor"`
	Op      string          `json:"op"`
	Input   json.RawMessage `json:"input"`
}

// Response is a progress line (Log set) or the final result.
type Response struct {
	Log    string          `json:"log,omitempty"`
	Done   bool            `json:"done,omitempty"`
	Error  *Error          `json:"error,omitempty"`
	Output json.RawMessage `json:"output,omitempty"`
}

// Error codes: invalid, not_found, conflict, failed, denied, version, canceled, busy (try again soon), sign_in (a cloud account has to be connected again).
// ssh.apply says why it refuses: port_taken, no_admin_key, no_other_admin, foreign_setting.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func Write(w io.Writer, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(body) > MaxFrame {
		return ErrFrameSize
	}
	frame := binary.BigEndian.AppendUint32(make([]byte, 0, len(body)+4), uint32(len(body)))
	_, err = w.Write(append(frame, body...))
	return err
}

func Read(r io.Reader, v any) error {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(head[:])
	if size == 0 || size > MaxFrame {
		return ErrFrameSize
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return err
	}
	return Decode(body, v)
}

// Decode rejects unknown fields and trailing data.
func Decode(body []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}
