package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/packs/protocol"
)

// chat speaks the chat completions that OpenAI started and others took over: Mistral, DeepSeek and most own servers.
type chat struct{ target }

type chatRequest struct {
	Model    string            `json:"model"`
	Messages []json.RawMessage `json:"messages"`
	Tools    []chatTool        `json:"tools,omitempty"`
	Format   *chatFormat       `json:"response_format,omitempty"`
	Thinking map[string]string `json:"thinking,omitempty"`
	Effort   string            `json:"reasoning_effort,omitempty"`
	Max      int               `json:"max_tokens"`
	Stream   bool              `json:"stream"`
	Options  map[string]bool   `json:"stream_options,omitempty"`
}

type chatTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type chatFormat struct {
	Type   string        `json:"type"`
	Schema *schemaFormat `json:"json_schema,omitempty"`
}

type chatCall struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string    `json:"name"`
		Arguments arguments `json:"arguments"`
	} `json:"function"`
}

// arguments are JSON inside of a string, but Mistral may also send the object itself.
type arguments string

func (a *arguments) UnmarshalJSON(raw []byte) error {
	var s *string
	if json.Unmarshal(raw, &s) != nil {
		*a = arguments(raw)
	} else if s != nil {
		*a = arguments(*s)
	}
	return nil
}

type chatChunk struct {
	Choices list[struct {
		Delta struct {
			Content   content        `json:"content"`
			Reasoning string         `json:"reasoning_content"`
			Calls     list[chatCall] `json:"tool_calls"`
		} `json:"delta"`
		Finish string `json:"finish_reason"`
	}] `json:"choices"`
	Usage *struct {
		Prompt  int64 `json:"prompt_tokens"`
		Answer  int64 `json:"completion_tokens"`
		Hit     int64 `json:"prompt_cache_hit_tokens"`
		Details struct {
			Cached int64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error json.RawMessage `json:"error"`
}

// content is a string, or at Mistral a list of thoughts and text.
type content struct {
	text, thinking, signature string
}

type contentPart struct {
	Type      string            `json:"type"`
	Text      string            `json:"text,omitempty"`
	Thinking  list[contentPart] `json:"thinking,omitempty"`
	Signature string            `json:"signature,omitempty"`
}

func (c *content) UnmarshalJSON(raw []byte) error {
	if json.RawMessage(raw).Kind() != '[' {
		var s *string
		if err := json.Unmarshal(raw, &s); err != nil {
			return err
		}
		if s != nil {
			c.text = *s
		}
		return nil
	}
	var parts list[contentPart]
	if err := json.Unmarshal(raw, &parts); err != nil {
		return err
	}
	var text, thinking, signature strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "text":
			text.WriteString(p.Text)
		case "thinking":
			for _, inner := range p.Thinking {
				thinking.WriteString(inner.Text)
			}
			signature.WriteString(p.Signature)
		}
	}
	*c = content{text.String(), thinking.String(), signature.String()}
	return nil
}

func (c chat) ask(results []protocol.Result, question string) ([]json.RawMessage, error) {
	var items []any
	for _, r := range results {
		m := map[string]string{"role": "tool", "tool_call_id": r.ID, "content": marked(r)}
		if c.Provider == Mistral {
			m["name"] = r.Name
		}
		items = append(items, m)
	}
	if len(results) > 0 && question != "" { // a person can't speak right after a tool here
		items = append(items, map[string]string{"role": "assistant", "content": "(The answer was interrupted.)"})
	}
	if question != "" {
		items = append(items, map[string]string{"role": "user", "content": question})
	}
	return encodeAll(items)
}

func (c chat) request(e exchange) (chatRequest, error) {
	q := chatRequest{Model: c.Model, Max: maxTokens, Stream: true}
	for _, t := range e.tools {
		tool := chatTool{Type: "function"}
		tool.Function.Name, tool.Function.Description, tool.Function.Parameters = t.Name, t.Description, t.Schema
		q.Tools = append(q.Tools, tool)
	}
	switch c.Provider {
	case Mistral: // sends the usage by itself and doesn't know the option for it
		q.Effort = mistralEffort(c.Model, e.schema != nil)
	case DeepSeek:
		q.Options = map[string]bool{"include_usage": true}
		q.Thinking, q.Effort = map[string]string{"type": "enabled"}, "high"
		if e.schema != nil {
			q.Thinking, q.Effort = map[string]string{"type": "disabled"}, ""
		}
	default:
		q.Options = map[string]bool{"include_usage": true}
	}
	system := e.system
	if e.schema != nil {
		q.Format = c.format(e.schema)
		if q.Format == nil || q.Format.Schema == nil {
			system += inWords(e.schema)
		}
	}
	first, err := json.Marshal(map[string]string{"role": "system", "content": system})
	if err != nil {
		return q, fmt.Errorf("encode the system text: %w", err)
	}
	q.Messages = append([]json.RawMessage{first}, e.messages...)
	return q, nil
}

// format is the strongest promise about the form of an answer that the provider makes.
func (c chat) format(schema json.RawMessage) *chatFormat {
	switch {
	case c.Provider == Mistral && strict(schema):
		return &chatFormat{Type: "json_schema", Schema: &schemaFormat{Name: "answer", Schema: schema, Strict: true}}
	case c.Provider == Mistral, c.Provider == DeepSeek:
		return &chatFormat{Type: "json_object"}
	}
	return nil // not every own server knows the field
}

// mistralEffort is empty for models that aren't listed, since each accepts other values.
func mistralEffort(model string, fill bool) string {
	switch {
	case strings.HasPrefix(model, "mistral-small-") && fill:
		return "none"
	case strings.HasPrefix(model, "mistral-small-"):
		return "high"
	case strings.HasPrefix(model, "mistral-large-4") && fill:
		return "low"
	case strings.HasPrefix(model, "mistral-large-4"):
		return "medium"
	}
	return ""
}

func (c chat) path() string {
	switch {
	case c.Provider == DeepSeek, strings.HasSuffix(c.host.url, "/v1"): // people enter own servers both ways
		return "/chat/completions"
	}
	return "/v1/chat/completions"
}

func (c chat) call(ctx context.Context, e exchange) (out reply, err error) {
	q, err := c.request(e)
	if err != nil {
		return reply{}, err
	}
	raw, err := json.Marshal(q)
	if err != nil {
		return reply{}, fmt.Errorf("encode the request: %w", err)
	}
	headers := map[string]string{}
	if c.Key != "" {
		headers["Authorization"] = "Bearer " + string(c.Key)
	}
	sent := attempt{sent: len(raw), most: maxTokens, started: time.Now()}
	s, err := c.post(ctx, c.path(), headers, raw)
	if err != nil {
		return reply{usage: c.lost(err, sent)}, err
	}
	defer s.Close()
	a := chatAnswer{e: e, provider: c.Provider}
	for data, err := range s.events() { // to the end: the usage comes after the reason to finish
		if err == nil {
			err = a.take(data)
		}
		if err != nil {
			a.failure = err
			break
		}
	}
	sent.received = a.received
	a.usage = c.settle(a.used, a.finish != "", sent)
	return a.result()
}

type chatAnswer struct {
	e exchange
	reply
	provider  string
	said      strings.Builder
	thinking  strings.Builder
	signature strings.Builder
	building  []*growingCall
	used      tokens
	received  amount
	finish    string
	failure   error
}

type growingCall struct {
	chatCall
	arguments strings.Builder
}

func (a *chatAnswer) take(data []byte) error {
	var c chatChunk
	if err := json.Unmarshal(data, &c); err != nil {
		return fmt.Errorf("read a chunk: %w", err)
	}
	if c.Error.Kind() == '{' {
		var p problem
		_ = json.Unmarshal(c.Error, &p) // without its codes it is an unknown error, which is right
		return &apiError{words: p.words()}
	}
	if u := c.Usage; u != nil {
		cached := max(u.Hit, u.Details.Cached)
		a.used = tokens{input: u.Prompt - cached, read: cached, output: u.Answer}
	}
	if len(c.Choices) == 0 {
		return nil
	}
	d := c.Choices[0].Delta
	if err := a.received.add(len(d.Content.text) + len(d.Content.thinking) + len(d.Reasoning) + len(d.Content.signature)); err != nil {
		return err
	}
	a.thinking.WriteString(d.Content.thinking + d.Reasoning)
	a.signature.WriteString(d.Content.signature)
	if d.Content.text != "" {
		a.said.WriteString(d.Content.text)
		a.e.text(d.Content.text)
	}
	for _, call := range d.Calls {
		if err := a.piece(call); err != nil {
			return err
		}
	}
	if c.Choices[0].Finish != "" {
		a.finish = c.Choices[0].Finish
	}
	return nil
}

const maxCalls = 128

// piece adds to the call with the same index. Some servers send whole calls that all have the index 0, some of them without an
// ID, so a new ID starts a new call, and so does a name after complete arguments.
func (a *chatAnswer) piece(p chatCall) error {
	if err := a.received.add(len(p.Function.Arguments) + len(p.ID) + len(p.Function.Name)); err != nil {
		return err
	}
	for _, c := range slices.Backward(a.building) {
		if c.Index == p.Index && p.ID == "" && p.Function.Name != "" && json.Valid([]byte(c.arguments.String())) {
			break
		}
		if c.Index == p.Index && (p.ID == "" || p.ID == c.ID) {
			c.arguments.WriteString(string(p.Function.Arguments))
			if c.Function.Name == "" {
				c.Function.Name = p.Function.Name
			}
			return nil
		}
	}
	if len(a.building) >= maxCalls {
		return protocol.ErrNoResult
	}
	c := &growingCall{chatCall: p}
	c.arguments.WriteString(string(p.Function.Arguments))
	a.building = append(a.building, c)
	return nil
}

func (a *chatAnswer) result() (reply, error) {
	a.text = a.said.String()
	if a.failure == nil {
		a.failure = a.finishProblem()
	}
	if a.failure == nil {
		a.failure = a.finishCalls()
	}
	if a.failure == nil {
		messages, err := encodeAll([]any{a.message()})
		if err != nil {
			return reply{usage: a.usage}, err
		}
		a.messages = messages
	}
	return a.judge(a.failure, false, a.finish != "")
}

func (a *chatAnswer) finishProblem() error {
	switch a.finish {
	case "", "stop", "tool_calls":
		return nil
	case "length":
		return protocol.ErrTooLong
	case "model_length":
		return protocol.ErrFull
	case "content_filter":
		return protocol.ErrRefused
	case "error", "insufficient_system_resource", "aborted":
		return errBrokenOff
	}
	return protocol.ErrNoResult
}

func (a *chatAnswer) finishCalls() error {
	for i, c := range a.building {
		in, ok := input(c.arguments.String())
		if !ok {
			return protocol.ErrNoResult
		}
		if c.ID == "" { // some own servers leave it out
			c.ID = fmt.Sprintf("call-%d", i+1)
		}
		c.Type, c.Index, c.Function.Arguments = "function", 0, arguments(in)
		a.calls = append(a.calls, protocol.Call{ID: c.ID, Name: c.Function.Name, Input: in})
	}
	return nil
}

// message is the answer in the form in which it goes back. Mistral and DeepSeek want their thoughts back, too.
func (a *chatAnswer) message() map[string]any {
	m := map[string]any{"role": "assistant", "content": a.text}
	if len(a.building) > 0 {
		calls := make([]chatCall, len(a.building))
		for i, c := range a.building {
			calls[i] = c.chatCall
		}
		m["tool_calls"] = calls
	}
	thinking := a.thinking.String()
	switch {
	case thinking == "":
	case a.provider == DeepSeek:
		m["reasoning_content"] = thinking
	case a.provider == Mistral:
		parts := []contentPart{{Type: "thinking", Thinking: []contentPart{{Type: "text", Text: thinking}}, Signature: a.signature.String()}}
		if a.text != "" {
			parts = append(parts, contentPart{Type: "text", Text: a.text})
		}
		m["content"] = parts
	}
	return m
}
