// Package protocol is what the panel and its packs say to each other: one request and its answers, as JSON lines over a
// Unix socket. The panel imports this package only, so it must stay free of everything a pack needs for its work.
package protocol

import (
	"bufio"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"
)

const (
	// Version is raised with every change that the other side wouldn't understand. New fields are such a change.
	Version = 1

	// MaxLine is the most that either side reads at once. The history alone may have 1 MB.
	MaxLine = 3 << 20

	// MaxStreamed is the most text and notes of one answer, in bytes. More is cut off as too long.
	MaxStreamed = 2 << 20
	maxPieces   = 100_000 // of them

	// CallLimit is the longest that one request may take. The pack stops a little earlier, to say what was used.
	CallLimit = 5 * time.Minute
)

// Types of requests.
const (
	TypeHello = "hello"
	TypeStep  = "step"
	TypeFill  = "fill"
)

// Request is the only line the panel sends. Closing its side of the connection afterwards cancels the request.
type Request struct {
	Protocol int    `json:"protocol"`
	Type     string `json:"type"`
	Step     *Step  `json:"step,omitzero"`
	Fill     *Fill  `json:"fill,omitzero"`
}

// Secret keeps a key out of logs, error messages and anything that is encoded elsewhere. Only encode writes the real one.
type Secret string

const hidden = "[hidden]"

func (Secret) String() string               { return hidden }
func (Secret) Format(f fmt.State, _ rune)   { _, _ = io.WriteString(f, hidden) }
func (Secret) LogValue() slog.Value         { return slog.StringValue(hidden) }
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + hidden + `"`), nil }

// Target names the model to ask and how to get in.
type Target struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Key      Secret `json:"key,omitzero"`
	Region   string `json:"region,omitzero"`   // one of the provider's regions; empty for the usual address
	BaseURL  string `json:"base_url,omitzero"` // only for a server of one's own
	Format   string `json:"format,omitzero"`   // likewise: one of the provider's formats; empty for the first
}

// Step is one model call in a conversation with tools.
type Step struct {
	Target Target `json:"target"`
	System string `json:"system"`
	Tools  []Tool `json:"tools,omitzero"`
	// History holds the messages of all earlier answers in their order, unchanged. They belong to one provider.
	History []json.RawMessage `json:"history,omitzero"`
	// Results answers every call of the last step. They may come together with a question, when the step that should have
	// got them failed.
	Results  []Result `json:"results,omitzero"`
	Question string   `json:"question,omitzero"`
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"`
}

// Call is a tool the model wants to use. Its input is a JSON object, but nobody has checked it against the schema.
type Call struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type Result struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	Error bool   `json:"error,omitzero"`
}

// Tasks of Fill for which the pack has its own prompt and schema.
const (
	TaskLogCheck      = "log_check"      // Log in, LogVerdict out
	TaskReportSummary = "report_summary" // Input in, Summary out
)

// Fill asks for one answer in the shape of a JSON schema.
type Fill struct {
	Target Target          `json:"target"`
	Task   string          `json:"task,omitzero"` // empty: with the System and the Schema given here
	System string          `json:"system,omitzero"`
	Schema json.RawMessage `json:"schema,omitzero"`
	Input  string          `json:"input,omitzero"`
	Log    *LogTable       `json:"log,omitzero"`
}

// Types of answers.
const (
	TypeText = "text" // a piece of the answer
	TypeNote = "note" // a piece of what the model is doing; an empty one says that the next is about something else
	TypeDone = "done"
	TypeFail = "fail"
)

// Answer is a line the pack sends. Any number of text and note come before exactly one hello, done or fail.
type Answer struct {
	Type  string   `json:"type"`
	Text  string   `json:"text,omitzero"`
	Hello *Hello   `json:"hello,omitzero"`
	Done  *Done    `json:"done,omitzero"`
	Fail  *Failure `json:"fail,omitzero"`
}

type Done struct {
	Calls    []Call            `json:"calls,omitzero"`    // of a step; none means that this was the answer
	Messages []json.RawMessage `json:"messages,omitzero"` // of a step: to be put at the end of the history, all or none
	Value    json.RawMessage   `json:"value,omitzero"`    // of a fill: a JSON object that fits the schema
	Usage    Usage             `json:"usage"`
}

// Usage is what the provider will charge for, retries included.
type Usage struct {
	Input  int64 `json:"input"`
	Output int64 `json:"output"`
	Cost   int64 `json:"cost"` // in millionths of a US dollar; 0 for a server of one's own
}

func (u Usage) Add(v Usage) Usage {
	return Usage{u.Input + v.Input, u.Output + v.Output, u.Cost + v.Cost}
}

// Failure is a reason to stop that a person can understand.
type Failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Usage   Usage  `json:"usage"`
}

func (f *Failure) Error() string { return f.Message }

// Is compares the codes, because a Failure that came over the socket is never the same one.
func (f *Failure) Is(target error) bool {
	other, ok := target.(*Failure)
	return ok && other.Code == f.Code
}

// Failures that both sides know. A provider's own reasons have further codes.
var (
	ErrCanceled    = &Failure{Code: "canceled", Message: "This was stopped."}
	ErrTimeout     = &Failure{Code: "timeout", Message: "This took too long, so it was stopped. Ask for a smaller part."}
	ErrTooLong     = &Failure{Code: "too_long", Message: "The answer became too long and was cut off. Ask for a smaller part."}
	ErrFull        = &Failure{Code: "conversation_full", Message: "This conversation is full. Start a new one."}
	ErrRefused     = &Failure{Code: "refused", Message: "The AI declined this request. Nothing of this answer is kept; ask in a different way."}
	ErrNoResult    = &Failure{Code: "no_result", Message: "The AI gave no usable result. Try again or say it differently."}
	ErrUnavailable = &Failure{Code: "pack_unavailable", Message: "The LLM Module doesn't answer. Check it under System, Components."}
	ErrBroken      = &Failure{Code: "pack_broken", Message: "The LLM Module gave an answer that the panel doesn't understand. Update both."}
	ErrProtocol    = &Failure{Code: "protocol", Message: "The LLM Module and the panel don't fit together. Update both."}
	ErrBadRequest  = &Failure{Code: "bad_request", Message: "The LLM Module didn't accept the request of the panel. Update both."}
	ErrInternal    = &Failure{Code: "internal", Message: "Something went wrong in the LLM Module."}
)

var errLineTooLong = errors.New("line is too long")

// lines reads one JSON value per line and never keeps more than MaxLine.
type lines struct{ r *bufio.Reader }

func (l lines) next() ([]byte, error) {
	var line []byte
	for {
		part, err := l.r.ReadSlice('\n')
		if len(line)+len(part) > MaxLine {
			return nil, errLineTooLong
		}
		line = append(line, part...)
		switch {
		case err == nil:
			return line, nil
		case errors.Is(err, io.EOF) && len(line) > 0:
			return nil, io.ErrUnexpectedEOF
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, err
		}
	}
}

// decode refuses unknown and repeated fields, other spellings of a field's name, invalid UTF-8 and anything after the value.
// The error names no content.
func decode(raw []byte, into any) error {
	if jsonv2.Unmarshal(raw, into, jsonv2.RejectUnknownMembers(true)) != nil {
		return errors.New("not the expected JSON")
	}
	return nil
}

var withKeys = jsonv2.WithMarshalers(jsonv2.MarshalFunc(func(s Secret) ([]byte, error) { return jsonv2.Marshal(string(s)) }))

func encode(v any) ([]byte, error) {
	raw, err := jsonv2.Marshal(v, withKeys)
	if err != nil {
		return nil, errors.New("can't be written as JSON") // the original may quote a message
	}
	if len(raw) >= MaxLine {
		return nil, errLineTooLong
	}
	return append(raw, '\n'), nil
}
