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
