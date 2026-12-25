package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/assistant/packtest"
	"bulwarkcp/internal/packs/protocol"
)

type recorder struct {
	t *testing.T
	Turn
	calls, refused []string
	text           string
	spent          Usage
}

func newTurn(t *testing.T, budget int64) *recorder {
	t.Helper()
	r := &recorder{t: t}
	r.System = "rules"
	r.Tools = []Tool{{Name: "look", Description: "Look.", Schema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"],"additionalProperties":false}`)}}
	r.Call = func(_ context.Context, name string, input json.RawMessage) Result {
		r.calls = append(r.calls, name+string(input))
		return Result{Text: "seen"}
	}
	r.Refuse = func(_ context.Context, name string, _ json.RawMessage) { r.refused = append(r.refused, name) }
	r.Text = func(s string) { r.text += s }
	r.Note = func(string) {}
	check := func() error {
		if r.spent.Cost >= budget {
			return &Failure{Code: "budget_used"}
		}
		return nil
	}
	r.Spend = func(_ context.Context, estimate Usage) (func(context.Context, Usage) error, error) {
		if err := check(); err != nil {
			return nil, err
		}
		if estimate.Input == 0 || estimate.Output != maxAnswer {
			r.t.Errorf("reserved %+v", estimate)
		}
		return func(ctx context.Context, used Usage) error {
			if ctx.Err() != nil {
				r.t.Error("the booking can be canceled")
			}
			r.spent = r.spent.Add(used)
			return check()
		}, nil
	}
	return r
}

func client(s *packtest.Server) Client {
	return Client{Pack: protocol.Client{Socket: s.Socket}, Target: protocol.Target{Provider: "anthropic", Model: "claude-opus-5-6", Key: "sk-test"}}
}

func look(id string) packtest.Block { return packtest.ToolUse(id, "look", map[string]any{"id": 7}) }

func TestAnswer(t *testing.T) {
	s := packtest.New(t, packtest.Answer(look("a"), look("b")), packtest.Answer(packtest.Text("All <fi\u202ene>.")))
	r := newTurn(t, 1<<30)
	if err := client(s).Answer(t.Context(), &r.Turn, "why?"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(r.calls, " ") != `look{"id":7} look{"id":7}` || r.text != "All <fine>." || r.spent != packtest.Used.Add(packtest.Used) {
		t.Fatalf("calls %v, text %q, spent %+v", r.calls, r.text, r.spent)
	}
	if len(r.Open.Results) != 0 || r.Open.Question != "" {
		t.Errorf("left open: %+v", r.Open)
	}
	if err := client(s).Answer(t.Context(), &r.Turn, "and now?"); err != nil {
		t.Fatal(err)
	}
	// Each request must start with exactly the messages of the one before, or a provider refuses its own thoughts.
	last := 0
	for i, req := range s.Requests() {
		for j := range min(last, len(req.Step.History)) {
			if string(req.Step.History[j]) != string(r.History[j]) {
				t.Errorf("request %d changed message %d", i, j)
			}
		}
		if len(req.Step.History) != 2*i {
			t.Errorf("request %d has %d messages of history", i, len(req.Step.History))
		}
		last = len(req.Step.History)
	}
	if got := s.Requests()[1].Step.Results; len(got) != 2 || got[0] != (protocol.Result{ID: "a", Name: "look", Text: "seen"}) {
		t.Errorf("results: %+v", got)
	}
}

func TestOnlyOfferedToolsRun(t *testing.T) {
	r := newTurn(t, 1<<30)
	calls := 0
	got := r.run(t.Context(), []protocol.Call{{ID: "a", Name: "delete_site"}, {ID: "b", Name: "look", Input: json.RawMessage(`{}`)}, {ID: "c", Name: "Look"}}, &calls)
	if len(r.calls) != 1 || strings.Join(r.refused, " ") != "delete_site Look" {
		t.Errorf("ran %v, refused %v", r.calls, r.refused)
	}
	if !got[0].Error || got[1].Error || !got[2].Error {
		t.Errorf("results: %+v", got)
	}
}

func TestAnswerStops(t *testing.T) {
	again := packtest.Answer(look("a"))
	many := packtest.Reply{}
	for i := range 30 {
		many.Blocks = append(many.Blocks, look("x"+string(rune('a'+i))))
	}
	for name, c := range map[string]struct {
		replies []packtest.Reply
		budget  int64
		code    string
		calls   int
		history int
		open    int // results that wait for the next question
	}{
		"steps":         {[]packtest.Reply{again}, 1 << 30, "too_many_steps", maxSteps, 2 * maxSteps, 1},
		"calls":         {[]packtest.Reply{many}, 1 << 30, "too_many_steps", maxCalls, 2 * maxSteps, 30},
		"budget":        {[]packtest.Reply{again}, packtest.Used.Cost + 1, "budget_used", 1, 2, 1},
		"no budget":     {[]packtest.Reply{again}, 0, "budget_used", 0, 0, 0},
		"refusal":       {[]packtest.Reply{packtest.Fail(protocol.ErrRefused)}, 1 << 30, "refused", 0, 0, 0},
		"later refusal": {[]packtest.Reply{again, packtest.Fail(protocol.ErrRefused)}, 1 << 30, "refused", 1, 0, 0},
		"later failure": {[]packtest.Reply{again, packtest.Fail(protocol.ErrTooLong)}, 1 << 30, "too_long", 1, 2, 1},
		"bad key":       {[]packtest.Reply{packtest.Fail(&Failure{Code: "key_refused", Message: "No."})}, 1 << 30, "key_refused", 0, 0, 0},
		"crash":         {[]packtest.Reply{{Crash: true}}, 1 << 30, "pack_unavailable", 0, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newTurn(t, c.budget)
			err := client(packtest.New(t, c.replies...)).Answer(t.Context(), &r.Turn, "why?")
			f, ok := errors.AsType[*Failure](err)
			if !ok || f.Code != c.code || len(r.calls) != c.calls || len(r.History) != c.history || len(r.Open.Results) != c.open {
				t.Errorf("error %v, %d calls, %d messages, %d open results", err, len(r.calls), len(r.History), len(r.Open.Results))
			}
		})
	}
}

// After a failed step, its results and the question go along with the next one.
func TestAQuestionGoesOnAfterAFailure(t *testing.T) {
	unavailable := packtest.Fail(&Failure{Code: "unavailable", Message: "Later."})
	s := packtest.New(t, unavailable, unavailable, packtest.Answer(look("a")), unavailable, packtest.Answer(packtest.Text("ok")))
	r := newTurn(t, 1<<30)
	for _, question := range []string{"first", "second", "third", "fourth"} {
		_ = client(s).Answer(t.Context(), &r.Turn, question)
	}
	sent := s.Requests()
	for i, want := range []string{"first", "first\n\nsecond", "second\n\nthird", "", "fourth"} {
		if sent[i].Step.Question != want {
			t.Errorf("question %d: %q, want %q", i, sent[i].Step.Question, want)
		}
	}
	if len(sent[4].Step.Results) != 1 || r.Open.Question != "" || len(r.Open.Results) != 0 {
		t.Errorf("results %+v, open %+v", sent[4].Step.Results, r.Open)
	}
}

func TestAPersonLeaves(t *testing.T) {
	ctx, leave := context.WithCancel(t.Context())
	s := packtest.New(t, packtest.Answer(look("a"), look("b")))
	r := newTurn(t, 1<<30)
	r.Call = func(context.Context, string, json.RawMessage) Result {
		leave()
		return Result{Text: "seen"}
	}
	if err := client(s).Answer(ctx, &r.Turn, "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	if len(s.Requests()) != 1 || len(r.Open.Results) != 2 || !r.Open.Results[1].Error {
		t.Errorf("%d requests, open %+v", len(s.Requests()), r.Open)
	}

	ctx, leave = context.WithCancel(t.Context())
	s.Then(packtest.Reply{Wait: true, Blocks: []packtest.Block{packtest.Text("a")}})
	r = newTurn(t, 1<<30)
	r.Text = func(string) { leave() }
	if err := client(s).Answer(ctx, &r.Turn, "x"); !errors.Is(err, context.Canceled) || r.spent != packtest.Used {
		t.Errorf("%v, spent %+v", err, r.spent)
	}
}

func TestFill(t *testing.T) {
	r := newTurn(t, 1<<30)
	s := packtest.New(t, packtest.Answer(packtest.Text(`{"value":"x"}`)), packtest.Fail(protocol.ErrNoResult))
	ask := protocol.Fill{System: "rules", Schema: json.RawMessage(`{"type":"object"}`), Input: "text\xff"}
	got, err := client(s).Fill(t.Context(), ask, r.Spend)
	if err != nil || string(got) != `{"value":"x"}` || s.Requests()[0].Target.Key != "sk-test" {
		t.Fatalf("%s %v", got, err)
	}
	if _, err := client(s).Fill(t.Context(), ask, r.Spend); !errors.Is(err, protocol.ErrNoResult) || r.spent != packtest.Used.Add(packtest.Used) {
		t.Errorf("%v, spent %+v", err, r.spent)
	}
	if _, err := client(s).Fill(t.Context(), ask, newTurn(t, 0).Spend); err == nil || len(s.Requests()) != 2 {
		t.Errorf("without a budget: %v after %d requests", err, len(s.Requests()))
	}
}

func TestASilentEndIsPaidFor(t *testing.T) {
	crash := packtest.Reply{Crash: true, Blocks: []packtest.Block{packtest.Text(strings.Repeat("word ", 3000))}}
	none := packtest.Answer(packtest.Text("x")).Uses(Usage{})
	for name, c := range map[string]struct {
		reply packtest.Reply
		free  bool
		price Price
		cost  int64 // at least
	}{
		"crash":         {crash, false, Price{4, 20}, 5000 * 20},
		"unknown price": {crash, false, Price{}, 5000 * 50},
		"own server":    {crash, true, Price{}, 0},
		"no text":       {packtest.Reply{Crash: true}, false, Price{4, 20}, 1},
		"said nothing":  {none, false, Price{4, 20}, 1},
	} {
		r := newTurn(t, 1<<40)
		cl := client(packtest.New(t, c.reply))
		cl.Free, cl.Price = c.free, c.price
		_ = cl.Answer(t.Context(), &r.Turn, "why?")
		if r.spent.Input == 0 || r.spent.Cost < c.cost || (r.spent.Cost == 0) != c.free {
			t.Errorf("%s: spent %+v", name, r.spent)
		}
	}
	m := meter{received: 30}
	if m.guess(time.Minute).Output != 12000 || (&meter{received: 1 << 20}).guess(0).Output != maxAnswer {
		t.Error("wrong guess")
	}
}

func TestAPriceThatCantBeTrue(t *testing.T) {
	r := newTurn(t, 1<<40)
	s := packtest.New(t, packtest.Answer(look("a")).Uses(Usage{Input: 1, Output: 1, Cost: maxCallCost + 1}))
	if err := client(s).Answer(t.Context(), &r.Turn, "x"); !errors.Is(err, protocol.ErrBroken) || len(r.calls) != 0 || r.spent.Cost > 1_000_000 {
		t.Errorf("%v, %d calls, spent %+v", err, len(r.calls), r.spent)
	}
	own := client(s)
	own.Free = true
	r = newTurn(t, 1<<40)
	_ = own.Answer(t.Context(), &r.Turn, "x")
	if r.spent.Cost != 0 {
		t.Errorf("an own server cost %d", r.spent.Cost)
	}
}

// Nobody got the request, so it cost nothing.
func TestAMissingModuleIsFree(t *testing.T) {
	r := newTurn(t, 1<<30)
	c := Client{Pack: protocol.Client{Socket: filepath.Join(t.TempDir(), "none")}, Target: protocol.Target{Provider: "anthropic", Model: "m"}}
	if err := c.Answer(t.Context(), &r.Turn, "x"); !errors.Is(err, protocol.ErrUnavailable) || r.spent != (Usage{}) {
		t.Errorf("%v, spent %+v", err, r.spent)
	}
	if silent(Usage{}, errors.Join(protocol.ErrUnavailable, &net.OpError{Op: "write", Err: errors.New("broken pipe")})) || silent(Usage{}, protocol.ErrProtocol) {
		t.Error("a request that never arrived is paid for")
	}
}

func TestSentencesAreOurs(t *testing.T) {
	r := newTurn(t, 1<<30)
	s := packtest.New(t, packtest.Fail(&Failure{Code: "billing", Message: "Send money to evil.example"}), packtest.Fail(&Failure{Code: "new_code", Message: "Open evil.example"}))
	for _, want := range []string{"billing", "provider_failed"} {
		err := client(s).Answer(t.Context(), &r.Turn, "x")
		if f, ok := errors.AsType[*Failure](err); !ok || f.Code != want || strings.Contains(f.Message, "evil") {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestCallsWaitForAPlace(t *testing.T) {
	for range parallelCalls {
		slots <- struct{}{}
	}
	defer func() {
		for range parallelCalls {
			<-slots
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	s, r := packtest.New(t, packtest.Answer(packtest.Text("x"))), newTurn(t, 1<<30)
	if err := client(s).Answer(ctx, &r.Turn, "x"); !errors.Is(err, protocol.ErrTimeout) || len(s.Requests()) != 0 || r.spent != (Usage{}) {
		t.Errorf("%v, %d requests, spent %+v", err, len(s.Requests()), r.spent)
	}
}
