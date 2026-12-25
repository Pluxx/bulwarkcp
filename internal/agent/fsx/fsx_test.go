package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTxn(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("chown to root needs root; the VM test covers it")
	}
	dir := t.TempDir()
	_ = os.Chmod(dir, 0o755)
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := WriteFile(a, []byte("old"), 0o640, 0); err != nil {
		t.Fatal(err)
	}
	var tx Txn
	if changed, err := tx.Write(a, []byte("old"), 0o640, 0); err != nil || changed {
		t.Fatalf("unchanged write: %v %v", changed, err)
	}
	_, _ = tx.Write(a, []byte("new"), 0o600, 0)
	_, _ = tx.Write(b, []byte("new"), 0o600, 0)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(a); string(got) != "old" {
		t.Errorf("a = %q", got)
	}
	if _, err := os.Stat(b); err == nil {
		t.Error("b still exists")
	}
	if err := os.Chown(a, 1234, 0); err != nil {
		t.Fatal(err)
	}
	if changed, err := tx.Write(a, []byte("old"), 0o640, 0); err != nil || !changed {
		t.Errorf("a file of somebody else stays: %v %v", changed, err)
	}
	if err := os.Chmod(a, 0o640|os.ModeSetuid); err != nil {
		t.Fatal(err)
	}
	if changed, err := tx.Write(a, []byte("old"), 0o640, 0); err != nil || !changed {
		t.Errorf("a setuid file stays: %v %v", changed, err)
	}
}

func TestWriteFileRefusesSymlinkAndLooseFolder(t *testing.T) {
	dir := t.TempDir()
	_ = os.Chmod(dir, 0o755)
	target := filepath.Join(dir, "target")
	_ = os.WriteFile(target, []byte("keep"), 0o600)
	_ = os.Symlink(target, filepath.Join(dir, "link"))
	if WriteFile(filepath.Join(dir, "link"), []byte("x"), 0o600, 0) == nil {
		t.Error("wrote through a symlink")
	}
	_ = os.Chmod(dir, 0o777)
	if WriteFile(filepath.Join(dir, "file"), []byte("x"), 0o600, 0) == nil {
		t.Error("wrote into a folder others can change")
	}
	if _, err := new(Txn).Remove(target); err == nil {
		t.Error("removed from a folder others can change")
	}
}
