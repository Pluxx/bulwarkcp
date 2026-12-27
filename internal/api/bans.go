package api

import (
	"context"
	"net/netip"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
)

func (s *Server) ListBans(ctx context.Context, _ apigen.ListBansRequestObject) (apigen.ListBansResponseObject, error) {
	res, err := s.Agent.BanList(agentCtx(ctx), ops.BanListIn{Since: time.Now().Add(-24 * time.Hour).Unix()})
	if err != nil {
		return nil, err
	}
	bans := mapAll(res.Bans, func(b ops.Ban) apigen.Ban {
		return apigen.Ban{Address: b.Address, Tool: apigen.BanTool(b.Tool), Reason: b.Reason, Since: b.Since, Until: b.Until}
	})
	tools := mapAll(res.Tools, func(t string) apigen.BanReportTools { return apigen.BanReportTools(t) })
	return apigen.ListBans200JSONResponse{Tools: tools, Bans: bans, Total: res.Total, Recent: res.Recent, Probes: res.Probes}, nil
}

func (s *Server) RemoveBan(ctx context.Context, in apigen.RemoveBanRequestObject) (apigen.RemoveBanResponseObject, error) {
	address, err := netip.ParseAddr(strings.TrimSpace(in.Body.Address))
	if err != nil || address.Zone() != "" {
		return nil, badInput("address", "Enter an IP address such as 203.0.113.7.")
	}
	address = address.Unmap()
	note(ctx, "address", address.String())
	_, err = s.Agent.BanRemove(agentCtx(ctx), ops.BanRemoveIn{Address: address.String()})
	return apigen.RemoveBan204Response{}, err
}

func (s *Server) SetBanProbes(ctx context.Context, in apigen.SetBanProbesRequestObject) (apigen.SetBanProbesResponseObject, error) {
	note(ctx, "enabled", in.Body.Enabled)
	_, err := s.Agent.BanProbes(agentCtx(ctx), ops.BanProbesIn{Enabled: in.Body.Enabled})
	return apigen.SetBanProbes204Response{}, err
}
