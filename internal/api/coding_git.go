package api

import (
	"context"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// repository checks the folder of a request and finds its workspace.
func (s *Server) repository(ctx context.Context, id int64, folder string) (db.CodingWorkspace, error) {
	if err := validate.RelPath(folder); err != nil {
		return db.CodingWorkspace{}, badInput("folder", "Use a folder inside the workspace, such as shop or clients/shop.")
	}
	w, err := s.readyWorkspace(ctx, id)
	note(ctx, "folder", folder)
	return w, err
}

// wholeCtx is for what must not stop halfway when the page is closed. The operation has its own time limit.
func wholeCtx(ctx context.Context) context.Context { return agentCtx(context.WithoutCancel(ctx)) }

func (s *Server) ListRepositories(ctx context.Context, in apigen.ListRepositoriesRequestObject) (apigen.ListRepositoriesResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.CodingGitList(agentCtx(ctx), ops.CodingGitListIn{Workspace: w.Name})
	if err != nil {
		return nil, err
	}
	return apigen.ListRepositories200JSONResponse(out.Folders), nil
}

func (s *Server) CloneRepository(ctx context.Context, in apigen.CloneRepositoryRequestObject) (apigen.CloneRepositoryResponseObject, error) {
	b := in.Body
	if err := validate.GitURL(b.Address); err != nil {
		return nil, badInput("address", "%s", sentence(err))
	}
	if validate.OptionalProjectKey(b.Key) != nil {
		return nil, badInput("key", "There is no such key.")
	}
	if b.Folder == "." {
		return nil, badInput("folder", "Use a folder inside the workspace, such as shop or clients/shop.")
	}
	w, err := s.repository(ctx, in.ID, b.Folder)
	if err != nil {
		return nil, err
	}
	ref, err := s.enqueue(ctx, jobs.RepositorySpec(w, jobs.RepositoryArgs{Workspace: w.ID, Address: b.Address, Folder: b.Folder, Key: b.Key}))
	return apigen.CloneRepository202JSONResponse(ref), err
}

func (s *Server) GetGitStatus(ctx context.Context, in apigen.GetGitStatusRequestObject) (apigen.GetGitStatusResponseObject, error) {
	w, err := s.repository(ctx, in.ID, in.Params.Folder)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.CodingGitStatus(agentCtx(ctx), ops.CodingGitStatusIn{Workspace: w.Name, Folder: in.Params.Folder})
	if err != nil {
		return nil, err
	}
	return apigen.GetGitStatus200JSONResponse{
		Branch: out.Branch, Upstream: out.Upstream, Ahead: out.Ahead, Behind: out.Behind, Empty: out.Empty, More: out.More,
		Changes: mapAll(out.Changes, func(c ops.GitChange) apigen.GitChange {
			return apigen.GitChange{Path: c.Path, Kind: apigen.GitChangeKind(c.Kind)}
		}),
	}, nil
}

func (s *Server) GetGitDiff(ctx context.Context, in apigen.GetGitDiffRequestObject) (apigen.GetGitDiffResponseObject, error) {
	p := in.Params
	if err := relPath("path", p.Path); err != nil {
		return nil, err
	}
	w, err := s.repository(ctx, in.ID, p.Folder)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.CodingGitDiff(agentCtx(ctx), ops.CodingGitDiffIn{Workspace: w.Name, Folder: p.Folder, Path: p.Path, Untracked: p.Untracked})
	return apigen.GetGitDiff200JSONResponse{Text: out.Text, More: out.More}, err
}

func (s *Server) CommitChanges(ctx context.Context, in apigen.CommitChangesRequestObject) (apigen.CommitChangesResponseObject, error) {
	if err := validate.LongText(in.Body.Message); err != nil {
		return nil, badInput("message", "%s", sentence(err))
	}
	w, err := s.repository(ctx, in.ID, in.Body.Folder)
	if err != nil {
		return nil, err
	}
	_, err = s.Agent.CodingGitCommit(wholeCtx(ctx), ops.CodingGitCommitIn{Workspace: w.Name, Folder: in.Body.Folder, Message: in.Body.Message})
	return apigen.CommitChanges204Response{}, err
}

func (s *Server) DiscardChange(ctx context.Context, in apigen.DiscardChangeRequestObject) (apigen.DiscardChangeResponseObject, error) {
	if err := relPath("path", in.Body.Path); err != nil {
		return nil, err
	}
	w, err := s.repository(ctx, in.ID, in.Body.Folder)
	if err != nil {
		return nil, err
	}
	note(ctx, "path", in.Body.Path)
	_, err = s.Agent.CodingGitDiscard(wholeCtx(ctx), ops.CodingGitDiscardIn{Workspace: w.Name, Folder: in.Body.Folder, Path: in.Body.Path})
	return apigen.DiscardChange204Response{}, err
}

func (s *Server) SyncRepository(ctx context.Context, in apigen.SyncRepositoryRequestObject) (apigen.SyncRepositoryResponseObject, error) {
	w, err := s.repository(ctx, in.ID, in.Body.Folder)
	if err != nil {
		return nil, err
	}
	_, err = s.Agent.CodingGitSync(wholeCtx(ctx), ops.CodingGitSyncIn{Workspace: w.Name, Folder: in.Body.Folder, Push: in.Body.Push})
	return apigen.SyncRepository204Response{}, err
}

func (s *Server) ListGitPoints(ctx context.Context, in apigen.ListGitPointsRequestObject) (apigen.ListGitPointsResponseObject, error) {
	w, err := s.repository(ctx, in.ID, in.Params.Folder)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.CodingGitPoints(agentCtx(ctx), ops.CodingGitPointsIn{Workspace: w.Name, Folder: in.Params.Folder})
	if err != nil {
		return nil, err
	}
	return apigen.ListGitPoints200JSONResponse(mapAll(out.Points, func(p ops.GitPoint) apigen.GitPoint {
		return apigen.GitPoint{Number: p.Number, At: p.At, Reason: apigen.GitPointReason(p.Reason)}
	})), nil
}

func (s *Server) CreateGitPoint(ctx context.Context, in apigen.CreateGitPointRequestObject) (apigen.CreateGitPointResponseObject, error) {
	w, err := s.repository(ctx, in.ID, in.Body.Folder)
	if err != nil {
		return nil, err
	}
	_, err = s.Agent.CodingGitKeep(wholeCtx(ctx), ops.CodingGitKeepIn{Workspace: w.Name, Folder: in.Body.Folder})
	return apigen.CreateGitPoint204Response{}, err
}

func (s *Server) RestoreGitPoint(ctx context.Context, in apigen.RestoreGitPointRequestObject) (apigen.RestoreGitPointResponseObject, error) {
	w, err := s.repository(ctx, in.ID, in.Body.Folder)
	if err != nil {
		return nil, err
	}
	_, err = s.Agent.CodingGitRestore(wholeCtx(ctx), ops.CodingGitRestoreIn{Workspace: w.Name, Folder: in.Body.Folder, Number: in.Body.Number})
	return apigen.RestoreGitPoint204Response{}, err
}

// CreateWorktree puts "shop" with the branch "fix/cart" into "shop-fix-cart".
func (s *Server) CreateWorktree(ctx context.Context, in apigen.CreateWorktreeRequestObject) (apigen.CreateWorktreeResponseObject, error) {
	folder, branch := in.Body.Folder, in.Body.Branch
	into := folder + "-" + strings.ReplaceAll(branch, "/", "-")
	if validate.GitRef(branch) != nil || validate.RelPath(into) != nil || len(into) > 200 {
		return nil, badInput("branch", "Use letters, digits, dots, dashes and slashes, such as fix/cart.")
	}
	if folder == "." {
		return nil, badInput("folder", "This project fills the whole workspace, so there is no place next to it.")
	}
	w, err := s.repository(ctx, in.ID, folder)
	if err != nil {
		return nil, err
	}
	note(ctx, "branch", branch)
	_, err = s.Agent.CodingGitBranch(wholeCtx(ctx), ops.CodingGitBranchIn{Workspace: w.Name, Folder: folder, Branch: branch, Into: into})
	return apigen.CreateWorktree201JSONResponse{Folder: into}, err
}

func (s *Server) GetWorkspaceDisk(ctx context.Context, in apigen.GetWorkspaceDiskRequestObject) (apigen.GetWorkspaceDiskResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.CodingDisk(agentCtx(ctx), ops.CodingDiskIn{Workspace: w.Name})
	return apigen.GetWorkspaceDisk200JSONResponse{Bytes: out.Bytes, CacheBytes: out.CacheBytes}, err
}

func (s *Server) CleanWorkspace(ctx context.Context, in apigen.CleanWorkspaceRequestObject) (apigen.CleanWorkspaceResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	_, err = s.Agent.CodingClean(agentCtx(ctx), ops.CodingCleanIn{Workspace: w.Name})
	return apigen.CleanWorkspace204Response{}, err
}
