package api

import (
	"context"
	"fmt"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// The files of a workspace: the same work as for a site, in its "work" folder. Its "home", with keys and sign-ins, is out of reach.

func (s *Server) readyWorkspace(ctx context.Context, id int64) (db.CodingWorkspace, error) {
	w, err := s.Store.GetWorkspace(ctx, id)
	if err != nil {
		return w, notFoundOr(err)
	}
	if w.State != jobs.WorkspaceReady {
		return w, errWorkspaceBusy
	}
	note(ctx, "name", w.Name)
	return w, nil
}

// inWorkspace returns the answer as the type T, which the answer for a site is.
func inWorkspace[T, I, O any](ctx context.Context, s *Server, id int64, in I, do func(ctx context.Context, place string, in I) (O, error)) (answer T, err error) {
	w, err := s.readyWorkspace(ctx, id)
	if err != nil {
		return answer, err
	}
	out, err := do(ctx, validate.WorkspaceMark+w.Name, in)
	if err != nil {
		return answer, err
	}
	answer, ok := any(out).(T)
	if !ok {
		return answer, fmt.Errorf("unexpected answer %T", out)
	}
	return answer, nil
}

func (s *Server) WorkspaceListFiles(ctx context.Context, in apigen.WorkspaceListFilesRequestObject) (apigen.WorkspaceListFilesResponseObject, error) {
	out, err := inWorkspace[apigen.ListFiles200JSONResponse](ctx, s, in.ID, apigen.ListFilesRequestObject{Params: apigen.ListFilesParams(in.Params)}, s.listFilesIn)
	if err != nil {
		return nil, err
	}
	return apigen.WorkspaceListFiles200JSONResponse(out), nil
}

func (s *Server) WorkspaceSearchFiles(ctx context.Context, in apigen.WorkspaceSearchFilesRequestObject) (apigen.WorkspaceSearchFilesResponseObject, error) {
	out, err := inWorkspace[apigen.SearchFiles200JSONResponse](ctx, s, in.ID, apigen.SearchFilesRequestObject{Params: apigen.SearchFilesParams(in.Params)}, s.searchFilesIn)
	if err != nil {
		return nil, err
	}
	return apigen.WorkspaceSearchFiles200JSONResponse(out), nil
}

func (s *Server) WorkspaceWriteFile(ctx context.Context, in apigen.WorkspaceWriteFileRequestObject) (apigen.WorkspaceWriteFileResponseObject, error) {
	out, err := inWorkspace[apigen.WriteFile200JSONResponse](ctx, s, in.ID, apigen.WriteFileRequestObject{Body: in.Body}, s.writeFileIn)
	if err != nil {
		return nil, err
	}
	return apigen.WorkspaceWriteFile200JSONResponse(out), nil
}

func (s *Server) WorkspaceMoveFiles(ctx context.Context, in apigen.WorkspaceMoveFilesRequestObject) (apigen.WorkspaceMoveFilesResponseObject, error) {
	out, err := inWorkspace[apigen.MoveFiles200JSONResponse](ctx, s, in.ID, apigen.MoveFilesRequestObject{Body: in.Body}, s.moveFilesIn)
	if err != nil {
		return nil, err
	}
	return apigen.WorkspaceMoveFiles200JSONResponse(out), nil
}

func (s *Server) WorkspaceRemoveFiles(ctx context.Context, in apigen.WorkspaceRemoveFilesRequestObject) (apigen.WorkspaceRemoveFilesResponseObject, error) {
	out, err := inWorkspace[apigen.RemoveFiles200JSONResponse](ctx, s, in.ID, apigen.RemoveFilesRequestObject{Body: in.Body}, s.removeFilesIn)
	if err != nil {
		return nil, err
	}
	return apigen.WorkspaceRemoveFiles200JSONResponse(out), nil
}

func (s *Server) WorkspaceRestoreTrash(ctx context.Context, in apigen.WorkspaceRestoreTrashRequestObject) (apigen.WorkspaceRestoreTrashResponseObject, error) {
	out, err := inWorkspace[apigen.RestoreTrash200JSONResponse](ctx, s, in.ID, apigen.RestoreTrashRequestObject{Body: in.Body}, s.restoreTrashIn)
	if err != nil {
		return nil, err
	}
	return apigen.WorkspaceRestoreTrash200JSONResponse(out), nil
}

func (s *Server) WorkspaceListTrash(ctx context.Context, in apigen.WorkspaceListTrashRequestObject) (apigen.WorkspaceListTrashResponseObject, error) {
	out, err := inWorkspace[apigen.ListTrash200JSONResponse](ctx, s, in.ID, apigen.ListTrashRequestObject{}, s.listTrashIn)
	if err != nil {
		return nil, err
	}
	return apigen.WorkspaceListTrash200JSONResponse(out), nil
}

func (s *Server) WorkspaceMakeFolder(ctx context.Context, in apigen.WorkspaceMakeFolderRequestObject) (apigen.WorkspaceMakeFolderResponseObject, error) {
	_, err := inWorkspace[apigen.MakeFolder204Response](ctx, s, in.ID, apigen.MakeFolderRequestObject{Body: in.Body}, s.makeFolderIn)
	return apigen.WorkspaceMakeFolder204Response{}, err
}

func (s *Server) WorkspaceRenameFile(ctx context.Context, in apigen.WorkspaceRenameFileRequestObject) (apigen.WorkspaceRenameFileResponseObject, error) {
	_, err := inWorkspace[apigen.RenameFile204Response](ctx, s, in.ID, apigen.RenameFileRequestObject{Body: in.Body}, s.renameFileIn)
	return apigen.WorkspaceRenameFile204Response{}, err
}

func (s *Server) WorkspaceChmodFile(ctx context.Context, in apigen.WorkspaceChmodFileRequestObject) (apigen.WorkspaceChmodFileResponseObject, error) {
	_, err := inWorkspace[apigen.ChmodFile204Response](ctx, s, in.ID, apigen.ChmodFileRequestObject{Body: in.Body}, s.chmodFileIn)
	return apigen.WorkspaceChmodFile204Response{}, err
}

func (s *Server) WorkspaceDeleteTrash(ctx context.Context, in apigen.WorkspaceDeleteTrashRequestObject) (apigen.WorkspaceDeleteTrashResponseObject, error) {
	_, err := inWorkspace[apigen.DeleteTrash204Response](ctx, s, in.ID, apigen.DeleteTrashRequestObject{Body: in.Body}, s.deleteTrashIn)
	return apigen.WorkspaceDeleteTrash204Response{}, err
}

func (s *Server) WorkspaceUploadFile(ctx context.Context, in apigen.WorkspaceUploadFileRequestObject) (apigen.WorkspaceUploadFileResponseObject, error) {
	_, err := inWorkspace[apigen.UploadFile204Response](ctx, s, in.ID, apigen.UploadFileRequestObject{Params: apigen.UploadFileParams(in.Params), Body: in.Body}, s.uploadFileIn)
	return apigen.WorkspaceUploadFile204Response{}, err
}

func (s *Server) WorkspaceReadFile(ctx context.Context, in apigen.WorkspaceReadFileRequestObject) (apigen.WorkspaceReadFileResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out, err := s.readFileIn(ctx, validate.WorkspaceMark+w.Name, in.Params.Path, func(string) error { return nil })
	return apigen.WorkspaceReadFile200JSONResponse(out), err
}

func (s *Server) WorkspaceDownloadFile(ctx context.Context, in apigen.WorkspaceDownloadFileRequestObject) (apigen.WorkspaceDownloadFileResponseObject, error) {
	out, err := inWorkspace[attachment](ctx, s, in.ID, apigen.DownloadFileRequestObject{Params: apigen.DownloadFileParams(in.Params)}, s.downloadFileIn)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// workspaceJob has a lock of its own: a lock on all coding agents would hold up their installation.
func (s *Server) workspaceJob(ctx context.Context, id int64, kind, title string, args jobs.FileArgs) (apigen.JobRef, error) {
	w, err := s.readyWorkspace(ctx, id)
	if err != nil {
		return apigen.JobRef{}, err
	}
	args.WorkspaceID = w.ID
	return s.enqueue(ctx, jobs.Spec{Kind: kind, Title: title + " " + w.Name, Lock: fmt.Sprintf("workspace:%d", w.ID), Args: args})
}

func (s *Server) WorkspaceArchiveFiles(ctx context.Context, in apigen.WorkspaceArchiveFilesRequestObject) (apigen.WorkspaceArchiveFilesResponseObject, error) {
	args, err := archiveArgs(ctx, *in.Body)
	if err != nil {
		return nil, err
	}
	ref, err := s.workspaceJob(ctx, in.ID, "file.archive", "Pack files in", args)
	return apigen.WorkspaceArchiveFiles202JSONResponse(ref), err
}

func (s *Server) WorkspaceExtractFile(ctx context.Context, in apigen.WorkspaceExtractFileRequestObject) (apigen.WorkspaceExtractFileResponseObject, error) {
	if err := relPath("path", in.Body.Path); err != nil {
		return nil, err
	}
	note(ctx, "path", in.Body.Path)
	ref, err := s.workspaceJob(ctx, in.ID, "file.extract", "Unpack a zip in", jobs.FileArgs{Path: in.Body.Path})
	return apigen.WorkspaceExtractFile202JSONResponse(ref), err
}

func (s *Server) WorkspaceEmptyTrash(ctx context.Context, in apigen.WorkspaceEmptyTrashRequestObject) (apigen.WorkspaceEmptyTrashResponseObject, error) {
	ref, err := s.workspaceJob(ctx, in.ID, jobs.EmptyFileTrash, "Empty the file trash of", jobs.FileArgs{})
	return apigen.WorkspaceEmptyTrash202JSONResponse(ref), err
}

func (s *Server) ListProjectKeys(ctx context.Context, in apigen.ListProjectKeysRequestObject) (apigen.ListProjectKeysResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.CodingKeyList(agentCtx(ctx), ops.CodingKeyListIn{Workspace: w.Name})
	if err != nil {
		return nil, err
	}
	return apigen.ListProjectKeys200JSONResponse(mapAll(out.Keys, func(k ops.ProjectKey) apigen.ProjectKey { return apigen.ProjectKey{Name: k.Name, Public: k.Public} })), nil
}

func (s *Server) CreateProjectKey(ctx context.Context, in apigen.CreateProjectKeyRequestObject) (apigen.CreateProjectKeyResponseObject, error) {
	name := in.Body.Name
	if err := validate.ProjectKeyName(name); err != nil {
		return nil, badInput("name", "%s", sentence(err))
	}
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	note(ctx, "key", name)
	out, err := s.Agent.CodingKeyCreate(agentCtx(ctx), ops.CodingKeyCreateIn{Workspace: w.Name, Name: name})
	if ops.ErrorCode(err) == "conflict" {
		return nil, badInput("name", "There is a key with this name already.")
	}
	return apigen.CreateProjectKey200JSONResponse{Name: name, Public: out.Public}, err
}

func (s *Server) DeleteProjectKey(ctx context.Context, in apigen.DeleteProjectKeyRequestObject) (apigen.DeleteProjectKeyResponseObject, error) {
	if validate.ProjectKeyName(in.Name) != nil {
		return nil, errNotFound
	}
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	note(ctx, "key", in.Name)
	_, err = s.Agent.CodingKeyDelete(agentCtx(ctx), ops.CodingKeyDeleteIn{Workspace: w.Name, Name: in.Name})
	return apigen.DeleteProjectKey204Response{}, err
}
