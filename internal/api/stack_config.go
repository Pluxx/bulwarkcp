package api

import (
	"context"
	"strings"
	"unicode/utf8"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/recipes"
	"bulwarkcp/internal/store/db"
)

func (s *Server) OpenStackConfig(ctx context.Context, in apigen.OpenStackConfigRequestObject) (apigen.OpenStackConfigResponseObject, error) {
	row, file, err := s.stackConfig(ctx, in.ID, in.Body.Path)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.StackConfigRead(agentCtx(ctx), ops.StackConfigReadIn{Name: row.Name, Volume: file.Volume, Path: file.Path})
	return apigen.OpenStackConfig200JSONResponse{Text: string(out.Text), Etag: out.ETag}, err
}

func (s *Server) SaveStackConfig(ctx context.Context, in apigen.SaveStackConfigRequestObject) (apigen.SaveStackConfigResponseObject, error) {
	row, file, err := s.stackConfig(ctx, in.ID, in.Body.Path)
	if err != nil {
		return nil, err
	}
	if strings.ContainsRune(in.Body.Text, 0) || !utf8.ValidString(in.Body.Text) { // the editor could not open it again
		return nil, badInput("text", "The file may only hold text.")
	}
	out, err := s.Agent.StackConfigWrite(agentCtx(ctx), ops.StackConfigWriteIn{
		Name: row.Name, Volume: file.Volume, Path: file.Path, ETag: in.Body.Etag, Text: []byte(in.Body.Text),
	})
	return apigen.SaveStackConfig200JSONResponse{Etag: out.ETag}, err
}

// stackConfig allows only the files that the recipe names.
func (s *Server) stackConfig(ctx context.Context, id int64, path string) (row db.Stack, file recipes.Config, err error) {
	if row, err = s.stack(ctx, s.Store.Queries, id); err != nil {
		return row, file, err
	}
	note(ctx, "name", row.Name)
	note(ctx, "path", path)
	recipe, _, err := findRecipe(row.Recipe)
	if err != nil {
		return row, file, err
	}
	file, known := recipe.Config(path)
	if !known {
		return row, file, badInput("path", "This app has no such settings file.")
	}
	return row, file, nil
}
