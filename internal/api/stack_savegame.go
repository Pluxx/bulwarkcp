package api

import (
	"context"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func (s *Server) UploadSavegame(ctx context.Context, in apigen.UploadSavegameRequestObject) (apigen.UploadSavegameResponseObject, error) {
	if in.Params.Offset < 0 {
		return nil, badInput("offset", "The offset must not be negative.")
	}
	row, err := s.savegameStack(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	err = eachPiece(in.Body, in.Params.Offset, func(offset int64, data []byte, _ bool) error {
		_, err := s.Agent.StackSaveWrite(agentCtx(ctx), ops.StackSaveWriteIn{Name: row.Name, Offset: offset, Data: data})
		return err
	})
	if err != nil {
		return nil, err
	}
	return apigen.UploadSavegame204Response{}, nil
}

func (s *Server) LoadSavegame(ctx context.Context, in apigen.LoadSavegameRequestObject) (apigen.LoadSavegameResponseObject, error) {
	if _, err := s.savegameStack(ctx, in.ID); err != nil {
		return nil, err
	}
	ref, err := s.enqueueForRunning(ctx, in.ID, jobs.StackSavegameSpec)
	return apigen.LoadSavegame202JSONResponse(ref), err
}

func (s *Server) PackSavegame(ctx context.Context, in apigen.PackSavegameRequestObject) (apigen.PackSavegameResponseObject, error) {
	if _, err := s.savegameStack(ctx, in.ID); err != nil {
		return nil, err
	}
	ref, err := s.enqueueForRunning(ctx, in.ID, jobs.SavePackSpec)
	return apigen.PackSavegame202JSONResponse(ref), err
}

func (s *Server) DownloadSavegame(ctx context.Context, in apigen.DownloadSavegameRequestObject) (apigen.DownloadSavegameResponseObject, error) {
	row, err := s.savegameStack(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	name, err := jobs.SavegameName(s.Box, row)
	if err != nil {
		return nil, err
	}
	body, err := newDownload(func(offset int64) (ops.FileReadOut, error) {
		out, err := s.Agent.StackSaveRead(agentCtx(ctx), ops.StackSaveReadIn{Name: row.Name, Offset: offset, Length: chunkSize})
		return ops.FileReadOut{Data: out.Data, Size: out.Size, ETag: out.ETag}, err
	})
	if err != nil {
		return nil, err
	}
	return attachment{name: name, body: body}, nil
}

func (s *Server) savegameStack(ctx context.Context, id int64) (row db.Stack, err error) {
	if row, err = s.stack(ctx, s.Store.Queries, id); err != nil {
		return row, err
	}
	note(ctx, "name", row.Name)
	recipe, _, err := findRecipe(row.Recipe)
	if err == nil && recipe.Savegame == nil {
		err = badInput("id", "This stack takes no savegames.")
	}
	return row, err
}
