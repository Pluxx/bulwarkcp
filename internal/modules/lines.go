package modules

import (
	"bufio"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
)

const maxLine = 3 << 20

// ReadRequest is for the runner. The error names no content.
func ReadRequest(r *bufio.Reader) (Request, error) {
	raw, err := readLine(r)
	if err != nil {
		return Request{}, fmt.Errorf("read the request: %w", err)
	}
	var req Request
	if err := decode(raw, &req); err != nil {
		return Request{}, fmt.Errorf("read the request: %w", err)
	}
	return req, req.Check()
}

// WriteAnswer is for the runner, too. An answer that is too large becomes a failure.
func WriteAnswer(w io.Writer, a Answer) error {
	a.Protocol = Version
	line, err := encode(a)
	if err != nil {
		line, err = encode(Answer{Protocol: Version, Failure: unusable(err)})
	}
	if err != nil {
		return err
	}
	if _, err := w.Write(line); err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}
	return nil
}

// decode refuses unknown and repeated members, invalid UTF-8 and anything after the value.
func decode(raw []byte, into any) error {
	if jsonv2.Unmarshal(raw, into, jsonv2.RejectUnknownMembers(true)) != nil {
		return errors.New("it is not the expected JSON")
	}
	return nil
}

func encode(v any) ([]byte, error) {
	raw, err := jsonv2.Marshal(v, jsonv2.Deterministic(true))
	if err != nil {
		return nil, errors.New("it can't be written as JSON") // the original may quote a text
	}
	if len(raw) >= maxLine {
		return nil, errTooLong
	}
	return append(raw, '\n'), nil
}
