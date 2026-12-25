package llm

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/ssestream"

	"bulwarkcp/internal/packs/protocol"
)

// claude speaks the Messages API of Anthropic. An own server that speaks it, such as Ollama, gets only the basic parts of
// a request.
type claude struct{ target }

func (c claude) api() anthropic.Client {
	key := string(c.Key)
	if key == "" {
		key = "none" // the SDK wants one, a server of one's own often doesn't
	}
	limited := *c.http
	limited.Transport = sparse{c.http.Transport}
	return anthropic.NewClient(option.WithoutEnvironmentDefaults(), option.WithAPIKey(key), option.WithBaseURL(c.host.url), option.WithHTTPClient(&limited),
		option.WithMaxRetries(0), option.WithStreamIdleTimeout(silence))
}

func (c claude) ask(results []protocol.Result, question string) ([]json.RawMessage, error) {
	blocks := []anthropic.BetaContentBlockParamUnion{}
	for _, r := range results {
		blocks = append(blocks, anthropic.NewBetaToolResultBlock(r.ID, r.Text, r.Error))
	}
	if question != "" {
		blocks = append(blocks, anthropic.NewBetaTextBlock(question))
	}
	return encodeAll([]any{anthropic.NewBetaUserMessage(blocks...)})
}

func (c claude) request(e exchange) (anthropic.BetaMessageNewParams, error) {
	p := anthropic.BetaMessageNewParams{Model: c.Model, MaxTokens: maxTokens, System: []anthropic.BetaTextBlockParam{{Text: e.system}}}
	for _, raw := range e.messages {
		p.Messages = append(p.Messages, param.Override[anthropic.BetaMessageParam](raw))
	}
	for _, t := range e.tools {
		schema := param.Override[anthropic.BetaToolInputSchemaParam](t.Schema) // read by the SDK, parts of it would get lost
		p.Tools = append(p.Tools, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{Name: t.Name, Description: anthropic.String(t.Description), InputSchema: schema}})
	}
	if c.own {
		if e.schema != nil {
			p.System[0].Text += inWords(e.schema)
		}
		return p, nil
	}
	return p, c.extras(&p, e)
}

// extras are the parts that only Anthropic's own servers understand.
func (c claude) extras(p *anthropic.BetaMessageNewParams, e exchange) error {
	p.OutputConfig.Effort = anthropic.BetaOutputConfigEffortMedium
	if e.schema == nil {
		p.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
	} else {
		schema, err := withoutLimits(e.schema)
		if err != nil {
			return err
		}
		p.OutputConfig = anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffortLow, Format: anthropic.BetaJSONOutputFormatParam{Schema: schema}}
	}
	thinking := &anthropic.BetaThinkingConfigAdaptiveParam{}
	if find(Anthropic, c.Model) != nil && !strings.HasPrefix(c.Model, "claude-haiku-") { // which has neither
		thinking.Display = anthropic.BetaThinkingConfigAdaptiveDisplayUpdates
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
		p.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01, anthropic.AnthropicBetaThinkingDisplayUpdates2026_08_18}
	}
	p.Thinking = anthropic.BetaThinkingConfigParamUnion{OfAdaptive: thinking}
	return nil
}

func (c claude) call(ctx context.Context, e exchange) (reply, error) {
	params, err := c.request(e)
	if err != nil {
		return reply{}, err
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return reply{}, protocol.ErrBadRequest // its text may quote a message
	}
	sent := attempt{sent: len(raw), most: maxTokens, started: time.Now()}
	api := c.api()
	stream, err := persist(ctx, func(ctx context.Context) (*ssestream.Stream[anthropic.BetaRawMessageStreamEventUnion], error) {
		s := api.Beta.Messages.NewStreaming(ctx, params)
		if err := s.Err(); err != nil {
			_ = s.Close()
			return nil, c.reason(err)
		}
		return s, nil
	})
	if err != nil {
		return reply{usage: c.lost(err, sent)}, err
	}
	defer stream.Close()
	a := claudeAnswer{e: e, own: c.own}
	for !a.ended && a.failure == nil && stream.Next() {
		a.failure = a.take(stream.Current())
	}
	if a.failure == nil && !a.ended && stream.Err() != nil {
		a.failure = c.reason(stream.Err())
	}
	sent.received = a.received
	a.usage = c.usage(a.message, sent)
	return a.result()
}

// claudeAnswer collects the pieces itself: the SDK copies the whole text for each of them, and makes {} of broken arguments.
type claudeAnswer struct {
	e exchange
	reply
	own      bool
	message  anthropic.BetaMessage
	open     map[int64]*claudeBlock
	received amount
	broken   bool // the arguments of a call
	ended    bool
	failure  error
}

type claudeBlock struct{ text, thinking, signature, input strings.Builder }

func (a *claudeAnswer) take(ev anthropic.BetaRawMessageStreamEventUnion) error {
	switch ev.Type {
	case "content_block_delta":
		return a.piece(ev)
	case "message_start":
		if a.open != nil {
			return errBrokenOff
		}
		a.open = map[int64]*claudeBlock{}
	case "content_block_start":
		if a.open == nil || a.open[ev.Index] != nil {
			return errBrokenOff
		}
		a.open[ev.Index] = &claudeBlock{}
	case "content_block_stop":
		if err := a.close(ev); err != nil {
			return err
		}
		a.e.note("") // the next one is about something else
	case "message_stop":
		if len(a.open) > 0 || a.message.ID == "" {
			return errBrokenOff
		}
		a.ended = true
	}
	if err := a.received.add(len(ev.ContentBlock.RawJSON())); err != nil {
		return err
	}
	if err := a.message.Accumulate(ev); err != nil {
		return errBrokenOff // the original may quote the answer
	}
	return nil
}

func (a *claudeAnswer) piece(ev anthropic.BetaRawMessageStreamEventUnion) error {
	b := a.open[ev.Index]
	if b == nil {
		return errBrokenOff
	}
	d := ev.Delta
	size := len(d.Text) + len(d.Thinking) + len(d.Signature) + len(d.PartialJSON)
	if size == 0 {
		size = len(ev.RawJSON())
	}
	if err := a.received.add(size); err != nil {
		return err
	}
	switch d.Type {
	case "text_delta":
		b.text.WriteString(d.Text)
		a.e.text(d.Text)
	case "thinking_delta":
		b.thinking.WriteString(d.Thinking)
		if !a.own && d.Thinking != "" {
			a.e.note(d.Thinking)
		}
	case "signature_delta":
		b.signature.WriteString(d.Signature)
	case "input_json_delta":
		b.input.WriteString(d.PartialJSON)
	default:
		if a.message.Accumulate(ev) != nil {
			return errBrokenOff
		}
	}
	return nil
}

// close puts the pieces of a block into the message.
func (a *claudeAnswer) close(ev anthropic.BetaRawMessageStreamEventUnion) error {
	b := a.open[ev.Index]
	if b == nil || ev.Index < 0 || ev.Index >= int64(len(a.message.Content)) {
		return errBrokenOff
	}
	delete(a.open, ev.Index)
	to := &a.message.Content[ev.Index]
	to.Text += b.text.String()
	to.Thinking += b.thinking.String()
	to.Signature += b.signature.String()
	if b.input.Len() == 0 {
		return nil
	}
	in, ok := input(b.input.String())
	if ok {
		to.Input = in
	}
	a.broken = a.broken || !ok && !ev.Incomplete
	return nil
}

func (a *claudeAnswer) result() (reply, error) {
	if a.failure == nil {
		a.failure = stopProblem(a.message.StopReason)
	}
	if a.failure == nil && a.ended && (a.broken || !a.collect()) {
		a.failure = protocol.ErrNoResult
	}
	return a.judge(a.failure, false, a.ended)
}

// collect fills in the reply. It refuses calls that the reason to stop doesn't announce: the next request would have to answer
// them, but nobody ran them.
func (a *claudeAnswer) collect() bool {
	a.message.Content = afterFallback(a.message.Content)
	for _, block := range a.message.Content {
		switch b := block.AsAny().(type) {
		case anthropic.BetaTextBlock:
			if b.Text != "" {
				a.text = b.Text // of a filled form only the last one counts
			}
		case anthropic.BetaToolUseBlock:
			in, ok := input(b.JSON.Input.Raw())
			if !ok {
				return false
			}
			a.calls = append(a.calls, protocol.Call{ID: b.ID, Name: b.Name, Input: in})
		}
	}
	raw, err := json.Marshal(a.message.ToParam())
	if err != nil {
		return false
	}
	a.messages = []json.RawMessage{raw}
	return (a.message.StopReason == anthropic.BetaStopReasonToolUse) == (len(a.calls) > 0)
}

// afterFallback leaves out what a model did before it declined and another one took over. Anthropic wants its calls neither run
// nor sent back, and its thinking neither; its text stays.
func afterFallback(blocks []anthropic.BetaContentBlockUnion) (kept []anthropic.BetaContentBlockUnion) {
	last := -1
	for i, b := range blocks {
		if b.Type == "fallback" {
			last = i
		}
	}
	for i, b := range blocks {
		if i >= last || b.Type == "fallback" || b.Type == "text" {
			kept = append(kept, b)
		}
	}
	return kept
}

func stopProblem(reason anthropic.BetaStopReason) error {
	switch reason {
	case anthropic.BetaStopReasonEndTurn, anthropic.BetaStopReasonStopSequence, anthropic.BetaStopReasonToolUse:
		return nil
	case anthropic.BetaStopReasonRefusal:
		return protocol.ErrRefused
	case anthropic.BetaStopReasonMaxTokens:
		return protocol.ErrTooLong
	case anthropic.BetaStopReasonModelContextWindowExceeded:
		return protocol.ErrFull
	case "":
		return errBrokenOff
	}
	return protocol.ErrNoResult // pause_turn belongs to tools of Anthropic's own, which are never offered
}

// usage adds up all attempts: after a fallback the top level covers only the last one.
func (c claude) usage(m anthropic.BetaMessage, sent attempt) protocol.Usage {
	u := m.Usage
	if m.StopReason == "" || len(u.Iterations) == 0 {
		return c.settle(tokens{u.InputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens, u.OutputTokens}, m.StopReason != "", sent)
	}
	var sum protocol.Usage
	for _, i := range u.Iterations {
		sum = sum.Add(c.bill(cmp.Or(i.Model, c.Model), tokens{i.InputTokens, i.CacheCreationInputTokens, i.CacheReadInputTokens, i.OutputTokens}))
	}
	if sum == (protocol.Usage{}) {
		return c.settle(tokens{}, false, sent)
	}
	return sum
}

// reason translates errors of the SDK. Their text holds the answer of the server, so it is only searched, never shown.
func (c claude) reason(err error) error {
	api, ok := errors.AsType[*anthropic.Error](err)
	if !ok {
		return err
	}
	out := &apiError{status: api.StatusCode}
	if api.Response != nil {
		out.wait, out.known = retryAfter(api.Response.Header)
		out.stay = api.Response.Header.Get("X-Should-Retry") == "false"
	}
	text := strings.ToLower(api.Error())
	switch {
	case c.own:
	case strings.Contains(text, "data retention"):
		return c.fail("retention", "This model needs 30-day data retention, which is switched off in the Anthropic account. Choose another model or change it there.")
	case strings.Contains(text, "credit balance"):
		out.words = []string{"credit_balance_exhausted"}
	}
	return out
}
