package siteops

import (
	"errors"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestWordPressExtensionsReply(t *testing.T) {
	for out, want := range map[string]string{
		"":                                    "stopped with an error",
		"\nbcp:{":                             "no valid answer",
		"\nbcp:{}\n":                          "no valid answer",
		"\nbcp:{\"error\":\"In\\nuse.\"}\n":   "In?use",
		"\nbcp:{\"done\":true}\nbcp:[]\nmore": "no valid answer",
	} {
		if _, err := readExtensionsReply(out, true, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", out, err)
		}
	}
	if _, err := readExtensionsReply("\nbcp:{\"done\":true}\n", true, errors.New("exit 255")); err == nil {
		t.Error("a crash counts as done")
	}
	if _, err := readExtensionsReply("noise\nbcp:{\"done\":true}\n", true, nil); err != nil {
		t.Error(err)
	}
	reply, err := readExtensionsReply("\nbcp:{\"version\":\"7.2\"}", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	reply.Extensions = append(make([]ops.WordPressExtension, 0, 3), ops.WordPressExtension{Kind: "x", Slug: "a", Name: strings.Repeat("ä", 500)},
		ops.WordPressExtension{Kind: "plugin", Slug: "a"}, ops.WordPressExtension{Kind: "theme", Slug: "a"}, ops.WordPressExtension{})
	clean := reply.Clean()
	if len(clean.Extensions) != 2 || clean.Extensions[0].Kind != "plugin" || len([]rune(clean.Extensions[0].Name)) != maxWordPressText+1 {
		t.Errorf("%+v", clean)
	}
}
