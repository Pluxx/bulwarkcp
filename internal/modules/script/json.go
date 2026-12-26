package script

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"go.starlark.net/starlark"
)

const (
	maxDepth  = 32
	maxValues = 200_000 // short ones take far more memory than they have bytes
)

var (
	errBadJSON = errors.New("not valid JSON")
	errParts   = errors.New("the JSON has too many parts")
)

// decodeText is json.decode(text). Unlike the one of the library, it has limits.
func decodeText(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var text string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "text", &text); err != nil {
		return nil, err
	}
	v, err := decodeJSON(strings.NewReader(text))
	if err != nil {
		return nil, fmt.Errorf("json.decode: %w", err)
	}
	return v, nil
}

func decodeJSON(r io.Reader) (starlark.Value, error) {
	d := decoder{in: jsontext.NewDecoder(r)}
	v, err := d.value(0)
	if err != nil {
		return nil, err
	}
	if _, err := d.in.ReadToken(); !errors.Is(err, io.EOF) {
		return nil, d.explain(err)
	}
	return v, nil
}

type decoder struct {
	in    *jsontext.Decoder
	count int
}

func (d *decoder) value(depth int) (starlark.Value, error) {
	if d.count++; d.count > maxValues || depth > maxDepth {
		return nil, errParts
	}
	token, err := d.in.ReadToken()
	if err != nil {
		return nil, d.explain(err)
	}
	switch token.Kind() {
	case 'n':
		return starlark.None, nil
	case 't':
		return starlark.True, nil
	case 'f':
		return starlark.False, nil
	case '"':
		return starlark.String(token.String()), nil
	case '0':
		return number(token.String())
	case '[':
		return d.list(depth)
	default:
		return d.dict(depth)
	}
}

func (d *decoder) list(depth int) (starlark.Value, error) {
	var elems []starlark.Value
	for d.in.PeekKind() != ']' {
		v, err := d.value(depth + 1)
		if err != nil {
			return nil, err
		}
		elems = append(elems, v)
	}
	_, err := d.in.ReadToken()
	return starlark.NewList(elems), d.explain(err)
}

func (d *decoder) dict(depth int) (starlark.Value, error) {
	dict := new(starlark.Dict)
	for d.in.PeekKind() != '}' {
		key, err := d.in.ReadToken()
		if err != nil {
			return nil, d.explain(err)
		}
		name := starlark.String(key.String()) // before the next token takes its place
		v, err := d.value(depth + 1)
		if err != nil {
			return nil, err
		}
		if err := dict.SetKey(name, v); err != nil {
			return nil, err
		}
	}
	_, err := d.in.ReadToken()
	return dict, d.explain(err)
}

// explain keeps what stopped the reading, such as a lost connection, and hides the parser's own words.
func (d *decoder) explain(err error) error {
	if err == nil {
		return nil
	}
	if _, syntactic := errors.AsType[*jsontext.SyntacticError](err); syntactic || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errBadJSON
	}
	return err
}

func number(text string) (starlark.Value, error) {
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return starlark.MakeInt64(n), nil
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil, errBadJSON
	}
	return starlark.Float(f), nil
}
