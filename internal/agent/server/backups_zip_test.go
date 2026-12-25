package server

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

const oneZip = "demo-20261225T100000Z.zip"

func TestZipOpsRefuseOtherSites(t *testing.T) {
	a := &Agent{}
	const foreign = "other-20261225T100000Z.zip"
	_, store := a.BackupZipStore(t.Context(), ops.BackupZipStoreIn{Site: "demo", Repository: "local:x", Name: foreign})
	_, remove := a.BackupZipDelete(t.Context(), ops.BackupZipDeleteIn{Site: "demo", Repository: "local:x", Names: []string{oneZip, foreign}})
	_, restore := a.BackupZipRestore(t.Context(), ops.BackupZipRestoreIn{Site: "demo", Repository: "local:x", Name: foreign})
	_, read := a.BackupZipRead(t.Context(), ops.BackupZipReadIn{Site: "demo", Repository: "local:x", Name: foreign, Length: 1})
	for name, err := range map[string]error{"store": store, "delete": remove, "restore": restore, "read": read} {
		if ops.ErrorCode(err) != "invalid" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestKeptZips(t *testing.T) {
	outbox, folder := t.TempDir(), filepath.Join(t.TempDir(), "zip", "demo")
	file := filepath.Join(outbox, oneZip)
	if err := os.WriteFile(file, []byte("zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	if files, err := keptZips(folder, "demo"); err != nil || files == nil || len(files) != 0 {
		t.Error("a folder that was never used:", files, err)
	}
	if err := keepZip(file, folder); err != nil {
		t.Fatal(err)
	}
	if err := keepZip(file, folder); err == nil {
		t.Error("a stored file was replaced")
	}
	for _, name := range []string{"notes.txt", oneZip + ".part", "other-20261225T100000Z.zip"} {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/shadow", filepath.Join(folder, "demo-20261225T110000Z.zip")); err != nil {
		t.Fatal(err)
	}
	if files, err := keptZips(folder, "demo"); err != nil || len(files) != 1 || files[0] != (ops.StoredFile{Name: oneZip, Size: 3}) {
		t.Error(files, err)
	}
	if err := copyZip(file, filepath.Join(folder, "copy.zip")); err != nil && ops.ErrorCode(err) != "failed" { // failed: this machine has no room
		t.Error(err)
	}
	if err := copyZip(file, filepath.Join(folder, oneZip)); !errors.Is(err, fs.ErrExist) {
		t.Error("a copy replaced a stored file:", err)
	}
}

func TestChangedZipUnpacksNothing(t *testing.T) {
	file := filepath.Join(t.TempDir(), oneZip)
	if err := os.WriteFile(file, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("saved"))
	same := sha256.Sum256([]byte("changed"))
	for name, j := range map[string]zipJob{
		"other content": {File: file, SHA256: hex.EncodeToString(sum[:]), Size: 7},
		"longer":        {File: file, SHA256: hex.EncodeToString(same[:]), Size: 6},
		"shorter":       {File: file, SHA256: hex.EncodeToString(same[:]), Size: 8},
		"no sum":        {File: file, Size: 7},
	} {
		if err := j.unpack(t.Context()); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
