package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/packs/protocol"
)

// gemini speaks Google's generateContent. Google recommends the newer Interactions API for new projects. This one is kept
// because it stores nothing by design and its history is a plain list of messages.
type gemini struct{ target }

// localID marks a call that came without an ID. The answer to it must have none either.
const localID = "local-"

type geminiRequest struct {
	System   geminiContent     `json:"systemInstruction"`
	Contents []json.RawMessage `json:"contents"`
	Tools    []geminiTools     `json:"tools,omitempty"`
	Config   geminiConfig      `json:"generationConfig"`
	Store    bool              `json:"store"`
}

type geminiContent struct {
	Role  string `json:"role,omitempty"`
	Parts []any  `json:"parts"`
}

type geminiTools struct {
	Functions []geminiFunction `json:"functionDeclarations"`
}

type geminiFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parametersJsonSchema"`
}

type geminiConfig struct {
	MaxTokens int             `json:"maxOutputTokens"`
	Thinking  geminiThinking  `json:"thinkingConfig"`
	MimeType  string          `json:"responseMimeType,omitempty"`
	Schema    json.RawMessage `json:"responseJsonSchema,omitempty"`
}

type geminiThinking struct {
	Level   string `json:"thinkingLevel"`
	Include bool   `json:"includeThoughts,omitempty"`
}

type geminiPart struct {
	Text      *string `json:"text"`
	Thought   bool    `json:"thought"`
	Signature string  `json:"thoughtSignature"`
	Call      *struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"functionCall"`
}

type geminiChunk struct {
	Candidates list[struct {
		Content struct {
			Parts list[json.RawMessage] `json:"parts"`
		} `json:"content"`
		Finish string `json:"finishReason"`
	}] `json:"candidates"`
	Feedback struct {
		Block string `json:"blockReason"`
	} `json:"promptFeedback"`
	Usage *struct {
		Prompt   int64 `json:"promptTokenCount"`
		Tools    int64 `json:"toolUsePromptTokenCount"`
		Cached   int64 `json:"cachedContentTokenCount"`
		Answer   int64 `json:"candidatesTokenCount"`
		Thinking int64 `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
	Error json.RawMessage `json:"error"`
}

func (g gemini) ask(results []protocol.Result, question string) ([]json.RawMessage, error) {
	parts := []any{}
	for _, r := range results {
		answer := map[string]any{"name": r.Name, "response": map[string]string{"output": r.Text}}
		if r.Error {
			answer["response"] = map[string]string{"error": r.Text}
		}
		if !strings.HasPrefix(r.ID, localID) {
			answer["id"] = r.ID
		}
		parts = append(parts, map[string]any{"functionResponse": answer})
	}
	if question != "" {
		parts = append(parts, map[string]string{"text": question})
	}
	return encodeAll([]any{geminiContent{Role: "user", Parts: parts}})
}

func (g gemini) request(e exchange) geminiRequest {
	q := geminiRequest{System: geminiContent{Parts: []any{map[string]string{"text": e.system}}}, Contents: e.messages}
	q.Config = geminiConfig{MaxTokens: maxTokens, Thinking: geminiThinking{Level: "medium", Include: true}}
	if len(e.tools) > 0 {
		q.Tools = []geminiTools{{}}
	}
	for _, t := range e.tools {
		q.Tools[0].Functions = append(q.Tools[0].Functions, geminiFunction{t.Name, t.Description, t.Schema})
	}
	if e.schema != nil {
		q.Config.Thinking = geminiThinking{Level: "low"}
		q.Config.MimeType, q.Config.Schema = "application/json", e.schema
	}
	return q
}

func (g gemini) call(ctx context.Context, e exchange) (out reply, err error) {
	raw, err := json.Marshal(g.request(e))
	if err != nil {
		return reply{}, fmt.Errorf("encode the request: %w", err)
	}
	sent := attempt{sent: len(raw), most: maxTokens, started: time.Now()}
	path := "/v1beta/models/" + url.PathEscape(g.Model) + ":streamGenerateContent?alt=sse"
	s, err := g.post(ctx, path, map[string]string{"X-Goog-Api-Key": string(g.Key)}, raw)
	if err != nil {
		return reply{usage: g.lost(err, sent)}, err
	}
	defer s.Close()
	a := geminiAnswer{e: e}
	for data, err := range s.events() { // to the end: the last chunk can come after the reason to finish
		if err == nil {
			err = a.take(data)
		}
		if err != nil {
			a.failure = err
			break
		}
	}
	sent.received = a.received
	a.usage = g.settle(a.used, a.finish != "" || a.blocked, sent)
	return a.result()
}

type geminiAnswer struct {
	e exchange
	reply
	parts    []any
	open     *strings.Builder // the text part that still grows
	thought  bool             // the last part was one
	said     strings.Builder
	used     tokens
	received amount
	finish   string
	blocked  bool
	failure  error
}

func (a *geminiAnswer) take(data []byte) error {
	var c geminiChunk
	if err := json.Unmarshal(data, &c); err != nil {
		return fmt.Errorf("read a chunk: %w", err)
	}
	if c.Error.Kind() == '{' {
		var p problem
		_ = json.Unmarshal(c.Error, &p) // without its codes it is an unknown error, which is right
		return &apiError{words: p.words()}
	}
	if u := c.Usage; u != nil { // of everything until now
		a.used = tokens{input: u.Prompt + u.Tools - u.Cached, read: u.Cached, output: u.Answer + u.Thinking}
	}
	a.blocked = a.blocked || c.Feedback.Block != ""
	if len(c.Candidates) == 0 {
		return nil
	}
	for _, raw := range c.Candidates[0].Content.Parts {
		if err := a.part(raw); err != nil {
			return err
		}
	}
	if c.Candidates[0].Finish != "" {
		a.finish = c.Candidates[0].Finish
	}
	return nil
}

// part shows a piece of the answer and keeps it for the history. Pieces with a signature have to go back exactly as they
// came. Plain text between them is put together, and summaries of thoughts are only for people.
func (a *geminiAnswer) part(raw json.RawMessage) error {
	var p geminiPart
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("read a part: %w", err)
	}
	if err := a.received.add(len(raw)); err != nil {
		return err
	}
	if a.thought && !p.Thought {
		a.e.note("")
	}
	a.thought = p.Thought
	if p.Text != nil && p.Thought {
		if title, ok := heading(*p.Text); ok {
			a.e.note("")
			a.e.note(title)
		}
	} else if p.Text != nil && *p.Text != "" {
		a.said.WriteString(*p.Text)
		a.e.text(*p.Text)
	}
	if p.Signature == "" && p.Text != nil {
		if p.Thought || *p.Text == "" {
			return nil
		}
		if a.open == nil {
			a.open = new(strings.Builder)
			a.parts = append(a.parts, a.open)
		}
		a.open.WriteString(*p.Text)
		return nil
	}
	a.open = nil
	a.parts = append(a.parts, append(json.RawMessage(nil), raw...))
	if p.Call == nil {
		return nil
	}
	in, ok := input(string(p.Call.Args))
	if !ok {
		a.failure = protocol.ErrNoResult
		return nil
	}
	id := p.Call.ID
	if id == "" {
		id = localID + strconv.Itoa(len(a.calls)+1)
	}
	a.calls = append(a.calls, protocol.Call{ID: id, Name: p.Call.Name, Input: in})
	return nil
}

// heading finds the bold title with which Google starts each summary of a thought. The rest is too long for a note.
func heading(text string) (string, bool) {
	_, rest, ok := strings.Cut(text, "**")
	if !ok {
		return "", false
	}
	title, _, ok := strings.Cut(rest, "**")
	return title, ok && title != "" && len(title) <= 200
}

func (a *geminiAnswer) result() (reply, error) {
	a.text = a.said.String()
	if a.failure == nil {
		a.failure = finishProblem(a.finish)
	}
	for i, p := range a.parts {
		if text, ok := p.(*strings.Builder); ok {
			a.parts[i] = map[string]string{"text": text.String()}
		}
	}
	if len(a.parts) > 0 && a.failure == nil {
		messages, err := encodeAll([]any{geminiContent{Role: "model", Parts: a.parts}})
		if err != nil {
			return reply{usage: a.usage}, err
		}
		a.messages = messages
	}
	return a.judge(a.failure, a.blocked, a.finish != "")
}

func finishProblem(reason string) error {
	switch reason {
	case "", "STOP":
		return nil
	case "MAX_TOKENS":
		return protocol.ErrTooLong
	case "SAFETY", "PROHIBITED_CONTENT", "BLOCKLIST", "SPII", "RECITATION", "LANGUAGE":
		return protocol.ErrRefused
	}
	return protocol.ErrNoResult // a broken or unexpected call of a tool, and reasons that came later than this module
}
