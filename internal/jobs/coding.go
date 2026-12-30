package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/store/db"
)

const (
	codingFeature = "coding"
	workspaceKind = "coding.workspace"

	WorkspaceReady    = "ready"
	WorkspaceFailed   = "failed"
	WorkspaceDeleting = "deleting"
)

type CodingToolArgs struct {
	Tool   string `json:"tool"`
	Remove bool   `json:"remove,omitempty"`
}

func CodingToolSpec(tool coding.Tool, remove bool) Spec {
	title := "Install " + tool.Name
	if remove {
		title = "Remove " + tool.Name
	}
	return Spec{Kind: "coding.tool", Title: title, Lock: SystemLock, Args: CodingToolArgs{Tool: tool.ID, Remove: remove}}
}

type WorkspaceArgs struct {
	ID     int64 `json:"id"`
	Delete bool  `json:"delete,omitempty"`
}

func WorkspaceSpec(w db.CodingWorkspace, remove bool) Spec {
	title := "Create workspace " + w.Name
	if remove {
		title = "Delete workspace " + w.Name + " and its files"
	}
	return Spec{Kind: workspaceKind, Title: title, Lock: "coding", Args: WorkspaceArgs{ID: w.ID, Delete: remove}}
}

func changeCodingTool(ctx context.Context, r *Run, a CodingToolArgs) error {
	defer func() { _ = PublishCoding(context.WithoutCancel(ctx), r.Deps) }()
	if !a.Remove {
		_, err := r.Agent.CodingToolInstall(ctx, ops.CodingToolInstallIn{Tool: a.Tool})
		return err
	}
	consoles, err := r.Store.ListConsoles(ctx)
	if err != nil {
		return err
	}
	for _, c := range consoles {
		if c.Tool != a.Tool {
			continue
		}
		if _, err := r.Agent.CodingConsoleStop(ctx, ops.CodingConsoleStopIn{ID: c.ID}); err != nil {
			return err
		}
	}
	_, err = r.Agent.CodingToolRemove(ctx, ops.CodingToolRemoveIn{Tool: a.Tool})
	return err
}

func changeWorkspace(ctx context.Context, r *Run, a WorkspaceArgs) error {
	defer func() { _ = PublishCoding(context.WithoutCancel(ctx), r.Deps) }()
	w, err := r.Store.GetWorkspace(ctx, a.ID)
	if a.Delete && errors.Is(err, sql.ErrNoRows) { // somebody asked twice
		return nil
	}
	if err != nil {
		return fmt.Errorf("find the workspace: %w", err)
	}
	if a.Delete {
		_, err = r.Agent.CodingWorkspaceDelete(ctx, ops.CodingWorkspaceDeleteIn{Name: w.Name})
	} else {
		_, err = r.Agent.CodingWorkspaceCreate(ctx, ops.CodingWorkspaceCreateIn{Name: w.Name})
	}
	clean := context.WithoutCancel(ctx)
	if err != nil {
		_, stored := r.Store.SetWorkspaceState(clean, db.SetWorkspaceStateParams{State: WorkspaceFailed, LastError: err.Error(), ID: w.ID})
		return errors.Join(err, stored)
	}
	if a.Delete {
		return r.Store.DeleteWorkspace(clean, w.ID)
	}
	_, err = r.Store.SetWorkspaceState(clean, db.SetWorkspaceStateParams{State: WorkspaceReady, ID: w.ID})
	return err
}

type RepositoryArgs struct {
	Workspace int64  `json:"workspace"`
	Address   string `json:"address"`
	Folder    string `json:"folder"`
	Key       string `json:"key,omitempty"`
}

func RepositorySpec(w db.CodingWorkspace, a RepositoryArgs) Spec {
	return Spec{Kind: "coding.clone", Title: "Clone a repository into " + w.Name, Lock: fmt.Sprintf("workspace:%d", w.ID), Args: a}
}

func cloneRepository(ctx context.Context, r *Run, a RepositoryArgs) error {
	w, err := r.Store.GetWorkspace(ctx, a.Workspace)
	if err != nil {
		return fmt.Errorf("find the workspace: %w", err)
	}
	_, err = r.Agent.CodingGitClone(ctx, ops.CodingGitCloneIn{Workspace: w.Name, Folder: a.Folder, Address: a.Address, Key: a.Key})
	return err
}

// failWorkspace is for one whose job the end of the worker cut off. It can be deleted, also when half of it is gone.
func failWorkspace(ctx context.Context, d *Deps, job db.Job) error {
	var a WorkspaceArgs
	if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &a); err != nil {
		return err
	}
	_, err := d.Store.SetWorkspaceState(ctx, db.SetWorkspaceStateParams{State: WorkspaceFailed, LastError: interruptedText, ID: a.ID})
	return err
}

// PublishCoding tells open pages to look again.
func PublishCoding(ctx context.Context, d *Deps) error {
	return events.Publish(ctx, d.Store, events.Event{Type: "coding", AdminOnly: true})
}

func init() {
	Handle("coding.tool", changeCodingTool)
	Handle(workspaceKind, changeWorkspace)
	Handle("coding.clone", cloneRepository)
}
