// Package llm is the LLM Module: it turns one request of the panel into calls of a language model. It decides nothing and
// keeps nothing; keys, budget, tools and conversations are the panel's.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"bulwarkcp/internal/packs/protocol"
)

const (
	Name = "llm"

	maxTokens = 16000 // of one answer, thinking included
	limit     = protocol.CallLimit - 20*time.Second
)

// Module implements protocol.Handler.
type Module struct {
	Version string
	http    *http.Client
	hosts   map[string]map[string]host
}

func New(version string) *Module {
	return &Module{Version: version, http: newClient(), hosts: hosts}
}

func (m *Module) Hello() protocol.Hello {
	return protocol.Hello{Name: Name, Version: m.Version, Protocol: protocol.Version, Providers: describe()}
}

// target is where to send a request.
type target struct {
	protocol.Target
	name string // for messages
	host host
	own  bool
	http *http.Client
}

// exchange is one model call.
type exchange struct {
	system   string
	tools    []protocol.Tool
	messages []json.RawMessage // everything so far, in the provider's own form
	schema   json.RawMessage   // of the answer; nil for free text
	text     func(string)
	note     func(string)
}

type reply struct {
	text     string // the whole answer
	calls    []protocol.Call
	messages []json.RawMessage // of the model, to be sent back unchanged with the next request
	usage    protocol.Usage    // set even when there is an error
}

// adapter speaks the language of one provider.
type adapter interface {
	// ask puts the results of tools and a question into the messages of the user. Either may be missing.
	ask(results []protocol.Result, question string) ([]json.RawMessage, error)
	// call returns without an error only when the answer is complete, so that cut-off tool calls never run.
	call(ctx context.Context, e exchange) (reply, error)
}

func (m *Module) open(t protocol.Target) (target, error) {
	p := protocol.Hello{Providers: providers}.Provider(t.Provider)
	if p == nil {
		return target{}, &protocol.Failure{Code: "provider_unknown", Message: "This version of the LLM Module doesn't know the chosen provider."}
	}
	to := target{Target: t, name: p.Name, own: p.Own, http: m.http}
	if p.Own {
		to.host = host{url: strings.TrimRight(t.BaseURL, "/"), factor: 1}
		return to, checkOwn(t)
	}
	found, ok := m.hosts[t.Provider][t.Region]
	if !ok || t.BaseURL != "" || t.Format != "" {
		return target{}, protocol.ErrBadRequest
	}
	if t.Key == "" {
		return target{}, &protocol.Failure{Code: "key_missing", Message: "There is no API key for " + p.Name + ". An owner can enter it in the settings."}
	}
	to.host = found
	return to, nil
}

func (t target) adapter() adapter {
	switch {
	case t.Provider == Google:
		return gemini{t}
	case t.Provider == OpenAI:
		return responses{t}
	case t.Provider == Mistral, t.Provider == DeepSeek, t.own && t.Format == formatChat:
		return chat{t}
	}
	return claude{t}
}

// checkOwn accepts https anywhere, and plain http only inside the own network.
func checkOwn(t protocol.Target) error {
	bad := &protocol.Failure{Code: "own_address", Message: "The address of your AI server isn't valid. Use https, or the IP address of a server in your own network."}
	if t.Region != "" || (t.Format != "" && t.Format != formatAnthropic && t.Format != formatChat) {
		return protocol.ErrBadRequest
	}
	u, err := url.Parse(t.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(t.BaseURL, "?#;") {
		return bad
	}
	if u.Scheme == "https" || (u.Scheme == "http" && u.Hostname() == "localhost") {
		return nil
	}
	if ip, err := netip.ParseAddr(u.Hostname()); u.Scheme == "http" && err == nil && (ip.IsLoopback() || ip.IsPrivate()) {
		return nil
	}
	return bad
}

func (m *Module) Step(ctx context.Context, s *protocol.Step, out protocol.Stream) (protocol.Done, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	to, err := m.open(s.Target)
	if err != nil {
		return protocol.Done{}, err
	}
	for _, t := range s.Tools {
		if !takesObject(t.Schema) {
			return protocol.Done{}, protocol.ErrBadRequest
		}
	}
	a := to.adapter()
	asked, err := a.ask(s.Results, s.Question)
	if err != nil {
		return protocol.Done{}, err
	}
	messages := append(s.History[:len(s.History):len(s.History)], asked...)
	r, err := a.call(ctx, exchange{system: s.System, tools: s.Tools, messages: messages, text: out.Text, note: out.Note})
	if err != nil {
		return protocol.Done{Usage: r.usage}, to.explain(ctx, err)
	}
	return protocol.Done{Calls: r.calls, Messages: append(asked, r.messages...), Usage: r.usage}, nil
}

const secondTry = "\n\nYour last answer couldn't be used, because it didn't fit the required form. Keep to it exactly."

// Fill checks every answer against the schema, also of providers that promise to keep to it, and asks a second time if needed.
func (m *Module) Fill(ctx context.Context, f *protocol.Fill) (protocol.Done, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	to, err := m.open(f.Target)
	if err != nil {
		return protocol.Done{}, err
	}
	a := to.adapter()
	job, err := jobOf(f)
	if err != nil {
		return protocol.Done{}, err
	}
	var used protocol.Usage
	question := job.input
	for range 2 {
		asked, err := a.ask(nil, question)
		if err != nil {
			return protocol.Done{Usage: used}, err
		}
		r, err := a.call(ctx, exchange{system: job.system, messages: asked, schema: job.schema, text: func(string) {}, note: func(string) {}})
		used = used.Add(r.usage)
		if err != nil && !errors.Is(err, protocol.ErrNoResult) {
			return protocol.Done{Usage: used}, to.explain(ctx, err)
		}
		if err == nil {
			if value, err := job.accept(r.text); err == nil {
				return protocol.Done{Value: value, Usage: used}, nil
			}
		}
		question = job.input + secondTry
	}
	return protocol.Done{Usage: used}, protocol.ErrNoResult
}
