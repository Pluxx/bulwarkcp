package server

import (
	"encoding/json"
	"reflect"
	"testing"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/coding/ask"
)

func TestListOfHelpers(t *testing.T) {
	good := ops.CodingHelper{Name: "review", Tool: "pi", Model: "deepseek/deepseek-flash", When: "Before a \"merge\""}
	text, err := helperList([]ops.CodingHelper{good, {Name: "b", Tool: "codex", When: "x"}})
	var list []ask.Helper
	if err != nil || json.Unmarshal(text, &list) != nil || !reflect.DeepEqual(list, []ask.Helper{ask.Helper(good), {Name: "b", Tool: "codex", When: "x"}}) {
		t.Errorf("%s %v", text, err)
	}
	for name, bad := range map[string][]ops.CodingHelper{
		"twice":           {good, good},
		"shell":           {{Name: "a", Tool: "shell", When: "x"}},
		"unknown":         {{Name: "a", Tool: "../../bin/sh", When: "x"}},
		"without company": {{Name: "a", Tool: "opencode", When: "x"}},
		"wrong model":     {{Name: "a", Tool: "claude-code", Model: "gpt-6", When: "x"}},
	} {
		if text, err := helperList(bad); err == nil {
			t.Errorf("%s was taken: %s", name, text)
		}
	}
}
