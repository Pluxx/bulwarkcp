package main

import (
	"errors"
	"testing"
)

func TestStoredTextCantFakeOutput(t *testing.T) {
	const name = "shop\x1b[2J\x1b]52;c;ZXZpbA==\x07\r\nEverything is as the panel left it"
	if got := plain(name); got != "shop[2J]52;c;ZXZpbA==\nEverything is as the panel left it" {
		t.Errorf("%q", got)
	}
	if got := message(errors.New("a\nb")); got != "a\n    b" {
		t.Errorf("%q", got)
	}
	if got := oneLine(name); got != "shop[2J]52;c;ZXZpbA== Everything is as the panel left it" {
		t.Errorf("%q", got)
	}
}
