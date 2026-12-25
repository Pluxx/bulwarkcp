package api

import (
	"cmp"
	"context"
	"slices"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
)

func knownPack(name string) bool {
	return slices.ContainsFunc(jobs.Packs, func(p jobs.PackInfo) bool { return p.Name == name })
}

func (s *Server) ListPacks(ctx context.Context, _ apigen.ListPacksRequestObject) (apigen.ListPacksResponseObject, error) {
	installed, err := s.Agent.PackList(ctx, ops.PackListIn{})
	if err != nil {
		return nil, err
	}
	return apigen.ListPacks200JSONResponse(mapAll(jobs.Packs, func(p jobs.PackInfo) apigen.Pack {
		out := apigen.Pack{Name: p.Name, Title: p.Title, Summary: p.Summary, Cost: p.Cost, State: apigen.PackStateMissing}
		if i := slices.IndexFunc(installed.Packs, func(i ops.Pack) bool { return i.Name == p.Name }); i >= 0 {
			found := installed.Packs[i]
			out.Version, out.AvailableVersion, out.State = found.Version, found.AvailableVersion, apigen.PackState(cmp.Or(found.State, jobs.PackBroken))
		}
		return out
	})), nil
}

func (s *Server) InstallPack(ctx context.Context, in apigen.InstallPackRequestObject) (apigen.InstallPackResponseObject, error) {
	name := string(in.Name)
	if !knownPack(name) {
		return nil, errNotFound
	}
	note(ctx, "pack", name)
	ref, err := s.enqueue(ctx, jobs.PackInstallSpec(name))
	return apigen.InstallPack202JSONResponse(ref), err
}

// RemovePack works without the pack, too: a removal that failed halfway has to be repeatable.
func (s *Server) RemovePack(ctx context.Context, in apigen.RemovePackRequestObject) (apigen.RemovePackResponseObject, error) {
	name := string(in.Name)
	if !knownPack(name) {
		return nil, errNotFound
	}
	conversations := deref(in.Params.Conversations)
	note(ctx, "pack", name)
	note(ctx, "conversations", conversations)
	ref, err := s.enqueue(ctx, jobs.PackRemoveSpec(jobs.PackRemoveArgs{Name: name, Conversations: conversations}))
	return apigen.RemovePack202JSONResponse(ref), err
}
