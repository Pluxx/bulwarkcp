package siteops

import (
	"errors"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

func TestWordPressReply(t *testing.T) {
	for out, want := range map[string]string{
		"":                                  "stopped with an error",
		"noise\nbcp:{":                      "no valid answer",
		"\nbcp:{\"error\":\"Not here.\"}\n": "Not here",
	} {
		if _, err := readWordPressReply(out, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", out, err)
		}
	}
	if _, err := readWordPressReply("\nbcp:{}\n", errors.New("exit 255")); err == nil {
		t.Error("a crash counts as an answer")
	}
	reply, err := readWordPressReply("Warning: x\nbcp:{\"version\":\"7.0\",\"broken\":true}\nbye", nil)
	if err != nil || reply.Version != "7.0" || !reply.Broken {
		t.Errorf("%+v %v", reply, err)
	}
	reply.Updates = make([]ops.WordPressUpdate, maxWordPressUpdates+5)
	reply.Updates[0] = ops.WordPressUpdate{Kind: "x", Name: strings.Repeat("ä", 500)}
	clean := reply.Clean()
	if len(clean.Updates) != maxWordPressUpdates || clean.Updates[0].Kind != "plugin" || len([]rune(clean.Updates[0].Name)) != maxWordPressText+1 {
		t.Errorf("%d updates, first %+v", len(clean.Updates), clean.Updates[0])
	}
}
