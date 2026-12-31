package validate

import (
	"testing"

	"bulwarkcp/internal/coding"
)

func TestReviewer(t *testing.T) {
	for _, r := range coding.Reviewers {
		tool, ok := coding.Find(r.Tool)
		if !ok || (r.Vendor() == "") != (len(r.Providers) > 0) || r.Vendor() != "" && r.Vendor() != tool.Vendor {
			t.Errorf("%+v is no tool, or nobody knows who gets the code", r)
		}
		for _, model := range r.Models {
			if err := Reviewer(r.Tool, "", model); err != nil {
				t.Errorf("%s: %v", r.Tool, err)
			}
		}
		for _, p := range r.Providers {
			if err := Reviewer(r.Tool, p, "vendor/model:free"); err != nil {
				t.Errorf("%s: %v", r.Tool, err)
			}
		}
	}
	for _, ok := range [][3]string{{"claude-code", "", "claude-opus-5-6"}, {"codex", "", "gpt-9"}} {
		if err := Reviewer(ok[0], ok[1], ok[2]); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range [][3]string{
		{"", "", "x"}, {"shell", "", "x"}, {"claude-code", "", "gpt"}, {"claude-code", "", ""}, {"claude-code", "anthropic", "sonnet"}, {"claude-code", "", "claude-\nx"},
		{"codex", "openai", "gpt-9"}, {"codex", "", ""}, {"codex", "", "-c"}, {"codex", "", "a b"}, {"codex", "", `a"b`}, {"codex", "", "a\nb"},
		{"pi", "", "x"}, {"pi", "OpenAI", "x"}, {"opencode", "https://evil.test", "x"}, {"opencode", "openai", "../x{env:HOME}"},
	} {
		if Reviewer(bad[0], bad[1], bad[2]) == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}
