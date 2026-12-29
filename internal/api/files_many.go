package api

import (
	"context"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
)

// maxNames is how many entries of one folder a single request takes.
const maxNames = 200

// entryNames refuses names the agent would refuse, before anything is changed.
func entryNames(names []string) error {
	if len(names) == 0 || len(names) > maxNames {
		return badInput("names", "Choose 1 to %d entries.", maxNames)
	}
	seen := map[string]bool{}
	for _, name := range names {
		if validate.FileName(name) != nil || seen[name] {
			return badInput("names", "Each name has to be an entry of the folder, once.")
		}
		seen[name] = true
	}
	return nil
}

func trashIDs(ids []string) error {
	if len(ids) == 0 || len(ids) > maxNames {
		return badInput("ids", "Choose 1 to %d entries.", maxNames)
	}
	for _, id := range ids {
		if validate.TrashEntry(id) != nil {
			return badInput("ids", "Choose entries from the trash.")
		}
	}
	return nil
}

func fileResults(results []ops.FileResult) apigen.FileResults {
	return apigen.FileResults{Results: mapAll(results, func(r ops.FileResult) apigen.FileResult {
		return apigen.FileResult{Name: r.Name, Error: r.Error}
	})}
}

func (s *Server) MoveFiles(ctx context.Context, in apigen.MoveFilesRequestObject) (apigen.MoveFilesResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.moveFilesIn)
}

func (s *Server) moveFilesIn(ctx context.Context, site string, in apigen.MoveFilesRequestObject) (apigen.MoveFilesResponseObject, error) {
	b := in.Body
	if err := relPath("folder", b.Folder); err != nil {
		return nil, err
	}
	if err := relPath("to", b.To); err != nil {
		return nil, err
	}
	if err := entryNames(b.Names); err != nil {
		return nil, err
	}
	note(ctx, "folder", b.Folder)
	note(ctx, "to", b.To)
	note(ctx, "names", b.Names)
	out, err := s.Agent.FileMoveMany(agentCtx(ctx), ops.FileMoveManyIn{Site: site, Folder: b.Folder, Names: b.Names, To: b.To})
	return apigen.MoveFiles200JSONResponse(fileResults(out.Results)), err
}

func (s *Server) RemoveFiles(ctx context.Context, in apigen.RemoveFilesRequestObject) (apigen.RemoveFilesResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.removeFilesIn)
}

func (s *Server) removeFilesIn(ctx context.Context, site string, in apigen.RemoveFilesRequestObject) (apigen.RemoveFilesResponseObject, error) {
	b := in.Body
	if err := relPath("folder", b.Folder); err != nil {
		return nil, err
	}
	if err := entryNames(b.Names); err != nil {
		return nil, err
	}
	note(ctx, "folder", b.Folder)
	note(ctx, "names", b.Names)
	note(ctx, "permanent", deref(b.Permanent))
	out, err := s.Agent.FileRemoveMany(agentCtx(ctx), ops.FileRemoveManyIn{Site: site, Folder: b.Folder, Names: b.Names, Permanent: deref(b.Permanent)})
	return apigen.RemoveFiles200JSONResponse(fileResults(out.Results)), err
}

func (s *Server) ListTrash(ctx context.Context, in apigen.ListTrashRequestObject) (apigen.ListTrashResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.listTrashIn)
}

func (s *Server) listTrashIn(ctx context.Context, site string, in apigen.ListTrashRequestObject) (apigen.ListTrashResponseObject, error) {
	out, err := s.Agent.FileTrashList(agentCtx(ctx), ops.FileTrashListIn{Site: site})
	if err != nil {
		return nil, err
	}
	return apigen.ListTrash200JSONResponse{Truncated: out.Truncated, Entries: mapAll(out.Entries, func(e ops.TrashEntry) apigen.TrashedFile {
		return apigen.TrashedFile{ID: e.ID, Path: e.Path, Dir: e.Dir, Link: e.Link, Size: e.Size, Deleted: e.Deleted}
	})}, nil
}

func (s *Server) RestoreTrash(ctx context.Context, in apigen.RestoreTrashRequestObject) (apigen.RestoreTrashResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.restoreTrashIn)
}

func (s *Server) restoreTrashIn(ctx context.Context, site string, in apigen.RestoreTrashRequestObject) (apigen.RestoreTrashResponseObject, error) {
	if err := trashIDs(in.Body.Ids); err != nil {
		return nil, err
	}
	note(ctx, "ids", in.Body.Ids)
	out, err := s.Agent.FileTrashRestore(agentCtx(ctx), ops.FileTrashRestoreIn{Site: site, Ids: in.Body.Ids})
	return apigen.RestoreTrash200JSONResponse(fileResults(out.Results)), err
}

func (s *Server) DeleteTrash(ctx context.Context, in apigen.DeleteTrashRequestObject) (apigen.DeleteTrashResponseObject, error) {
	return atSite(ctx, s, in.SiteID, in, s.deleteTrashIn)
}

func (s *Server) deleteTrashIn(ctx context.Context, site string, in apigen.DeleteTrashRequestObject) (apigen.DeleteTrashResponseObject, error) {
	if err := trashIDs(in.Body.Ids); err != nil {
		return nil, err
	}
	note(ctx, "ids", in.Body.Ids)
	_, err := s.Agent.FileTrashDrop(agentCtx(ctx), ops.FileTrashDropIn{Site: site, Ids: in.Body.Ids})
	return apigen.DeleteTrash204Response{}, err
}

// EmptyTrash is a job, because a large trash takes a while, and the space is measured again afterwards.
func (s *Server) EmptyTrash(ctx context.Context, in apigen.EmptyTrashRequestObject) (apigen.EmptyTrashResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	ref, err := s.enqueue(ctx, jobs.Spec{Kind: jobs.EmptyFileTrash, Title: "Empty the file trash of " + site.Name, Lock: jobs.SiteLock(in.SiteID), SiteID: &in.SiteID, Args: jobs.SiteArgs{SiteID: in.SiteID}})
	return apigen.EmptyTrash202JSONResponse(ref), err
}
