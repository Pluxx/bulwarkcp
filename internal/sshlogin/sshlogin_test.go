package sshlogin

import (
	"bytes"
	"testing"
)

func TestFrames(t *testing.T) {
	var wire bytes.Buffer
	if err := Write(&wire, KindData, []byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	if err := Write(&wire, KindEnd, nil); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, MaxContent)
	if kind, content, err := Read(&wire, buffer); err != nil || kind != KindData || string(content) != "ls\r" {
		t.Errorf("%c %q %v", kind, content, err)
	}
	if kind, content, err := Read(&wire, buffer); err != nil || kind != KindEnd || len(content) != 0 {
		t.Errorf("%c %q %v", kind, content, err)
	}
	if Write(&wire, KindData, make([]byte, MaxContent+1)) == nil || wire.Len() != 0 {
		t.Error("a frame that is too long was sent")
	}
	for name, raw := range map[string]string{"too long": "d\xff\xff" + string(make([]byte, 1<<16)), "cut off": "d\x00\x05ab", "half a header": "d\x00"} {
		if _, _, err := Read(bytes.NewReader([]byte(raw)), buffer); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
