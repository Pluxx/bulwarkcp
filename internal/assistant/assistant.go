// Package assistant talks to the Claude API. It never acts itself: tools run through the function it is given, which decides.
package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"
)

const (
	DefaultModel = "claude-opus-5-6"

	maxTokens = 16000 // of one response, thinking included
	maxSteps  = 12    // model calls for one question
	maxCalls  = 40    // tool calls for one question

	// MaxHistory is the size of the messages up to which a conversation goes on.
	MaxHistory = 1 << 20

	answerLimit = 5 * time.Minute
	singleLimit = 50 * time.Second // below the proxy's timeout
)

// Failure is a reason to stop that a person can understand.
type Failure struct{ Code, Message string }

func (f *Failure) Error() string { return f.Message }

var (
	ErrRefused   = &Failure{"refused", "Claude declined this request. Nothing of this answer is kept; ask in a different way."}
	ErrTooLong   = &Failure{"too_long", "The answer became too long and was cut off. Ask for a smaller part."}
	ErrSteps     = &Failure{"too_many_steps", "This took too many steps, so it was stopped. Ask for a smaller part."}
	ErrTimeout   = &Failure{"timeout", "This took too long, so it was stopped. Ask for a smaller part."}
	ErrFull      = &Failure{"conversation_full", "This conversation is full. Start a new one."}
	ErrNoResult  = &Failure{"no_result", "Claude gave no usable result. Try again or say it differently."}
	ErrUnhealthy = &Failure{"unavailable", "Claude can't be reached at the moment. Try again in a few minutes."}
)

type Client struct {
	Key, Model string
	BaseURL    string // empty for Anthropic
	// Own is a server of the operator that speaks the same protocol, such as Ollama. It gets only the basic parts of a
	// request, and costs nothing.
	Own  bool
	HTTP *http.Client
}

type Tool struct {
	Name, Description string
	Schema            json.RawMessage
}

type Result struct {
	Text  string
	Error bool
}

type Usage struct {
	Input, Output int64
	Cost          int64 // in millionths of a dollar
}

// Turn is one question with everything needed to answer it.
type Turn struct {
	System string
	Tools  []Tool
	// History holds the messages exactly as they were sent and received. It only ever grows at the end: the API refuses
	// thinking blocks after any change to what came before them.
	History []json.RawMessage
	Call    func(ctx context.Context, name string, input json.RawMessage) Result
	Text    func(string)
	Note    func(string) // what the model is doing, in a few words, before the answer
	// Spend is called around each model call: first with nothing used, to stop when the budget is gone.
	Spend func(ctx context.Context, used Usage) error
}

func (c Client) api() anthropic.Client {
	key := c.Key
	if key == "" {
		key = "none" // the SDK wants one, a server of one's own often doesn't
	}
	opts := []option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithAPIKey(key), option.WithMaxRetries(2), option.WithStreamIdleTimeout(90 * time.Second)}
	if c.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(c.BaseURL))
	}
	if c.HTTP != nil {
		opts = append(opts, option.WithHTTPClient(c.HTTP))
	}
	return anthropic.NewClient(opts...)
}

func (c Client) params(system string, effort anthropic.BetaOutputConfigEffort) anthropic.BetaMessageNewParams {
	p := anthropic.BetaMessageNewParams{Model: c.Model, MaxTokens: maxTokens, System: []anthropic.BetaTextBlockParam{{Text: system}}}
	if c.Own {
		return p
	}
	p.OutputConfig = anthropic.BetaOutputConfigParam{Effort: effort}
	thinking := &anthropic.BetaThinkingConfigAdaptiveParam{}
	if !strings.HasPrefix(c.Model, "claude-haiku-") { // which has neither
		thinking.Display = anthropic.BetaThinkingConfigAdaptiveDisplayUpdates
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
		p.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01, anthropic.AnthropicBetaThinkingDisplayUpdates2026_08_18}
	}
	p.Thinking = anthropic.BetaThinkingConfigParamUnion{OfAdaptive: thinking}
	return p
}

// Answer runs the loop of model and tool calls for one question. On success t.History includes the question and the answer.
// On failure it ends at the last complete step, and after a refusal it is what it was before.
func (c Client) Answer(ctx context.Context, t *Turn, question string) error {
	ctx, cancel := context.WithTimeout(ctx, answerLimit)
	defer cancel()
	before := t.History
	if err := t.append(anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(question))); err != nil {
		return err
	}
	params := c.params(t.System, anthropic.BetaOutputConfigEffortMedium)
	if !c.Own {
		params.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
	}
	for _, tool := range t.Tools {
		var schema anthropic.BetaToolInputSchemaParam
		if err := json.Unmarshal(tool.Schema, &schema); err != nil {
			return fmt.Errorf("schema of %s: %w", tool.Name, err)
		}
		params.Tools = append(params.Tools, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{Name: tool.Name, Description: anthropic.String(tool.Description), InputSchema: schema}})
	}
	calls := 0
	for range maxSteps {
		if t.size() > MaxHistory {
			return ErrFull
		}
		params.Messages = make([]anthropic.BetaMessageParam, len(t.History))
		for i, raw := range t.History {
			params.Messages[i] = param.Override[anthropic.BetaMessageParam](raw)
		}
		reply, err := c.send(ctx, params, t.Text, t.Note, t.Spend)
		if errors.Is(err, ErrRefused) {
			t.History = before
		}
		if err != nil {
			return err
		}
		if reply.StopReason != anthropic.BetaStopReasonToolUse {
			return t.append(reply.ToParam())
		}
		results := []anthropic.BetaContentBlockParamUnion{}
		for _, block := range reply.Content {
			use, ok := block.AsAny().(anthropic.BetaToolUseBlock)
			if !ok {
				continue
			}
			res := Result{Text: "Not run: too many tool calls for one question.", Error: true}
			if calls++; calls <= maxCalls {
				res = t.Call(ctx, use.Name, json.RawMessage(use.JSON.Input.Raw()))
			}
			results = append(results, anthropic.NewBetaToolResultBlock(use.ID, res.Text, res.Error))
		}
		if len(results) == 0 {
			return ErrNoResult
		}
		if ctx.Err() != nil {
			return c.explain(ctx, ctx.Err())
		}
		if err := t.append(reply.ToParam(), anthropic.NewBetaUserMessage(results...)); err != nil {
			return err
		}
	}
	return ErrSteps
}

func (t *Turn) append(messages ...anthropic.BetaMessageParam) error {
	next := slices.Clone(t.History)
	for _, m := range messages {
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		next = append(next, raw)
	}
	t.History = next
	return nil
}

func (t *Turn) size() (n int) {
	for _, raw := range t.History {
		n += len(raw)
	}
	return n
}

// Fill asks for one answer in the shape of schema, without tools and history.
func (c Client) Fill(ctx context.Context, system, text string, schema map[string]any, spend func(context.Context, Usage) error, into any) error {
	ctx, cancel := context.WithTimeout(ctx, singleLimit)
	defer cancel()
	if c.Own { // where nothing enforces the shape
		raw, err := json.Marshal(schema)
		if err != nil {
			return err
		}
		system += "\n\nAnswer with one JSON object and nothing else. It has to fit this JSON schema:\n" + string(raw)
	}
	params := c.params(system, anthropic.BetaOutputConfigEffortLow)
	if !c.Own {
		params.OutputConfig.Format = anthropic.BetaJSONOutputFormatParam{Schema: schema}
	}
	params.Messages = []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(text))}
	reply, err := c.send(ctx, params, func(string) {}, nil, spend)
	if err != nil {
		return err
	}
	for _, block := range slices.Backward(reply.Content) {
		if b, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			if json.Unmarshal([]byte(object(b.Text)), into) == nil {
				return nil
			}
			break
		}
	}
	return ErrNoResult
}

// object cuts away what a smaller model writes around its JSON.
func object(text string) string {
	from, to := strings.IndexByte(text, '{'), strings.LastIndexByte(text, '}')
	if from < 0 || to < from {
		return text
	}
	return text[from : to+1]
}

// send makes one model call. It returns a message only when it ended normally, so that cut-off tool calls never run.
func (c Client) send(ctx context.Context, params anthropic.BetaMessageNewParams, text, note func(string), spend func(context.Context, Usage) error) (*anthropic.BetaMessage, error) {
	if err := spend(ctx, Usage{}); err != nil {
		return nil, err
	}
	api := c.api()
	stream := api.Beta.Messages.NewStreaming(ctx, params)
	defer stream.Close()
	var reply anthropic.BetaMessage
	var failure error
	for failure == nil && stream.Next() {
		event := stream.Current()
		failure = reply.Accumulate(event)
		if event.Type == "content_block_delta" && event.Delta.Type == "text_delta" {
			text(event.Delta.Text)
		}
		if event.Type == "content_block_delta" && event.Delta.Type == "thinking_delta" && note != nil && !c.Own && event.Delta.Thinking != "" {
			note(event.Delta.Thinking)
		}
		if event.Type == "content_block_stop" && note != nil {
			note("") // the next one is about something else
		}
	}
	if failure == nil {
		failure = stream.Err()
	}
	// Tokens are paid for even when the answer is of no use or the person has left.
	if used := c.usage(reply.Usage); used != (Usage{}) {
		if err := spend(context.WithoutCancel(ctx), used); err != nil && failure == nil && reply.StopReason == anthropic.BetaStopReasonToolUse {
			return nil, err
		}
	}
	if failure != nil {
		return nil, c.explain(ctx, failure)
	}
	switch reply.StopReason {
	case anthropic.BetaStopReasonEndTurn, anthropic.BetaStopReasonStopSequence, anthropic.BetaStopReasonToolUse:
		if len(reply.Content) == 0 {
			return nil, ErrNoResult
		}
		return &reply, nil
	case anthropic.BetaStopReasonRefusal:
		return nil, ErrRefused
	case anthropic.BetaStopReasonMaxTokens:
		return nil, ErrTooLong
	case anthropic.BetaStopReasonModelContextWindowExceeded:
		return nil, ErrFull
	case anthropic.BetaStopReasonSchemaEnforcementFailed:
		return nil, ErrNoResult
	}
	return nil, ErrUnhealthy
}

// usage adds up all attempts: after a fallback the top level covers only the last one.
func (c Client) usage(u anthropic.BetaUsage) Usage {
	count := func(model string, input, written, read, output int64) Usage {
		used := Usage{Input: input + written + read, Output: output}
		if !c.Own {
			used.Cost = cost(model, input, written, read, output)
		}
		return used
	}
	if len(u.Iterations) == 0 {
		return count(c.Model, u.InputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens, u.OutputTokens)
	}
	var sum Usage
	for _, i := range u.Iterations {
		one := count(cmp.Or(i.Model, c.Model), i.InputTokens, i.CacheCreationInputTokens, i.CacheReadInputTokens, i.OutputTokens)
		sum = Usage{sum.Input + one.Input, sum.Output + one.Output, sum.Cost + one.Cost}
	}
	return sum
}

func (c Client) explain(ctx context.Context, err error) error {
	var api *anthropic.Error
	if c.Own {
		return ownProblem(ctx, err)
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return ErrTimeout
	case errors.Is(err, context.Canceled):
		return err
	case !errors.As(err, &api):
		return ErrUnhealthy
	}
	switch api.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return &Failure{"key_refused", "Anthropic refused the API key. An owner can change it in the settings."}
	case http.StatusPaymentRequired:
		return &Failure{"billing", "The Anthropic account has a billing problem. An owner has to solve it there."}
	case http.StatusNotFound:
		return &Failure{"model_unknown", "Anthropic doesn't know the model " + c.Model + ". An owner can change it in the settings."}
	case http.StatusTooManyRequests:
		return &Failure{"provider_limit", "The limit of the Anthropic account is reached. Try again later."}
	case http.StatusBadRequest:
		if strings.Contains(strings.ToLower(api.Error()), "data retention") {
			return &Failure{"retention", "This model needs 30-day data retention, which is switched off in the Anthropic account. Choose another model or change it there."}
		}
		return &Failure{"request_refused", "Anthropic refused the request (" + api.RequestID + "). Start a new conversation, or check the model in the settings."}
	}
	return ErrUnhealthy
}

// ownProblem explains errors of a server of one's own, whose reasons are not Anthropic's.
func ownProblem(ctx context.Context, err error) error {
	var api *anthropic.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return ErrTimeout
	case errors.Is(err, context.Canceled):
		return err
	case errors.As(err, &api):
		return &Failure{"own_refused", fmt.Sprintf("Your AI server answered with the error %d. Check the model and the key in the settings.", api.StatusCode)}
	}
	return &Failure{"own_unavailable", "Your AI server can't be reached. Check its address in the settings."}
}

// OwnNotice is the Notice for a server of the operator's own.
const OwnNotice = "What you ask, and the logs, settings and status needed to answer, are sent to the server you enter here. " +
	"Passwords, keys, email and IP addresses are masked first, as far as they can be recognized. Conversations in the panel are deleted after 30 days."

// Notice says once, before consent, what happens with the data.
func Notice(model string) string {
	text := "What you ask, and the logs, settings and status needed to answer, are sent to Anthropic, a company in the USA. " +
		"Passwords, keys, email and IP addresses are masked first, as far as they can be recognized. Conversations in the panel are deleted after 30 days."
	if NeedsRetention(model) {
		text += " The model " + model + " requires Anthropic to keep the data for 30 days."
	}
	return text
}

// NeedsRetention lists the models that can't be used without 30-day retention at the provider.
func NeedsRetention(model string) bool {
	return model == DefaultModel || strings.HasPrefix(model, "claude-fable-5") || strings.HasPrefix(model, "claude-mythos-5")
}
