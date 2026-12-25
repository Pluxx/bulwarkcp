// Package assistant leads conversations with a language model through the LLM Module. It never acts itself: tools run through the
// function it is given, which decides.
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/redact"
)

const (
	maxSteps = 12 // model calls for one question
	maxCalls = 40 // tool calls for one question

	// MaxHistory is the size of the messages up to which a conversation goes on.
	MaxHistory = 1 << 20

	answerLimit = 5 * time.Minute
)

type (
	// Failure is a reason to stop that a person can understand.
	Failure = protocol.Failure
	Tool    = protocol.Tool
	Usage   = protocol.Usage
)

var ErrSteps = &Failure{Code: "too_many_steps", Message: "This took too many steps, so it was stopped. Ask for a smaller part."}

// Client asks one model.
type Client struct {
	Pack   protocol.Client
	Target protocol.Target
	Free   bool // a server of the operator's own costs nothing
	Price  Price
}

type Result struct {
	Text  string
	Error bool
}

// Spend comes before each model call. It says whether the call may be made and books the estimate, so that calls at the same time
// can't use the same money. settle puts what was really used in its place, and says when the budget is gone.
type Spend func(ctx context.Context, estimate Usage) (settle func(ctx context.Context, used Usage) error, err error)

// Open is what the model hasn't answered yet, because a step failed. It goes along with the next question.
type Open struct {
	Results  []protocol.Result `json:"results,omitempty"`
	Question string            `json:"question,omitempty"`
}

// Turn is one question with everything needed to answer it.
type Turn struct {
	System string
	Tools  []Tool
	// History holds the messages exactly as the LLM Module returned them. It only ever grows at the end.
	History []json.RawMessage
	Open    Open
	Call    func(ctx context.Context, name string, input json.RawMessage) Result
	// Refuse records a call of a tool that wasn't offered. It never runs.
	Refuse func(ctx context.Context, name string, input json.RawMessage)
	// Text and Note must not block for long: the step waits for them.
	Text  func(string)
	Note  func(string) // what the model is doing, in a few words, before the answer
	Spend Spend
}

// Answer runs the loop of model and tool calls for one question. On success t.History includes the question and the answer.
// On failure it ends at the last complete step and t.Open has the rest. After a refusal, nothing of the question stays.
func (c Client) Answer(ctx context.Context, t *Turn, question string) error {
	ctx, cancel := context.WithTimeout(ctx, answerLimit)
	defer cancel()
	history, results := t.History, t.Open.Results
	err := c.answer(ctx, t, question)
	if errors.Is(err, protocol.ErrRefused) {
		t.History, t.Open = history, Open{Results: results}
	}
	return err
}

func (c Client) answer(ctx context.Context, t *Turn, question string) error {
	next := protocol.Step{Target: c.Target, System: t.System, Tools: t.Tools, Question: strings.TrimSpace(t.Open.Question + "\n\n" + question)}
	t.Open.Question = question // only the last one, or failures in a row would pile up
	calls := 0
	for range maxSteps {
		if ctx.Err() != nil {
			return explain(ctx, ctx.Err())
		}
		if t.size()+len(next.Question) > MaxHistory {
			return protocol.ErrFull
		}
		next.History, next.Results = t.History, t.Open.Results
		done, err := c.step(ctx, next, t)
		if err != nil {
			return err
		}
		t.History, t.Open = slices.Concat(t.History, done.Messages), Open{}
		if len(done.Calls) == 0 {
			return nil
		}
		// Every call gets a result, also after a person has left: without one, the provider refuses the rest of the conversation.
		t.Open.Results = t.run(ctx, done.Calls, &calls)
		next.Question = ""
	}
	return ErrSteps
}

func (t *Turn) run(ctx context.Context, list []protocol.Call, calls *int) []protocol.Result {
	out := make([]protocol.Result, len(list))
	for i, call := range list {
		*calls++
		r := t.use(ctx, call, *calls)
		out[i] = protocol.Result{ID: call.ID, Name: call.Name, Text: strings.ToValidUTF8(r.Text, "?"), Error: r.Error}
	}
	return out
}

func (t *Turn) use(ctx context.Context, call protocol.Call, number int) Result {
	switch {
	case number > maxCalls:
		return Result{Text: "Not run: too many tool calls for one question.", Error: true}
	case ctx.Err() != nil:
		return Result{Text: "Not run: the answer was stopped before.", Error: true}
	case !slices.ContainsFunc(t.Tools, func(tool Tool) bool { return tool.Name == call.Name }):
		if t.Refuse != nil {
			t.Refuse(ctx, call.Name, call.Input)
		}
		return Result{Text: "There is no such tool in this conversation.", Error: true}
	}
	return t.Call(ctx, call.Name, call.Input)
}

func (t *Turn) size() (n int) {
	for _, raw := range t.History {
		n += len(raw)
	}
	for _, r := range t.Open.Results {
		n += len(r.Text)
	}
	return n
}

func (c Client) step(ctx context.Context, s protocol.Step, t *Turn) (protocol.Done, error) {
	s.Question = strings.ToValidUTF8(s.Question, "?")
	var done protocol.Done
	settled, err := c.pay(ctx, s, t.Spend, func(m *meter) (Usage, error) {
		show := func(to func(string)) func(string) {
			return func(piece string) {
				m.received += len(piece)
				to(redact.Clean(piece))
			}
		}
		var err error
		done, err = c.Pack.Step(ctx, s, protocol.Stream{Text: show(t.Text), Note: show(t.Note)})
		return done.Usage, err
	})
	if err != nil {
		return protocol.Done{}, err
	}
	if settled != nil && len(done.Calls) > 0 { // a finished answer is shown, even when it used up the budget
		return protocol.Done{}, settled
	}
	return done, nil
}

// Fill asks for one answer in a fixed shape, without tools and history. The caller sets the time limit and checks the answer.
func (c Client) Fill(ctx context.Context, f protocol.Fill, spend Spend) (json.RawMessage, error) {
	f.Target, f.Input = c.Target, strings.ToValidUTF8(f.Input, "?")
	var done protocol.Done
	_, err := c.pay(ctx, f, spend, func(*meter) (Usage, error) { // the answer is paid for; the next call finds the budget used up
		var err error
		done, err = c.Pack.Fill(ctx, f)
		return done.Usage, err
	})
	if err != nil {
		return nil, err
	}
	return done.Value, nil
}
