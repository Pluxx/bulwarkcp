package api

import (
	"context"
	"net/http"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/dbmemory"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/jobs"
)

func timeOut(t ops.TimeShowOut) apigen.ServerTime {
	return apigen.ServerTime{Zone: t.Zone, Service: t.Service, Synced: t.Synced, Now: t.Now}
}

func (s *Server) GetTime(ctx context.Context, _ apigen.GetTimeRequestObject) (apigen.GetTimeResponseObject, error) {
	now, err := s.Agent.TimeShow(ctx, ops.TimeShowIn{})
	return apigen.GetTime200JSONResponse(timeOut(now)), err
}

func (s *Server) SetTime(ctx context.Context, in apigen.SetTimeRequestObject) (apigen.SetTimeResponseObject, error) {
	if in.Body.Zone != "" {
		if err := validate.TimeZone(in.Body.Zone); err != nil {
			return nil, badInput("zone", "This time zone does not exist. Use a name such as Europe/Berlin.")
		}
		note(ctx, "zone", in.Body.Zone)
	}
	note(ctx, "sync", in.Body.Sync)
	if _, err := s.Agent.TimeSet(agentCtx(ctx), ops.TimeSetIn{Zone: in.Body.Zone, Sync: in.Body.Sync}); err != nil {
		return nil, err
	}
	if err := s.systemChanged(ctx); err != nil {
		return nil, err
	}
	now, err := s.Agent.TimeShow(ctx, ops.TimeShowIn{})
	return apigen.SetTime200JSONResponse(timeOut(now)), err
}

// systemChanged makes the next security report ask the server again, and open pages, too.
func (s *Server) systemChanged(ctx context.Context) error {
	s.forgetFacts()
	return s.tellPages(ctx)
}

// tellPages makes open pages load the state of the server again. Nothing in the event says what changed.
func (s *Server) tellPages(ctx context.Context) error {
	return events.Publish(ctx, s.Store, events.Event{Type: "system", Data: map[string]any{}})
}

func (s *Server) GetSwap(ctx context.Context, _ apigen.GetSwapRequestObject) (apigen.GetSwapResponseObject, error) {
	swap, err := s.Agent.SwapShow(ctx, ops.SwapShowIn{})
	if err != nil {
		return nil, err
	}
	total, err := dbmemory.ServerMB()
	if err != nil {
		s.Log.Warn("suggest a swap file", "error", err) // the rest of the page works without it
	}
	return apigen.GetSwap200JSONResponse{
		FileBytes: swap.FileBytes, Active: swap.Active, OtherBytes: swap.OtherBytes, UsedBytes: swap.UsedBytes, FreeBytes: swap.FreeBytes,
		SuggestedMb: suggestedSwap(swap, total), Problem: apigen.SwapProblem(swap.Problem),
	}, nil
}

// suggestedSwap helps small servers over a peak, such as an update. More memory needs none, and more swap only makes it slow.
func suggestedSwap(swap ops.SwapShowOut, memoryMB int) int {
	const small, usual, least = 4096, 2048, 512
	if swap.Problem != "" || swap.FileBytes+swap.OtherBytes > 0 || memoryMB <= 0 || memoryMB >= small {
		return 0
	}
	size := min(usual, int(swap.FreeBytes>>20)/least*least)
	return max(size, 0)
}

func (s *Server) SetSwap(ctx context.Context, in apigen.SetSwapRequestObject) (apigen.SetSwapResponseObject, error) {
	size := in.Body.SizeMb
	if size < 0 || size > 65536 {
		return nil, badInput("size_mb", "Choose at most 65536 MB, or 0 for no swap file.")
	}
	swap, err := s.Agent.SwapShow(ctx, ops.SwapShowIn{})
	if err != nil {
		return nil, err
	}
	switch wanted := int64(size) << 20; { // the agent looks again; here it saves people a job that fails
	case size > 0 && swap.Problem == "container":
		return nil, problem(http.StatusConflict, "no_swap", "A container has no swap of its own. Set it up on the host.")
	case size > 0 && swap.Problem != "":
		return nil, problem(http.StatusConflict, "no_swap", "The panel can make a swap file only on ext4 and XFS, and this disk has another file system.")
	case wanted > swap.FreeBytes && wanted > swap.FileBytes:
		return nil, badInput("size_mb", "The disk has room for a swap file of %d MB at most, because a part of it has to stay free.", swap.FreeBytes>>20)
	}
	note(ctx, "size_mb", size)
	ref, err := s.enqueue(ctx, jobs.SwapSpec(size))
	return apigen.SetSwap202JSONResponse(ref), err
}

func (s *Server) ListHeldPackages(ctx context.Context, _ apigen.ListHeldPackagesRequestObject) (apigen.ListHeldPackagesResponseObject, error) {
	res, err := s.Agent.PackageList(ctx, ops.PackageListIn{})
	return apigen.ListHeldPackages200JSONResponse{Names: append([]string{}, res.Held...)}, err
}

func (s *Server) HoldPackage(ctx context.Context, in apigen.HoldPackageRequestObject) (apigen.HoldPackageResponseObject, error) {
	name := in.Body.Name
	if err := validate.PackageName(name); err != nil {
		return nil, badInput("name", "This is not the name of a package.")
	}
	note(ctx, "package", name)
	note(ctx, "held", in.Body.Held)
	_, err := s.Agent.PackageHold(agentCtx(ctx), ops.PackageHoldIn{Name: name, Hold: in.Body.Held})
	switch ops.ErrorCode(err) {
	case "not_found":
		return nil, badInput("name", "The package %s is not installed.", name)
	case "denied":
		return nil, problem(http.StatusConflict, "own_package", "The packages of BulwarkCP can't be held, because their updates close security holes.")
	}
	if err != nil {
		return nil, err
	}
	// The numbers and the alert follow at once instead of at the next look for updates.
	if _, err := s.enqueue(ctx, jobs.CountUpdatesSpec()); err != nil {
		return nil, err
	}
	return apigen.HoldPackage204Response{}, s.systemChanged(ctx)
}
