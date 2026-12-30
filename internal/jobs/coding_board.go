package jobs

import (
	"context"
	"fmt"
	"strings"

	"bulwarkcp/internal/store/db"
)

const (
	CardTodo    = "todo"
	CardStarted = "started"
	CardDone    = "done"
)

// SourceLabel is that of the key. It names the server and the project, so a key never works for another one.
func SourceLabel(s db.CodingSource) string {
	return fmt.Sprintf("coding_sources:%d:%s:%s:key", s.WorkspaceID, s.Host, s.Project)
}

// FolderHeld reports whether a started card works in this folder, or in one above or below it.
func FolderHeld(ctx context.Context, q *db.Queries, workspace int64, folder string) (bool, error) {
	held, err := q.HeldFolders(ctx, workspace)
	for _, one := range held {
		if FoldersOverlap(one.Folder, folder) {
			return true, err
		}
	}
	return false, err
}

// FoldersOverlap: "." is the folder of all projects.
func FoldersOverlap(a, b string) bool {
	return a == b || a == "." || b == "." || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// keepBoards: backups don't have them. The keys are sealed anew.
func (m *Move) keepBoards(ctx context.Context) error {
	cards, err := m.Here.ListAllCards(ctx)
	if err != nil {
		return err
	}
	for _, c := range cards {
		if err := m.q.KeepCard(ctx, db.KeepCardParams(c)); err != nil {
			return err
		}
	}
	sources, err := m.Here.ListAllSources(ctx)
	if err != nil {
		return err
	}
	for _, s := range sources {
		sealed := []byte{}
		if len(s.KeyEnc) > 0 {
			key, err := m.Here.Box.Open(SourceLabel(s), s.KeyEnc)
			if err != nil {
				return err
			}
			sealed = m.From.Box.Seal(SourceLabel(s), key)
		}
		if err := m.q.KeepSource(ctx, db.KeepSourceParams{ID: s.ID, WorkspaceID: s.WorkspaceID, Kind: s.Kind, Host: s.Host, Project: s.Project, Folder: s.Folder, KeyEnc: sealed}); err != nil {
			return err
		}
	}
	return nil
}
