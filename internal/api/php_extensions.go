package api

import (
	"context"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
)

func (s *Server) ListPhpExtensions(ctx context.Context, in apigen.ListPhpExtensionsRequestObject) (apigen.ListPhpExtensionsResponseObject, error) {
	if validate.PHPVersion(in.Version) != nil {
		return nil, errNotFound
	}
	out, err := s.Agent.PHPExtensions(agentCtx(ctx), ops.PHPExtensionsIn{PHP: in.Version})
	if err != nil {
		return nil, err
	}
	return apigen.ListPhpExtensions200JSONResponse(mapAll(out.Extensions, func(e ops.PHPExtension) apigen.PhpExtension {
		return apigen.PhpExtension{Name: e.Name, Description: e.Description, Installed: e.Installed, Needed: e.Needed}
	})), nil
}

func (s *Server) ChangePhpExtension(ctx context.Context, in apigen.ChangePhpExtensionRequestObject) (apigen.ChangePhpExtensionResponseObject, error) {
	if validate.PHPVersion(in.Version) != nil {
		return nil, errNotFound
	}
	if validate.PHPExtension(in.Body.Name) != nil {
		return nil, badInput("name", "Choose an extension from the list.")
	}
	change := ops.PHPExtensionIn{PHP: in.Version, Name: in.Body.Name, Installed: in.Body.Installed}
	note(ctx, "php", change.PHP)
	note(ctx, "extension", change.Name)
	note(ctx, "installed", change.Installed)
	ref, err := s.enqueue(ctx, jobs.PHPExtensionSpec(change))
	return apigen.ChangePhpExtension202JSONResponse(ref), err
}
