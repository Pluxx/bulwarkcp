package fsx

import (
	"errors"
	"os"
	"testing"
)

func TestWriteAtTakesPiecesInOrder(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := dir + "/f"
	if err := WriteAt(name, []byte("x"), 3); !errors.Is(err, ErrOffset) {
		t.Error("a piece without a beginning:", err)
	}
	if err := errors.Join(WriteAt(name, []byte("old text"), 0), WriteAt(name, []byte("abc"), 0), WriteAt(name, []byte("de"), 3)); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int64{2, 9} {
		if err := WriteAt(name, []byte("x"), offset); !errors.Is(err, ErrOffset) {
			t.Error(offset, err)
		}
	}
	if data, err := os.ReadFile(name); err != nil || string(data) != "abcde" {
		t.Errorf("%q, %v", data, err)
	}
	if err := os.Symlink(name, dir+"/link"); err != nil {
		t.Fatal(err)
	}
	if err := WriteAt(dir+"/link", []byte("x"), 0); err == nil {
		t.Error("wrote through a link")
	}
}
