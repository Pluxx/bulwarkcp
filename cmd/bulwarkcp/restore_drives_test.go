package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// A backup of the panel must hold no byte of a drive, also not in free pages or a log next to the file.
func TestBackupCopyHasNoAccounts(t *testing.T) {
	folder := t.TempDir()
	st, err := store.Open(filepath.Join(folder, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	sealed, named := bytes.Repeat([]byte("sealed-token-"), 1000), "diary-of-somebody"
	for _, step := range []func() error{
		func() error {
			_, err := st.DB.ExecContext(t.Context(), "INSERT INTO users (id, email, name, role, password_hash, created_at) VALUES (1, 'a@example.com', 'a', 'owner', 'x', 1)")
			return err
		},
		func() error {
			_, err := st.CreateDrive(t.Context(), db.CreateDriveParams{UserID: 1, Name: "Mine", Kind: "gdrive", AccountEnc: sealed, CreatedAt: 1, UsedAt: 1})
			return err
		},
		func() error {
			w, err := st.CreateWorkspace(t.Context(), db.CreateWorkspaceParams{Name: "demo", CreatedAt: 1})
			if err != nil {
				return err
			}
			return errors.Join(st.SetReviewer(t.Context(), db.SetReviewerParams{WorkspaceID: w.ID, KeyEnc: sealed}), st.SaveReview(t.Context(), db.SaveReviewParams{WorkspaceID: w.ID, Findings: named}),
				second(st.CreateCard(t.Context(), db.CreateCardParams{WorkspaceID: w.ID, Title: "x", Text: named})), second(st.CreateSource(t.Context(), db.CreateSourceParams{WorkspaceID: w.ID, KeyEnc: sealed})))
		},
		func() error {
			id, err := st.CreateJob(t.Context(), db.CreateJobParams{Kind: "drive.copy", Title: "Copy", ArgsEnc: []byte(named), CreatedAt: 1})
			if err != nil {
				return err
			}
			return st.AddJobLog(t.Context(), db.AddJobLogParams{JobID: id, Line: named})
		},
		func() error {
			return st.AddEvent(t.Context(), db.AddEventParams{Type: "job.log", Data: named, At: 1})
		},
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "copy.db")
	if err := copyForBackup(t.Context(), st, out); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(out), "*"))
	if err != nil || len(files) != 1 || files[0] != out {
		t.Fatal("more than the copy is there", files, err)
	}
	content, err := os.ReadFile(out)
	if err != nil || bytes.Contains(content, []byte("sealed-token-")) || bytes.Contains(content, []byte(named)) {
		t.Fatal("the copy holds what belongs to a drive, reviewer or board", err)
	}
	if left, err := st.CountDrives(t.Context(), 1); err != nil || left != 1 {
		t.Error("the panel itself lost its drive", left, err)
	}
}

func second[T any](_ T, err error) error { return err }
