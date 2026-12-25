package proto

import (
	"bytes"
	"errors"
	"testing"
)

func TestRoundTripAndLimits(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, Request{Version: "1.0", Op: "system.info", Input: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	var got Request
	if err := Read(&buf, &got); err != nil || got.Op != "system.info" {
		t.Fatalf("got %+v, %v", got, err)
	}
	for name, raw := range map[string][]byte{"empty": {0, 0, 0, 0}, "huge": {0xff, 0xff, 0xff, 0xff}} {
		if err := Read(bytes.NewReader(raw), &got); !errors.Is(err, ErrFrameSize) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, body := range []string{`{"x":1}`, `{} {}`, `{`} {
		if Decode([]byte(body), &got) == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add([]byte{0, 0, 0, 2, '{', '}'})
	f.Fuzz(func(_ *testing.T, data []byte) {
		var r Request
		_ = Read(bytes.NewReader(data), &r)
	})
}
