package api

import (
	"context"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func (s *Server) ListDiskHealth(ctx context.Context, _ apigen.ListDiskHealthRequestObject) (apigen.ListDiskHealthResponseObject, error) {
	rows, err := s.Store.ListDiskHealth(ctx)
	return apigen.ListDiskHealth200JSONResponse(mapAll(rows, diskOut)), err
}

// diskOut leaves out what the disk didn't say, so that nobody reads it as 0.
func diskOut(row db.DiskHealth) apigen.DiskHealth {
	d := fromJSON[ops.DiskReport](row.Report)
	out := apigen.DiskHealth{
		Name: row.Name, Model: d.Model, State: apigen.DiskHealthState(d.State), CheckedAt: row.CheckedAt,
		Reasons: mapAll(d.Reasons, func(r string) apigen.DiskHealthReasons { return apigen.DiskHealthReasons(r) }),
	}
	if d.State == "unknown" || d.State == "" {
		out.State = "unknown"
		return out
	}
	out.BadSectors = &d.BadSectors
	if d.Hours > 0 {
		out.Hours = &d.Hours
	}
	if d.Temperature > 0 {
		out.Temperature = &d.Temperature
	}
	if d.WearPercent >= 0 {
		out.WearPercent = &d.WearPercent
	}
	out.Test = some(apigen.DiskHealthTest(d.Test))
	return out
}

func (s *Server) TestDisk(ctx context.Context, in apigen.TestDiskRequestObject) (apigen.TestDiskResponseObject, error) {
	name := in.Body.Name
	if validate.DiskName(name) != nil {
		return nil, badInput("name", "This is not the name of a disk.")
	}
	note(ctx, "disk", name)
	if err := jobs.StartDiskTest(agentCtx(ctx), s.deps(), name); err != nil {
		return nil, notFoundOr(err)
	}
	return apigen.TestDisk204Response{}, s.systemChanged(ctx)
}
