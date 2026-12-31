package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/coding"
)

var updateReviewers = flag.Bool("update", false, "rewrite the golden files")

// reviewJobs has one for each tool and, where that differs, each provider.
func reviewJobs() map[string]reviewJob {
	jobs := map[string]reviewJob{}
	for _, r := range coding.Reviewers {
		if len(r.Providers) == 0 {
			jobs[r.Tool] = reviewJob{Tool: r.Tool, Model: r.Models[0]}
		}
		for _, p := range r.Providers {
			jobs[r.Tool+"-"+p] = reviewJob{Tool: r.Tool, Provider: p, Model: "vendor/some-model:free"}
		}
	}
	delete(jobs, "claude-code") // see TestReviewerArgumentsHaveNoSecret
	for name, j := range jobs {
		j.Key, j.Focus, j.Budget, j.Minutes = "sk-secret", "my \"words\"\n[features]", 2, 10
		jobs[name] = j
	}
	return jobs
}

func TestReviewersStartWithNothingElse(t *testing.T) {
	for name, job := range reviewJobs() {
		p, err := job.program()
		if err != nil {
			t.Fatal(name, err)
		}
		task, err := io.ReadAll(p.command.Stdin)
		if err != nil || !strings.Contains(string(task), `my \"words\"\n`) && !strings.Contains(string(task), job.Focus) || !strings.Contains(string(task), "function report") {
			t.Errorf("%s has another task: %s, %v", name, task, err)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s in %s\n", p.command.Bin, p.command.Dir)
		for _, arg := range p.command.Args {
			fmt.Fprintf(&b, "  %s\n", arg)
		}
		for _, file := range slices.Sorted(maps.Keys(p.files)) {
			fmt.Fprintf(&b, "\n--- %s\n%s\n", file, strings.TrimSpace(p.files[file]))
			if strings.HasSuffix(file, ".json") && !json.Valid([]byte(p.files[file])) {
				t.Errorf("%s: %s is no JSON", name, file)
			}
		}
		if text := b.String() + string(task); strings.Contains(text, "sk-secret") {
			t.Errorf("%s has the key outside its environment:\n%s", name, text)
		}
		if strings.Contains(b.String(), "my ") {
			t.Errorf("%s: others can read the task", name)
		}
		fmt.Fprintln(&b, "\n--- environment")
		env := p.command.Env
		if p.server != nil {
			env = append(append(env, "", "--- "+p.server.Bin.String()+" "+strings.Join(p.server.Args, " ")), p.server.Env...)
		}
		if n := strings.Count(strings.Join(env, "\n"), "sk-secret"); n != 1 {
			t.Errorf("%s has the key %d times in its environment", name, n)
		}
		for _, one := range env {
			if strings.HasPrefix(one, "OPENCODE_PASSWORD=") && len(one) > 40 {
				one = "OPENCODE_PASSWORD=(new each time)"
			}
			fmt.Fprintln(&b, one)
		}
		if job.Provider != "" && job.Provider != "openai" { // the others differ in a word
			continue
		}
		golden := filepath.Join("testdata/review", job.Tool+".golden")
		if *updateReviewers {
			if err := os.WriteFile(golden, []byte(b.String()), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if want, err := os.ReadFile(golden); err != nil || string(want) != b.String() {
			t.Errorf("%s differs, %v; run go test ./internal/agent/server -run Reviewers -update and read the diff\n%s", golden, err, b.String())
		}
	}
}

// A tool gives its children everything it has, if nobody tells it otherwise.
func TestReviewKeyStaysWithTheTool(t *testing.T) {
	for name, job := range reviewJobs() {
		p, err := job.program()
		if err != nil {
			t.Fatal(err)
		}
		env := p.command.Env
		if p.server != nil {
			env = p.server.Env
		}
		i := slices.IndexFunc(env, func(one string) bool { return strings.HasSuffix(one, "=sk-secret") })
		key, _, _ := strings.Cut(env[i], "=")
		if job.Tool == "codex" || job.Tool == "mistral-vibe" { // they pass on a short list only
			continue
		}
		if all := strings.Join(slices.Collect(maps.Values(p.files)), "\n"); !strings.Contains(all, `"`+key+`":""`) {
			t.Errorf("%s: the helper gets %s", name, key)
		}
	}
	if _, err := (reviewJob{Tool: "pi", Provider: "evil"}).program(); err == nil {
		t.Error("a provider that nobody knows")
	}
	if _, err := (reviewJob{Tool: "sh"}).program(); err == nil {
		t.Error("a tool that nobody knows")
	}
}

func TestVibeHasAPriceForEveryModel(t *testing.T) {
	r, _ := coding.FindReviewer("mistral-vibe")
	for _, model := range r.Models {
		if _, ok := vibePrices[model]; !ok {
			t.Errorf("%s has no price, so the limit of money is wrong", model)
		}
	}
	p, err := reviewJob{Tool: "mistral-vibe", Model: "new"}.program()
	if err != nil || !strings.Contains(p.files[".vibe/config.toml"], "output_price = 7.5\n") {
		t.Errorf("%v %v", p.files, err)
	}
	if known, unknown := (reviewJob{Tool: "mistral-vibe", Model: r.Models[0]}).cents(0.011), (reviewJob{Tool: "mistral-vibe", Model: "new"}).cents(0.011); known != 2 || unknown != 0 {
		t.Error(known, unknown)
	}
}

// What the programs printed in December 2026.
const (
	codexKey     = `{"type":"turn.failed","error":{"message":"unexpected status 401 Unauthorized: Incorrect API key provided: sk-fake*rong., url: https://api.openai.com/v1/responses"}}`
	codexCredit  = `{"type":"turn.failed","error":{"message":"Quota exceeded. Check your plan and billing details."}}`
	codexRate    = `{"type":"turn.failed","error":{"message":"exceeded retry limit, last status: 429 Too Many Requests. Try again later. If this keeps happening, check your provider's rate limits."}}`
	codexNetwork = `{"type":"error","message":"Reconnecting... waiting for network (Connection failed: error sending request)"}`
	codexModel   = `{"type":"turn.failed","error":{"message":"The model ` + "`x`" + ` does not exist or you do not have access to it."}}`
	openKey      = `{"type":"error","timestamp":1798676610432,"sessionID":"ses_1","error":{"type":"provider.auth","message":"invalid api key","status":401,"response":{"body":"{}"}}}`
	openCredit   = `{"type":"error","error":{"type":"provider.rate","message":"You exceeded your current quota, please check your plan and billing details.","status":429}}`
	openNetwork  = `{"type":"retry","timestamp":1798678364091,"attempt":2,"error":{"type":"provider.transport","message":"Can't reach api.openai.com. Check the network connection. (getaddrinfo EAI_AGAIN api.openai.com)"}}`
	piKey        = `{"type":"message_end","message":{"role":"assistant","content":[],"model":"m","usage":{"cost":{"total":0}},"stopReason":"error","errorMessage":"401: {\"code\":401,\"message\":\"invalid api key\"}"}}`
	piMistral    = `{"type":"message_end","message":{"role":"assistant","content":[],"model":"m","stopReason":"error","errorMessage":"Mistral API error (401): {\"detail\": \"Unauthorized\"}"}}`
	piGoogle     = `{"type":"message_end","message":{"role":"assistant","content":[],"model":"m","stopReason":"error","errorMessage":"{\"error\":{\"code\":429,\"message\":\"You exceeded your current quota\",\"status\":\"RESOURCE_EXHAUSTED\"}}"}}`
	piFive       = `{"type":"message_end","message":{"role":"assistant","content":[],"model":"m","stopReason":"error","errorMessage":"OpenAI API error (500): {\"message\":\"The server had an error\"}"}}`
	piOther      = `{"type":"message_start","message":{"role":"assistant","content":[],"model":"m-astra-healthcare"}}`
	agyKey       = "error: agent executor error\n" + `AGY_ERROR: {"short_error":"agent executor error: generating and executing: Error 400, Message: API key not valid. Please pass a valid API key., Status: INVALID_ARGUMENT","status":"INVALID_ARGUMENT","error_code":400,"code_kind":"http","retryable":false}`
	agyModel     = `error: invalid model selection (--model "nope-7" --effort ""): model nope-7 is not recognized as a known model or custom model in settings`
	agyRateLog   = "I1231 00:47:14.206885     549 machine_generate.go:599] Run: attempt 1 failed (Error 429, Message: Resource has been exhausted (e.g. check quota)., Status: RESOURCE_EXHAUSTED, Details: []), retrying in 4s\n"
	agyDialLog   = `I1231 00:47:14.198870     496 machine_generate.go:599] Run: attempt 1 failed (doRequest: error sending request: Post "https://generativelanguage.googleapis.com/v1beta/models/x:streamGenerateContent?alt=sse": dial tcp 192.0.2.1:443: connect: connection refused), retrying in 4s` + "\n"
	vibeKey      = `{"outcome":"config_error","error":{"message":"Invalid API key (from env var MISTRAL_API_KEY). Please check your API key and try again.","code":"invalid_api_key"},"cost_usd":0.0}`
	vibeMoney    = `{"outcome":"price_limit","error":null,"cost_usd":2.01}`
	vibeNetwork  = `{"outcome":"error","error":{"message":"[Errno -3] Temporary failure in name resolution","code":null},"cost_usd":0.0}`
	vibeRate     = `{"outcome":"error","error":{"message":"API error occurred: Status 429. Body: {}","code":null},"cost_usd":0.0}`
)

func TestEndsOfReviewers(t *testing.T) {
	for _, test := range []struct{ tool, provider, stdout, stderr, log, export, want string }{
		{"codex", "", codexKey, "", "", "", "key was refused"},
		{"codex", "", codexCredit, "", "", "", "no credit left"},
		{"codex", "", codexRate, "", "", "", "no more requests"},
		{"codex", "", codexNetwork, "", "", "", "can't be reached"},
		{"codex", "", codexModel, "", "", "", "doesn't know the model m,"},
		{"codex", "", codexNetwork + "\n" + `{"type":"turn.completed"}`, "", "", "", "without an answer"},
		{"codex", "", `{"type":"item.completed","item":{"type":"agent_message","text":"error: 401 invalid api key"}}`, "", "", "", "without an answer"},
		{"opencode", "openai", openKey, "", "", "", "key was refused"},
		{"opencode", "openai", openCredit, "", "", "", "no credit left"},
		{"opencode", "openai", openNetwork, "", "", "", "can't be reached"},
		{"opencode", "openai", openNetwork + "\n" + `{"type":"step_finish","part":{"cost":0.1}}`, "", "", "", "without an answer"},
		{"opencode", "openai", `{"type":"text","part":{"text":"no credit left"},"error":{"status":402}}`, "", "", "", "without an answer"},
		{"pi", "deepseek", piKey, "", "", "", "key was refused"},
		{"pi", "mistral", piMistral, "", "", "", "key was refused"},
		{"pi", "google", piGoogle, "", "", "", "no more requests"},
		{"pi", "openai", piFive, "", "", "", "the error 500"},
		{"pi", "openai", piOther, "", "", "", "would take another one"},
		{"pi", "openai", `{"type":"message_end","message":{"role":"toolResult","model":"x","stopReason":"error","errorMessage":"401"}}`, "", "", "", "without an answer"},
		{"antigravity", "", "", agyKey, "", "", "key was refused"},
		{"antigravity", "", "", agyModel, "", "", "doesn't know the model m,"},
		{"antigravity", "", "", "error: interrupted", agyRateLog, "", "no more requests"},
		{"antigravity", "", "", "error: interrupted", agyDialLog, "", "can't be reached"},
		{"antigravity", "", `{"event":"result","result":{"status":"ERROR","response":"AGY_ERROR: 401"}}`, "", "", "", "without an answer"},
		{"mistral-vibe", "", "", "", "", vibeKey, "key was refused"},
		{"mistral-vibe", "", "", "", "", vibeMoney, "limit of 2 dollars"},
		{"mistral-vibe", "", "", "", "", vibeNetwork, "can't be reached"},
		{"mistral-vibe", "", "", "", "", vibeRate, "no more requests"},
		{"mistral-vibe", "", "", "", "", "", "without an answer"},
	} {
		job := reviewJob{Tool: test.tool, Provider: test.provider, Model: "m", Budget: 2}
		var o reviewOutcome
		events := job.watch(&o, func() {})
		for rest := range slices.Chunk([]byte(test.stdout+"\n"), 7) {
			if _, err := events.Write(rest); err != nil {
				t.Fatal(err)
			}
		}
		if test.tool == "antigravity" {
			antigravityEnd(test.stderr, test.log, &o)
		}
		if test.tool == "mistral-vibe" {
			folder := t.TempDir()
			if test.export != "" {
				if err := os.WriteFile(filepath.Join(folder, "export.json"), []byte(test.export), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := vibeEnd(folder, &o); err != nil {
				t.Error(err)
			}
		}
		if err := o.problem(job); !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v instead of %q\n%s%s%s%s", test.tool, err, test.want, test.stdout, test.stderr, test.log, test.export)
		}
	}
	for want, o := range map[string]reviewOutcome{"in time": {late: true}, "read as much": {limit: "reading", late: true, text: "interrupted"}, "come to an end": {limit: "turns", status: 500}} {
		if err := o.problem(reviewJob{}); !strings.Contains(err.Error(), want) {
			t.Error(want, err)
		}
	}
}

// Each line is one time that the tool sends the whole conversation, as it says so itself.
func TestRoundsAreCounted(t *testing.T) {
	for tool, c := range map[string]struct{ round, other string }{
		"codex":       {`{"type":"item.completed","item":{"id":"item_7","type":"tool_call","tool":"exec"}}`, `{"type":"item.completed","item":{"type":"mcp_tool_call"}}` + "\n" + `{"type":"turn.completed"}` + "\n" + `{"type":"item.started","item":{"type":"tool_call"}}`},
		"pi":          {`{"type":"message_end","message":{"role":"assistant","model":"m","stopReason":"toolUse"}}`, `{"type":"message_end","message":{"role":"toolResult"}}`},
		"opencode":    {`{"type":"step_finish","part":{"cost":0}}`, `{"type":"text","part":{}}`},
		"antigravity": {`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response"}}`, `{"event":"step_update","step_update":{"state":"DONE","step_type":"tool"}}` + "\n" + `{"event":"step_update","step_update":{"state":"ACTIVE","step_type":"agent_response"}}`},
	} {
		var o reviewOutcome
		stopped := false
		events := reviewJob{Tool: tool, Model: "m"}.watch(&o, func() { stopped = o.rounds > coding.MostRounds(tool) })
		if _, err := io.WriteString(events, strings.Repeat(c.round+"\n"+c.other+"\n", coding.MostRounds(tool))); err != nil || stopped {
			t.Errorf("%s ends too early: %+v", tool, o)
		}
		if _, err := io.WriteString(events, c.round+"\n"); err != nil || !stopped {
			t.Errorf("%s goes on: %+v", tool, o)
		}
	}
}

func TestReviewerCosts(t *testing.T) {
	var o reviewOutcome
	pi := reviewJob{Tool: "pi", Model: "m:high"}.watch(&o, func() {})
	line := `{"type":"message_end","message":{"role":"assistant","model":"m","usage":{"cost":{"total":0.01}},"stopReason":"toolUse"}}` + "\n"
	if _, err := pi.Write([]byte(strings.Repeat(line, 3) + strings.Repeat("x", coding.EventMax+1) + "\n" + line)); err != nil || o.foreign != "" || (reviewJob{Tool: "pi"}).cents(o.dollars) != 4 {
		t.Errorf("%+v, %v", o, err)
	}
	for dollars, want := range map[float64]int{-1: 0, 0: 0, 0.0001: 1, 1e9: 100_000} {
		if got := (reviewJob{Tool: "opencode"}).cents(dollars); got != want {
			t.Error(dollars, got)
		}
	}
}

func TestFindingsAreHandedInOrNot(t *testing.T) {
	file := filepath.Join(t.TempDir(), "answer.json")
	if _, saved, err := readFindings(file); saved || err != nil {
		t.Errorf("nothing was handed in: %v, %v", saved, err)
	}
	for _, bad := range []string{`{}`, `"x"`, `[{"line":"1"}]`, `[` + strings.Repeat(" ", savedMax) + `]`} {
		if saveFindings(file, json.RawMessage(bad)) == nil {
			t.Errorf("%.40s was taken", bad)
		}
	}
	if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
		t.Error("something bad was saved", err)
	}
	for _, text := range []string{`[{"file":"src/a","line":1,"severity":"small","problem":"p"}]`, `[]`} { // the last one counts
		if err := saveFindings(file, json.RawMessage(text)); err != nil {
			t.Fatal(err)
		}
	}
	if found, saved, err := readFindings(file); !saved || err != nil || len(found) != 0 {
		t.Errorf("%v, %v, %v", found, saved, err)
	}
	if err := os.WriteFile(file, bytes.Repeat([]byte(" "), savedMax+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, saved, err := readFindings(file); saved || err == nil {
		t.Error("a file without end was read")
	}
}

func TestReviewSettingsArePrivate(t *testing.T) {
	home := t.TempDir()
	if err := (reviewProgram{files: map[string]string{".a/b/c.toml": "x"}}).writeSettings(home); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(home, ".a/b/c.toml")); err != nil || st.Mode().Perm() != 0o600 {
		t.Error(st, err)
	}
}

// The unit sees the tool of the review and no other, and every limit stays.
func TestReviewUnit(t *testing.T) {
	folder := "/opt/bulwarkcp/coding/codex/0.180.0"
	props, err := reviewProps("shop", "codex", []string{folder, folder + ":/opt/bulwarkcp/coding/codex/current"}, coding.LimitsFor(4096), 10)
	if err != nil {
		t.Skip("no resolver here: ", err)
	}
	all := strings.Join(props, "\n")
	for _, want := range []string{folder + " " + folder + ":/opt/bulwarkcp/coding/codex/current", "TemporaryFileSystem=/:ro", "RestrictNamespaces=yes", "CapabilityBoundingSet=\n", "NoNewPrivileges=yes", "User=" + reviewUser, "SystemCallFilter=@system-service", "IPAddressDeny=", "ProtectProc=invisible"} {
		if !strings.Contains(all, want) {
			t.Errorf("%s is missing in\n%s", want, all)
		}
	}
	if props, err := reviewProps("shop", "opencode", nil, coding.LimitsFor(4096), 10); err != nil || !slices.ContainsFunc(props, func(p string) bool {
		return strings.HasPrefix(p, "IPAddressAllow=") && strings.HasSuffix(p, " 127.0.0.1 127.77.0.1")
	}) {
		t.Error("OpenCode can't reach its own server", err)
	}
	for _, bad := range []string{"claude", "BindPaths", "/srv", "/var/lib", "=/opt/bulwarkcp/coding ", "/home", "127.77"} {
		if strings.Contains(all, bad) {
			t.Errorf("it has %s:\n%s", bad, all)
		}
	}
}

func TestPartsOfAKeyStayOutOfTheLog(t *testing.T) {
	hide := withoutKey("sk-proj-abcdefgh1234")
	for said, want := range map[string]string{
		"key sk-proj-abcdefgh1234 is wrong":                     "key [hidden] is wrong",
		"Incorrect API key provided: sk-proj-********1234. See": "Incorrect API key provided: [hidden]. See",
		"sk-pr*4": "[hidden]", "(****1234)": "([hidden])", "key=sk-pr...1234, bad": "key=[hidden], bad", "sk***1234": "[hidden]", "sk-proj…": "[hidden]", "•••34": "[hidden]",
		"Waiting... done": "Waiting... done", "a **bold** word": "a **bold** word", "src/*.go ./...": "src/*.go ./...",
		"sk-project is a word, 2*3": "sk-project is a word, 2*3",
	} {
		if got := hide(said); got != want {
			t.Errorf("%q became %q", said, got)
		}
	}
	if got := withoutKey("a.b")("a.b a*b"); got != "a.b a*b" {
		t.Error(got)
	}
}

func TestErrorsFromInsideTheUnitHaveNoKey(t *testing.T) {
	hide := withoutKey("sk-proj-abcdefgh1234")
	got := hideIn(proto.Errorf("conflict", "401: sk-proj-abcdefgh1234, ****1234"), hide)
	if e, ok := errors.AsType[*proto.Error](got); !ok || e.Code != "conflict" || e.Message != "401: [hidden], [hidden]" {
		t.Error(got)
	}
	if got := hideIn(context.Canceled, hide); !errors.Is(got, context.Canceled) {
		t.Error(got)
	}
}

func TestPortOfOpenCodeIsTaken(t *testing.T) {
	taken := func(port int) (int, bool) { return 0, port == validate.ReviewPort }
	if err := reviewPortFree("opencode", taken); err == nil || !strings.Contains(err.Error(), "17423") || !strings.Contains(err.Error(), portHolder(0)) {
		t.Error(err)
	}
	if err := reviewPortFree("codex", taken); err != nil {
		t.Error("only OpenCode needs it:", err)
	}
	if err := reviewPortFree("opencode", func(int) (int, bool) { return 0, false }); err != nil {
		t.Error(err)
	}
}

func TestServerBesideTheTool(t *testing.T) {
	gone := func(c exec.Cmd, want string) {
		t.Helper()
		end, err := startBeside(t.Context(), c)
		if want == "" {
			if err != nil {
				t.Fatal(err)
			}
			end()
			return
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v instead of %q", err, want)
		}
	}
	gone(exec.Cmd{Bin: exec.Env, Args: []string{"cat", "/etc/passwd", "-"}}, "") // says a line, then waits for the end of its input
	gone(exec.Cmd{Bin: exec.Env, Args: []string{"cat", "/missing"}}, "ended at once")
}

func TestReviewRefusesBeforeItStarts(t *testing.T) {
	var refused *proto.Error
	for _, in := range []ops.CodingReviewIn{
		{Tool: "sh", Model: "x"}, {Tool: "codex", Provider: "openai", Model: "x"}, {Tool: "pi", Model: "x"}, {Tool: "pi", Provider: "evil", Model: "x"}, {Tool: "codex", Model: "--help"},
	} {
		if _, err := (&Agent{}).CodingReview(t.Context(), in); !errors.As(err, &refused) || refused.Code != "invalid" {
			t.Errorf("%+v: %v", in, err)
		}
	}
}
