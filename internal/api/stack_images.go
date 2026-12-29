package api

import (
	"context"
	"net/http"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

var errStackStopped = &Problem{Status: http.StatusConflict, Code: "stopped", Message: "This stack is stopped. Start it first."}

func (s *Server) GetStackImages(ctx context.Context, in apigen.GetStackImagesRequestObject) (apigen.GetStackImagesResponseObject, error) {
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetStackImages200JSONResponse{CheckedAt: row.ImagesAt, Images: mapAll(fromJSON[[]ops.ImageState](row.Images), func(i ops.ImageState) apigen.StackImage {
		return apigen.StackImage{Image: i.Image, State: apigen.StackImageState(i.State)}
	})}, nil
}

func (s *Server) CheckStackImages(ctx context.Context, in apigen.CheckStackImagesRequestObject) (apigen.CheckStackImagesResponseObject, error) {
	ref, err := s.enqueueForRunning(ctx, in.ID, jobs.StackImagesSpec)
	return apigen.CheckStackImages202JSONResponse(ref), err
}

func (s *Server) UpdateStackImages(ctx context.Context, in apigen.UpdateStackImagesRequestObject) (apigen.UpdateStackImagesResponseObject, error) {
	ref, err := s.enqueueForRunning(ctx, in.ID, jobs.StackImagesUpdateSpec)
	return apigen.UpdateStackImages202JSONResponse(ref), err
}

func (s *Server) UpdateStackApp(ctx context.Context, in apigen.UpdateStackAppRequestObject) (apigen.UpdateStackAppResponseObject, error) {
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	if s.appUpdate(row) == nil {
		return nil, problem(http.StatusConflict, "up_to_date", "The catalog has no newer version for this stack.")
	}
	ref, err := s.enqueueForRunning(ctx, in.ID, jobs.StackUpgradeSpec)
	return apigen.UpdateStackApp202JSONResponse(ref), err
}

func (s *Server) SetStackAutoUpdate(ctx context.Context, in apigen.SetStackAutoUpdateRequestObject) (apigen.SetStackAutoUpdateResponseObject, error) {
	if in.Body.Hour < 0 || in.Body.Hour > 23 {
		return nil, badInput("hour", "Choose an hour from 0 to 23.")
	}
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	note(ctx, "name", row.Name)
	note(ctx, "enabled", in.Body.Enabled)
	if _, known, err := findRecipe(row.Recipe); err != nil {
		return nil, err
	} else if !known {
		return nil, badInput("enabled", "Only apps of the catalog can update themselves.")
	}
	if in.Body.Enabled {
		if works, err := jobs.StackBackupWorks(ctx, s.Store.Queries, row.ID); err != nil {
			return nil, err
		} else if !works {
			return nil, errNoStackPlan
		}
	}
	// The first look waits for the chosen hour, because an update interrupts the app.
	return apigen.SetStackAutoUpdate204Response{}, found(s.Store.SetStackAutoUpdate(ctx, db.SetStackAutoUpdateParams{
		AutoUpdate: flag(in.Body.Enabled), AutoUpdateHour: int64(in.Body.Hour), AutoUpdateAt: clock.Now().Unix(), ID: row.ID,
	}))
}

// enqueueForRunning refuses a stopped stack: its Docker is off, and nobody could say if new images work.
func (s *Server) enqueueForRunning(ctx context.Context, id int64, spec func(db.Stack) jobs.Spec) (apigen.JobRef, error) {
	return s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		row, err := s.ownStack(ctx, q, id)
		if err != nil {
			return 0, err
		}
		note(ctx, "name", row.Name)
		switch row.State {
		case jobs.StackActive:
			return s.enqueueIn(ctx, q, spec(row))
		case jobs.StackStopped:
			return 0, errStackStopped
		}
		return 0, errStackNotStarted
	})
}

// newerImages is nil unless the last look found one.
func newerImages(row db.Stack) *bool {
	for _, i := range fromJSON[[]ops.ImageState](row.Images) {
		if i.State == "newer" {
			return new(true)
		}
	}
	return nil
}
