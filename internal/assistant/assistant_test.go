package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"bulwarkcp/internal/assistant/claudetest"
)

type recorder struct {
	Turn
	calls []string
	text  string
	spent Usage
}

func newTurn(budget int64) *recorder {
	r := &recorder{}
	r.System = "rules"
	r.Tools = []Tool{{Name: "look", Description: "Look.", Schema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"],"additionalProperties":false}`)}}
	r.Call = func(_ context.Context, name string, input json.RawMessage) Result {
		r.calls = append(r.calls, name+string(input))
		return Result{Text: "seen"}
	}
	r.Text = func(s string) { r.text += s }
	r.Spend = func(_ context.Context, u Usage) error {
		r.spent.Input += u.Input
		r.spent.Output += u.Output
		r.spent.Cost += u.Cost
		if r.spent.Input+r.spent.Output >= budget {
			return &Failure{Code: "budget_used"}
		}
		return nil
	}
	return r
}

func client(s *claudetest.Server) Client {
	return Client{Key: "sk-test", Model: DefaultModel, BaseURL: s.URL}
}

func look(id string) map[string]any {
	return claudetest.ToolUse(id, "look", map[string]any{"id": 7})
}

func TestAnswer(t *testing.T) {
	s := claudetest.New(t,
		claudetest.Reply{Stop: "tool_use", Blocks: []map[string]any{claudetest.Thinking("sig=="), look("a"), look("b")}},
		claudetest.Reply{Stop: "end_turn", Blocks: []map[string]any{claudetest.Text("All <fine>.")}})
	r := newTurn(1 << 30)
	if err := client(s).Answer(t.Context(), &r.Turn, "why?"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(r.calls, " ") != `look{"id":7} look{"id":7}` || r.text != "All <fine>." || r.spent != (Usage{230, 40, 1654}) {
		t.Fatalf("calls %v, text %q, spent %+v", r.calls, r.text, r.spent)
	}
	if err := client(s).Answer(t.Context(), &r.Turn, "and now?"); err != nil {
		t.Fatal(err)
	}
	// Each request must start with exactly the bytes of the one before, or the API refuses the thinking blocks.
	var last []json.RawMessage
	for i, req := range s.Requests() {
		var messages []json.RawMessage
		if err := json.Unmarshal(req["messages"], &messages); err != nil {
			t.Fatal(err)
		}
		for j := range last {
			if !bytes.Equal(last[j], messages[j]) {
				t.Errorf("request %d changed message %d:\n%s\n%s", i, j, last[j], messages[j])
			}
		}
		if i > 0 && len(messages) <= len(last) {
			t.Errorf("request %d has %d messages after %d", i, len(messages), len(last))
		}
		last = messages
	}
	if !strings.Contains(string(s.Requests()[1]["messages"]), `"signature":"sig=="`) {
		t.Error("the thinking block was not sent back")
	}
	first := s.Requests()[0]
	for field, want := range map[string]string{"model": `"claude-opus-5-6"`, "fallbacks": `"default"`, "thinking": `{"display":"updates","type":"adaptive"}`, "output_config": `{"effort":"medium"}`, "stream": "true"} {
		if string(first[field]) != want {
			t.Errorf("%s: %s", field, first[field])
		}
	}
	if _, forced := first["tool_choice"]; forced || !strings.Contains(string(first["tools"]), `"additionalProperties":false`) {
		t.Errorf("tools: %s", first["tools"])
	}
	if h := s.Header(0); h.Get("Anthropic-Beta") != "server-side-fallback-2026-07-01,thinking-display-updates-2026-08-18" || h.Get("Authorization") != "Bearer sk-test" {
		t.Errorf("headers: %v", h)
	}
}

func TestAnswerStops(t *testing.T) {
	again := claudetest.Reply{Stop: "tool_use", Blocks: []map[string]any{look("a")}}
	many := claudetest.Reply{Stop: "tool_use"}
	for range 30 {
		many.Blocks = append(many.Blocks, look("x"))
	}
	for name, c := range map[string]struct {
		replies []claudetest.Reply
		budget  int64
		code    string
		calls   int
		history int
	}{
		"steps":             {[]claudetest.Reply{again}, 1 << 30, "too_many_steps", maxSteps, 1 + 2*maxSteps},
		"calls":             {[]claudetest.Reply{many}, 1 << 30, "too_many_steps", maxCalls, 1 + 2*maxSteps},
		"budget":            {[]claudetest.Reply{again}, 200, "budget_used", 1, 3},
		"no budget":         {[]claudetest.Reply{again}, 0, "budget_used", 0, 1},
		"refusal":           {[]claudetest.Reply{{Stop: "refusal", Blocks: []map[string]any{look("a")}}}, 1 << 30, "refused", 0, 0},
		"later refusal":     {[]claudetest.Reply{again, {Stop: "refusal"}}, 1 << 30, "refused", 1, 0},
		"cut-off call":      {[]claudetest.Reply{{Stop: "max_tokens", Blocks: []map[string]any{claudetest.ToolUse("a", "look", `{"id":`)}}}, 1 << 30, "too_long", 0, 1},
		"schema":            {[]claudetest.Reply{{Stop: "schema_enforcement_failed", Blocks: []map[string]any{look("a")}}}, 1 << 30, "no_result", 0, 1},
		"empty":             {[]claudetest.Reply{{Stop: "end_turn"}}, 1 << 30, "no_result", 0, 1},
		"unknown stop":      {[]claudetest.Reply{{Stop: "pause_turn", Blocks: []map[string]any{look("a")}}}, 1 << 30, "unavailable", 0, 1},
		"bad key":           {[]claudetest.Reply{{Status: 401}}, 1 << 30, "key_refused", 0, 1},
		"no retention":      {[]claudetest.Reply{{Status: 400, Error: "your organization must have data retention enabled"}}, 1 << 30, "retention", 0, 1},
		"other bad request": {[]claudetest.Reply{{Status: 400, Error: "no"}}, 1 << 30, "request_refused", 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newTurn(c.budget)
			err := client(claudetest.New(t, c.replies...)).Answer(t.Context(), &r.Turn, "why?")
			var f *Failure
			if !errors.As(err, &f) || f.Code != c.code || len(r.calls) != c.calls || len(r.History) != c.history {
				t.Errorf("error %v, %d calls, %d messages", err, len(r.calls), len(r.History))
			}
		})
	}
}

func TestFill(t *testing.T) {
	spend := func(context.Context, Usage) error { return nil }
	var out struct{ Value string }
	s := claudetest.New(t, claudetest.Reply{Stop: "end_turn", Blocks: []map[string]any{claudetest.Text(`{"value":"x"}`)}})
	if err := client(s).Fill(t.Context(), "rules", "text", map[string]any{"type": "object"}, spend, &out); err != nil || out.Value != "x" {
		t.Fatalf("%v %+v", err, out)
	}
	if got := string(s.Requests()[0]["output_config"]); !strings.Contains(got, `"json_schema"`) || !strings.Contains(got, `"effort":"low"`) {
		t.Errorf("output_config: %s", got)
	}
	for _, reply := range []claudetest.Reply{
		{Stop: "schema_enforcement_failed", Blocks: []map[string]any{claudetest.Text(`{"value":"cut"}`)}},
		{Stop: "end_turn", Blocks: []map[string]any{claudetest.Text(`{"value":`)}},
	} {
		if err := client(claudetest.New(t, reply)).Fill(t.Context(), "rules", "text", map[string]any{"type": "object"}, spend, &out); !errors.Is(err, ErrNoResult) {
			t.Errorf("%s: %v", reply.Stop, err)
		}
	}
}
