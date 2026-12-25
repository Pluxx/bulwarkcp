package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"bulwarkcp/internal/packs/protocol"
)

// responses speaks OpenAI's Responses API. Nothing is stored there, so thinking comes along encrypted and goes back with
// the next request.
type responses struct{ target }

const reasoningRoom = 25000 // tokens; what OpenAI recommends to leave for thinking and answer together

type responsesRequest struct {
	Model        string            `json:"model"`
	Instructions string            `json:"instructions"`
	Input        []json.RawMessage `json:"input"`
	Tools        []responsesTool   `json:"tools,omitempty"`
	Text         *responsesText    `json:"text,omitempty"`
	Reasoning    map[string]string `json:"reasoning"`
	MaxTokens    int               `json:"max_output_tokens"`
	Store        bool              `json:"store"`
	Include      []string          `json:"include"`
	Stream       bool              `json:"stream"`
}

type responsesTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      bool            `json:"strict"`
}

type responsesText struct {
	Format schemaFormat `json:"format"`
}

// schemaFormat is also what Mistral takes, inside of another object.
type schemaFormat struct {
	Type   string          `json:"type,omitempty"`
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	Strict bool            `json:"strict"`
}

type responsesItem struct {
	Type      string `json:"type"`
	Phase     string `json:"phase"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Content   list[struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}] `json:"content"`
}

type responsesEvent struct {
	Type     string          `json:"type"`
	Delta    string          `json:"delta"`
	Code     string          `json:"code"`
	Item     json.RawMessage `json:"item"`
	Response struct {
		Status     string  `json:"status"`
		Error      problem `json:"error"`
		Incomplete struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Usage struct {
			Input   int64 `json:"input_tokens"`
			Output  int64 `json:"output_tokens"`
			Details struct {
				Cached  int64 `json:"cached_tokens"`
				Written int64 `json:"cache_write_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
	} `json:"response"`
}

func (r responses) ask(results []protocol.Result, question string) ([]json.RawMessage, error) {
	var items []any
	for _, res := range results {
		items = append(items, map[string]string{"type": "function_call_output", "call_id": res.ID, "output": marked(res)})
	}
	if question != "" {
		items = append(items, map[string]string{"role": "user", "content": question})
	}
	return encodeAll(items)
}

// marked says in the text that a tool failed, for providers without a field for it.
func marked(r protocol.Result) string {
	if r.Error {
		return "Error: " + r.Text
	}
	return r.Text
}

func encodeAll(items []any) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, len(items))
	for i, item := range items {
		raw, err := json.Marshal(item)
		if err != nil {
			return nil, fmt.Errorf("encode a message: %w", err)
		}
		out[i] = raw
	}
	return out, nil
}

func (r responses) request(e exchange) responsesRequest {
	q := responsesRequest{Model: r.Model, Instructions: e.system, Input: e.messages, Reasoning: map[string]string{"effort": "medium"}, MaxTokens: reasoningRoom, Include: []string{"reasoning.encrypted_content"}, Stream: true}
	for _, t := range e.tools { // most have optional fields, which strict tools can't have
		q.Tools = append(q.Tools, responsesTool{Type: "function", Name: t.Name, Description: t.Description, Parameters: t.Schema})
	}
	if e.schema == nil {
		return q
	}
	q.Reasoning["effort"] = "low"
	if strict(e.schema) {
		q.Text = &responsesText{schemaFormat{Type: "json_schema", Name: "answer", Schema: e.schema, Strict: true}}
	} else {
		q.Instructions += inWords(e.schema)
	}
	return q
}

func (r responses) call(ctx context.Context, e exchange) (out reply, err error) {
	raw, err := json.Marshal(r.request(e))
	if err != nil {
		return reply{}, fmt.Errorf("encode the request: %w", err)
	}
	sent := attempt{sent: len(raw), most: reasoningRoom, started: time.Now()}
	s, err := r.post(ctx, "/v1/responses", map[string]string{"Authorization": "Bearer " + string(r.Key)}, raw)
	if err != nil {
		return reply{usage: r.lost(err, sent)}, err
	}
	defer s.Close()
	a := responsesAnswer{e: e}
	for data, err := range s.events() {
		if err == nil {
			err = a.take(data)
		}
		if err != nil {
			a.failure = err
			break
		}
		if a.ended {
			break
		}
	}
	sent.received = a.received
	a.usage = r.settle(a.used, a.ended, sent)
	return a.result()
}

type responsesAnswer struct {
	e exchange
	reply
	said     strings.Builder
	used     tokens
	received amount
	kept     amount
	aside    bool // the current message is about what the model is doing
	refused  bool
	ended    bool
	failure  error
}

func (a *responsesAnswer) take(data []byte) error {
	var ev responsesEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		return fmt.Errorf("read an event: %w", err)
	}
	switch ev.Type {
	case "response.output_item.added":
		var item responsesItem
		if err := json.Unmarshal(ev.Item, &item); err != nil {
			return fmt.Errorf("read an item: %w", err)
		}
		a.aside = item.Phase == "commentary"
	case "response.output_text.delta":
		if err := a.received.add(len(ev.Delta)); err != nil {
			return err
		}
		if a.aside {
			a.e.note(ev.Delta)
		} else {
			a.e.text(ev.Delta)
		}
	case "response.function_call_arguments.delta":
		return a.received.add(len(ev.Delta))
	case "response.refusal.delta":
		a.refused = true
	case "response.output_item.done":
		return a.item(ev.Item)
	case "response.completed", "response.incomplete", "response.failed":
		a.end(&ev)
	case "error":
		return &apiError{words: []string{ev.Code}}
	}
	return nil
}

// item keeps a complete part of the answer exactly as it came.
func (a *responsesAnswer) item(raw json.RawMessage) error {
	var item responsesItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return fmt.Errorf("read an item: %w", err)
	}
	if err := a.kept.add(len(raw)); err != nil {
		return err
	}
	a.messages = append(a.messages, append(json.RawMessage(nil), raw...))
	switch item.Type {
	case "message":
		if a.aside {
			a.e.note("")
		}
		for _, c := range item.Content {
			a.refused = a.refused || c.Type == "refusal"
			if item.Phase != "commentary" {
				a.said.WriteString(c.Text)
			}
		}
	case "function_call":
		in, ok := input(item.Arguments)
		if !ok {
			a.failure = protocol.ErrNoResult // and read on, to learn the price
			return nil
		}
		a.calls = append(a.calls, protocol.Call{ID: item.CallID, Name: item.Name, Input: in})
	}
	return nil
}

func (a *responsesAnswer) end(ev *responsesEvent) {
	a.ended = true
	u := ev.Response.Usage
	a.used = tokens{input: u.Input - u.Details.Cached - u.Details.Written, written: u.Details.Written, read: u.Details.Cached, output: u.Output}
	switch {
	case ev.Type == "response.failed":
		a.failure = &apiError{words: ev.Response.Error.words()}
	case ev.Type == "response.incomplete" && ev.Response.Incomplete.Reason == "content_filter":
		a.failure = protocol.ErrRefused
	case ev.Type == "response.incomplete":
		a.failure = protocol.ErrTooLong
	}
}

func (a *responsesAnswer) result() (reply, error) {
	a.text = a.said.String()
	return a.judge(a.failure, a.refused, a.ended)
}

// judge returns the answer only when it is whole; otherwise what it cost and why.
func (r reply) judge(failure error, refused, ended bool) (reply, error) {
	switch {
	case refused:
		failure = protocol.ErrRefused
	case failure == nil && !ended:
		failure = errBrokenOff
	case failure == nil && (len(r.messages) == 0 || r.text == "" && len(r.calls) == 0):
		failure = protocol.ErrNoResult
	}
	if failure != nil {
		return reply{usage: r.usage}, failure
	}
	return r, nil
}
