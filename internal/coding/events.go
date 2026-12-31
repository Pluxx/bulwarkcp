package coding

import (
	"bytes"
	"encoding/json"
	"slices"
)

// Events takes the lines that a tool prints while it works, and passes on each whole one.
type Events struct {
	Each func(line []byte)
	part []byte
	skip bool
}

// EventMax is where a line is dropped. Pi repeats the whole conversation in some.
const EventMax = 4 << 20

func (e *Events) Write(p []byte) (int, error) {
	for rest := p; len(rest) > 0; {
		line, after, whole := bytes.Cut(rest, []byte("\n"))
		if rest = after; len(e.part)+len(line) > EventMax {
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

func (e *Events) end() {
	if len(e.part) > 0 && !e.skip {
		e.Each(e.part)
	}
	e.part, e.skip = e.part[:0], false
}

// MaxRounds is how often a tool may ask its model for one answer: each time the whole conversation is sent again.
const MaxRounds = 80

// MostRounds is MaxRounds in the measure of Round. Codex names only its calls: each round but the last has one or more.
func MostRounds(tool string) int {
	if tool == "codex" {
		return 2 * MaxRounds
	}
	return MaxRounds
}

// Round says whether a line of the output stands for one more question to the model.
func Round(tool string, line []byte) bool {
	var e struct {
		Type    string
		Item    struct{ Type string }
		Message struct{ Role string }
		Event   string
		Step    struct {
			State string
			Type  string `json:"step_type"`
		} `json:"step_update"`
	}
	_ = json.Unmarshal(line, &e) // "message" can also be a text, and what fits is there nevertheless
	switch tool {
	case "codex": // the last is inside of a "tool_call", and reviewtools.Meter counts it
		return e.Type == "item.completed" && !slices.Contains([]string{"agent_message", "reasoning", "error", "mcp_tool_call"}, e.Item.Type)
	case "opencode":
		return e.Type == "step_finish"
	case "pi":
		return e.Type == "message_end" && e.Message.Role == "assistant"
	case "antigravity":
		return e.Event == "step_update" && e.Step.Type == "agent_response" && e.Step.State == "DONE"
	}
	return false
}
