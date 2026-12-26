package api

import (
	"context"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
)

func (s *Server) GetQuota(ctx context.Context, _ apigen.GetQuotaRequestObject) (apigen.GetQuotaResponseObject, error) {
	status, err := s.Agent.QuotaStatus(ctx, ops.QuotaStatusIn{})
	if err != nil {
		return nil, err
	}
	out := apigen.GetQuota200JSONResponse{Active: status.Active, Problem: apigen.QuotaProblem(status.Problem)}
	out.Sites = make([]quotaSite, 0, len(status.Sites))
	for _, u := range status.Sites {
		out.Sites = append(out.Sites, quotaSite{Site: u.Site, Used: u.Used, Limit: u.Limit})
	}
	return out, nil
}

// quotaSite is the unnamed type of the generated code.
type quotaSite = struct {
	// Limit 0 without one
	Limit int64  `json:"limit"`
	Site  string `json:"site"`
	Used  int64  `json:"used"`
}
