package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/lazyre"
)

// reviewOutcome is what a tool says about its run. The text is that of the program or the provider, never of the model.
type reviewOutcome struct {
	status  int
	text    string
	limit   string // "money", "turns" or "reading"
	dollars float64
	rounds  int    // how often the tool asked the model, see mostRounds
	foreign string // a model that the tool took instead of the one it was told
	late    bool
}

func (o *reviewOutcome) failed(status int, text string) {
	if text == "" && status == 0 {
		return
	}
	if o.status, o.text = status, text; status == 0 {
		o.status = statusIn(text)
	}
}

var statusText = lazyre.New(`(?i)(?:^|\b(?:status|error|code)[ :("]+)([45]\d\d)\b`)

func statusIn(text string) int {
	found := statusText.FindStringSubmatch(text)
	if found == nil {
		return 0
	}
	n, _ := strconv.Atoi(found[1])
	return n
}

// Providers use their own numbers and words for the same: Google says 400 to a wrong key, OpenAI 429 to an empty account.
var (
	noCredit   = lazyre.New(`(?i)credit balance|insufficient[ _](balance|funds|credits?|quota)|exceeded your current quota|quota exceeded|(more|out of|not enough) credits`)
	noModel    = lazyre.New(`(?i)model_not_found|invalid_model|(invalid|unknown) model|not a valid model|model\b.{0,160}(not (found|exist|supported)|does not exist|unavailable)|model unavailable`)
	keyRefused = lazyre.New(`(?i)api[ _]key[ _](not valid|invalid)|(invalid|incorrect) api key`)
	noNetwork  = lazyre.New(`(?i)connect|can.t reach|EAI_AGAIN|ENOTFOUND|getaddrinfo|name resolution|no such host|dial tcp|error sending request|network|certificate`)
)

// problem turns the end of any tool that handed in nothing into words with a next step.
func (o reviewOutcome) problem(job reviewJob) error {
	google := job.Tool == "antigravity" || job.Provider == "google" // its words for "too fast" are those of others for "no credit"
	switch {
	case o.foreign != "":
		return proto.Errorf("failed", "The tool doesn't know the model %s and would take another one. Write its full name in the workspace settings.", job.Model)
	case o.limit == "money":
		return proto.Errorf("failed", "The check reached its limit of %d dollars.", job.Budget)
	case o.limit == "reading":
		return proto.Errorf("failed", "The reviewer read as much as it may and still didn't hand in anything. Check smaller changes.")
	case o.limit == "turns":
		return proto.Errorf("failed", "The reviewer didn't come to an end. Check smaller changes.")
	case o.status == 402 || noCredit.MatchString(o.text) && !google:
		return proto.Errorf("failed", "The account of the API key has no credit left.")
	case keyRefused.MatchString(o.text):
		return errKeyRefused
	case o.status == 404 || noModel.MatchString(o.text):
		return proto.Errorf("failed", "The provider doesn't know the model %s, or the key may not use it. Change it in the workspace settings.", job.Model)
	case o.status == 401 || o.status == 403:
		return errKeyRefused
	case o.status == 429 || o.status == 529:
		return proto.Errorf("failed", "The provider takes no more requests for now. Try again later.")
	case o.status != 0:
		return proto.Errorf("failed", "The provider answered with the error %d.", o.status)
	case noNetwork.MatchString(o.text):
		return proto.Errorf("failed", "The provider can't be reached. Try again later.")
	case o.late:
		return proto.Errorf("failed", "The reviewer didn't finish in time. Allow it more minutes, or check smaller changes.")
	}
	return proto.Errorf("failed", "The reviewer ended without an answer. The log of the job says more.")
}

var errKeyRefused = proto.Errorf("failed", "The API key was refused. Enter a new one in the workspace settings.")

// reviewEvents takes the lines that a tool prints while it works. The words of the model are in events that nobody reads here.
type reviewEvents struct {
	read    func(line []byte, o *reviewOutcome)
	outcome *reviewOutcome
	part    []byte
	skip    bool
	changed func() // after each line
}

const eventMax = 4 << 20 // Pi repeats the whole conversation in some

func (e *reviewEvents) Write(p []byte) (int, error) {
	for rest := p; len(rest) > 0; {
		line, after, whole := bytes.Cut(rest, []byte("\n"))
		if rest = after; len(e.part)+len(line) > eventMax {
			e.part, e.skip = nil, true
		}
		if !e.skip {
			e.part = append(e.part, line...)
		}
		if whole {
			e.end()
		}
	}
	return len(p), nil
}

func (e *reviewEvents) end() {
	if len(e.part) > 0 && !e.skip {
		e.read(e.part, e.outcome)
		e.changed()
	}
	e.part, e.skip = e.part[:0], false
}

func noEvents([]byte, *reviewOutcome) {}

// mostRounds bounds how often the whole conversation is sent again. Codex names only its calls: each round but the last has one or more.
func mostRounds(tool string) int {
	if tool == "codex" {
		return 2 * reviewTurns
	}
	return reviewTurns
}

func codexEvent(line []byte, o *reviewOutcome) {
	var e struct {
		Type    string
		Message string
		Error   struct{ Message string }
		Item    struct{ Type string }
	}
	if json.Unmarshal(line, &e) != nil {
		return
	}
	switch e.Type {
	case "error":
		o.failed(0, e.Message)
	case "turn.failed":
		o.failed(0, e.Error.Message)
	case "item.completed":
		if !slices.Contains([]string{"agent_message", "reasoning", "error", "mcp_tool_call"}, e.Item.Type) { // the last is inside of a "tool_call", and Meter counts it
			o.rounds++
		}
	case "turn.completed": // what went wrong before was tried again
		*o = reviewOutcome{rounds: o.rounds}
	}
}

func opencodeEvent(line []byte, o *reviewOutcome) {
	var e struct {
		Type  string
		Error struct {
			Type, Message string
			Status        int
		}
		Part struct{ Cost float64 }
	}
	if json.Unmarshal(line, &e) != nil {
		return
	}
	switch e.Type {
	case "error", "retry":
		o.failed(e.Error.Status, e.Error.Message)
	case "step_finish":
		*o = reviewOutcome{dollars: o.dollars + e.Part.Cost, rounds: o.rounds + 1}
	}
}

func piEvent(model string) func([]byte, *reviewOutcome) {
	return func(line []byte, o *reviewOutcome) {
		var e struct {
			Type    string
			Message struct {
				Role, Model, StopReason, ErrorMessage string
				Usage                                 struct{ Cost struct{ Total float64 } }
			}
		}
		if json.Unmarshal(line, &e) != nil || e.Message.Role != "assistant" {
			return
		}
		if e.Message.Model != "" && e.Message.Model != model && !strings.HasPrefix(model, e.Message.Model+":") { // it adds how much to think
			o.foreign = e.Message.Model
		}
		if e.Type != "message_end" {
			return
		}
		*o = reviewOutcome{dollars: o.dollars + e.Message.Usage.Cost.Total, foreign: o.foreign, rounds: o.rounds + 1}
		if e.Message.StopReason == "error" {
			o.failed(0, e.Message.ErrorMessage)
		}
	}
}

func antigravityEvent(line []byte, o *reviewOutcome) {
	var e struct {
		Event string
		Step  struct {
			State string
			Type  string `json:"step_type"`
		} `json:"step_update"`
	}
	if json.Unmarshal(line, &e) == nil && e.Event == "step_update" && e.Step.Type == "agent_response" && e.Step.State == "DONE" {
		o.rounds++
	}
}

// waits is what Antigravity writes into its log before it tries again. It does so for a long time and shows nothing.
var waits = lazyre.New(`(?m)^I.* machine_generate\.go:\d+\] Run: attempt \d+ failed \((.*)\), retrying in .*$`)

// antigravityEnd reads what the program says last about an error.
func antigravityEnd(stderr, log string, o *reviewOutcome) {
	for line := range strings.Lines(stderr) {
		if _, unknown, ok := strings.Cut(line, "error: invalid model selection"); ok {
			o.failed(404, "invalid model selection"+strings.TrimSpace(unknown))
		}
		text, ok := strings.CutPrefix(line, "AGY_ERROR: ")
		var e struct {
			Text   string `json:"short_error"`
			Status int    `json:"error_code"`
			Kind   string `json:"code_kind"`
		}
		if ok && json.Unmarshal([]byte(text), &e) == nil {
			if e.Kind != "http" {
				e.Status = 0
			}
			o.failed(e.Status, e.Text)
		}
	}
	if all := waits.FindAllStringSubmatch(log, -1); o.text == "" && len(all) > 0 {
		o.failed(0, all[len(all)-1][1])
	}
}

// vibeCodes are the names that Vibe has for the answers of its provider.
var vibeCodes = map[string]int{"rate_limit": 429, "invalid_model": 404, "invalid_api_key": 401, "usage_limit": 402}

// vibeEnd reads the report in the folder of its option "--output-dir".
func vibeEnd(folder string, o *reviewOutcome) error {
	text, err := readUpTo(filepath.Join(folder, "export.json"), eventMax)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var e struct {
		Outcome string
		Error   struct{ Message, Code string }
		Cost    float64 `json:"cost_usd"`
	}
	if err := json.Unmarshal(text, &e); err != nil {
		return err
	}
	o.dollars = e.Cost
	o.limit = map[string]string{"price_limit": "money", "turn_limit": "turns"}[e.Outcome]
	o.failed(vibeCodes[e.Error.Code], e.Error.Message)
	return nil
}
