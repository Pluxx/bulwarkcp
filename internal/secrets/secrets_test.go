package secrets

import (
	"bytes"
	"testing"
)

func TestSealOpen(t *testing.T) {
	b, err := New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed := b.Seal("a:1", []byte("secret"))
	if got, err := b.Open("a:1", sealed); err != nil || string(got) != "secret" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := b.Open("a:2", sealed); err == nil {
		t.Error("opened under another label")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := b.Open("a:1", sealed); err == nil {
		t.Error("opened a changed value")
	}
	if _, err := b.Open("a:1", nil); err == nil {
		t.Error("opened nothing")
	}
}
