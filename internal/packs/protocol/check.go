package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	maxTools    = 256
	maxCalls    = 256
	maxHistory  = 4096 // messages
	maxTokens   = 1 << 30
	maxCost     = 1_000_000_000 // a thousand dollars for one request is a mistake
	maxMessage  = 500           // characters of a failure's message
	maxProvider = 32
	maxKey      = 4096
	maxModels   = 64
	maxChoices  = 16
	maxPrice    = 10_000 // dollars for a million tokens
)

var (
	word      = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	fixedWord = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	rowID     = regexp.MustCompile(`^r[1-9][0-9]{0,3}$`)
	toolName  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	callID    = regexp.MustCompile(`^[!-~]{1,512}$`)
	keyText   = regexp.MustCompile(`^[!-~]*$`)
	// A model's name becomes part of an address at Google, so it can't start with a dot. Slashes and @ occur on own servers.
	modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,127}$`)
)

func (r *Request) check() error {
	if r.Protocol != Version {
		return errors.New("another protocol")
	}
	if (r.Type == TypeStep) != (r.Step != nil) || (r.Type == TypeFill) != (r.Fill != nil) {
		return errors.New("type and content don't match")
	}
	switch r.Type {
	case TypeHello:
		return nil
	case TypeStep:
		return r.Step.check()
	case TypeFill:
		return r.Fill.check()
	}
	return errors.New("unknown type")
}

func (t Target) check() error {
	switch {
	case !word.MatchString(t.Provider):
		return errors.New("provider: invalid")
	case !modelID.MatchString(t.Model):
		return errors.New("model: invalid")
	case len(t.Key) > maxKey || !keyText.MatchString(string(t.Key)):
		return errors.New("key: too long or invalid characters")
	case t.Region != "" && !word.MatchString(t.Region), t.Format != "" && !word.MatchString(t.Format):
		return errors.New("region or format: invalid")
	case len(t.BaseURL) > 2048:
		return errors.New("address: too long")
	}
	return nil
}

func (s *Step) check() error {
	if err := s.Target.check(); err != nil {
		return err
	}
	if len(s.Tools) > maxTools || len(s.History) > maxHistory || len(s.Results) > maxCalls {
		return errors.New("too many tools, messages or results")
	}
	if s.Question == "" && len(s.Results) == 0 {
		return errors.New("neither a question nor results")
	}
	if len(s.Results) > 0 && len(s.History) == 0 {
		return errors.New("results without history")
	}
	names := map[string]bool{}
	for i, t := range s.Tools {
		if !toolName.MatchString(t.Name) || names[t.Name] || !isObject(t.Schema) {
			return fmt.Errorf("tool %d: invalid", i)
		}
		names[t.Name] = true
	}
	for i, r := range s.Results {
		if !callID.MatchString(r.ID) || !toolName.MatchString(r.Name) {
			return fmt.Errorf("result %d: invalid", i)
		}
	}
	return checkObjects(s.History)
}

func (f *Fill) check() error {
	if err := f.Target.check(); err != nil {
		return err
	}
	own := f.System != "" || f.Schema != nil
	switch f.Task {
	case "":
		if f.System == "" || !isObject(f.Schema) || f.Input == "" || f.Log != nil {
			return errors.New("a system text, a schema and an input are needed")
		}
	case TaskLogCheck:
		if own || f.Input != "" || f.Log == nil {
			return errors.New("the log check takes a table only")
		}
		return f.Log.check()
	case TaskReportSummary:
		if own || f.Input == "" || f.Log != nil {
			return errors.New("the summary takes a text only")
		}
	default:
		return errors.New("unknown task")
	}
	return nil
}

// clamp keeps numbers of a provider that lies or is broken from making the whole answer unreadable.
func (u Usage) clamp() Usage {
	return Usage{min(max(u.Input, 0), maxTokens), min(max(u.Output, 0), maxTokens), min(max(u.Cost, 0), maxCost)}
}

func (u Usage) check() error {
	if u.Input < 0 || u.Output < 0 || u.Cost < 0 || u.Input > maxTokens || u.Output > maxTokens || u.Cost > maxCost {
		return errors.New("usage: outside the limits")
	}
	return nil
}

func (f *Failure) check() error {
	if !fixedWord.MatchString(f.Code) || !plainText(f.Message, maxMessage) {
		return errors.New("failure: invalid")
	}
	return f.Usage.check()
}

// check knows what was asked, because a pack must not answer something else.
func (d *Done) check(req *Request) error {
	if err := d.Usage.check(); err != nil {
		return err
	}
	if req.Type == TypeFill {
		if !isObject(d.Value) || d.Calls != nil || d.Messages != nil {
			return errors.New("not the answer to a fill")
		}
		return nil
	}
	if req.Step == nil || d.Value != nil || len(d.Messages) == 0 || len(d.Messages) > maxHistory || len(d.Calls) > maxCalls {
		return errors.New("not the answer to a step")
	}
	seen := map[string]bool{}
	for i, c := range d.Calls {
		if !callID.MatchString(c.ID) || seen[c.ID] || !isObject(c.Input) {
			return fmt.Errorf("call %d: invalid", i)
		}
		if !slices.ContainsFunc(req.Step.Tools, func(t Tool) bool { return t.Name == c.Name }) {
			return fmt.Errorf("call %d: a tool that wasn't offered", i)
		}
		seen[c.ID] = true
	}
	return checkObjects(d.Messages)
}

func (h *Hello) check() error {
	if !word.MatchString(h.Name) || !plainLine(h.Version, 64) || len(h.Providers) == 0 || len(h.Providers) > maxProvider {
		return errors.New("hello: invalid")
	}
	seen := map[string]bool{}
	for i, p := range h.Providers {
		if seen[p.ID] {
			return fmt.Errorf("provider %d: twice", i)
		}
		seen[p.ID] = true
		if err := p.check(); err != nil {
			return fmt.Errorf("provider %d: %w", i, err)
		}
	}
	return nil
}

func (p *Provider) check() error {
	switch {
	case !word.MatchString(p.ID), !plainLine(p.Name, 100), !plainText(p.Notice, 2000), !optionalText(p.Company, 200), !optionalText(p.Country, 100):
		return errors.New("invalid text")
	case p.KeyURL != "" && !isWebAddress(p.KeyURL):
		return errors.New("invalid address")
	case p.DefaultModel != "" && !modelID.MatchString(p.DefaultModel), p.SmallModel != "" && !modelID.MatchString(p.SmallModel):
		return errors.New("invalid suggestion of a model")
	case len(p.Models) > maxModels, len(p.Formats) > maxChoices, len(p.Regions) > maxChoices:
		return errors.New("too many models, formats or regions")
	}
	for _, m := range p.Models {
		if !modelID.MatchString(m.ID) || !plainLine(m.Name, 100) || !optionalText(m.Notice, 1000) || !isPrice(m.Input) || !isPrice(m.Output) {
			return errors.New("invalid model")
		}
	}
	for _, c := range slices.Concat(p.Formats, p.Regions) {
		if !word.MatchString(c.ID) || !plainLine(c.Name, 200) || !optionalText(c.Notice, 1000) {
			return errors.New("invalid choice")
		}
	}
	return nil
}

func plainLine(s string, limit int) bool { return !strings.Contains(s, "\n") && plainText(s, limit) }

func optionalText(s string, limit int) bool { return s == "" || plainText(s, limit) }

func isPrice(v float64) bool { return v >= 0 && v <= maxPrice }

// isWebAddress is strict, because the panel makes a link of it.
func isWebAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && len(s) <= 500 && u.Scheme == "https" && u.Host != "" && u.User == nil && !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' })
}

func (a *Answer) check(req *Request) error {
	if utf8.RuneCountInString(a.Text) > 0 && a.Type != TypeText && a.Type != TypeNote {
		return errors.New("text in the wrong place")
	}
	if (a.Type == TypeHello) != (a.Hello != nil) || (a.Type == TypeDone) != (a.Done != nil) || (a.Type == TypeFail) != (a.Fail != nil) {
		return errors.New("type and content don't match")
	}
	switch {
	case a.Type == TypeFail:
		return a.Fail.check()
	case a.Type == TypeHello && req.Type == TypeHello:
		return a.Hello.check()
	case a.Type == TypeDone && req.Type != TypeHello:
		return a.Done.check(req)
	case (a.Type == TypeText || a.Type == TypeNote) && req.Type == TypeStep:
		return nil
	}
	return errors.New("unexpected type")
}

// isObject trusts that the value is valid JSON, which decode and encode make sure of.
func isObject(raw json.RawMessage) bool { return raw.Kind() == '{' }

func checkObjects(list []json.RawMessage) error {
	for i, raw := range list {
		if !isObject(raw) {
			return fmt.Errorf("message %d: not an object", i)
		}
	}
	return nil
}
