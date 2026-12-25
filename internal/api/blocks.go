package api

import (
	"context"
	"net/netip"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
)

func (s *Server) GetBlocks(ctx context.Context, _ apigen.GetBlocksRequestObject) (apigen.GetBlocksResponseObject, error) {
	b, err := jobs.ActiveBlocks(ctx, s.Store)
	list := func(v []string) []string { return append([]string{}, v...) }
	return apigen.GetBlocks200JSONResponse{
		Countries: list(b.Countries), Networks: list(b.Networks), Allow: list(b.Allow), Web: b.Web, Ranges: b.Ranges, AppliedAt: b.AppliedAt,
	}, err
}

func (s *Server) SetBlocks(ctx context.Context, in apigen.SetBlocksRequestObject) (apigen.SetBlocksResponseObject, error) {
	b := jobs.Blocks{Web: in.Body.Web}
	for _, c := range in.Body.Countries {
		c = strings.ToUpper(strings.TrimSpace(c))
		if validate.Country(c) != nil {
			return nil, badInput("countries", "%q isn't a country code.", c)
		}
		b.Countries = append(b.Countries, c)
	}
	var err error
	if b.Networks, err = blockedNetworks("networks", in.Body.Networks); err != nil {
		return nil, err
	}
	if b.Allow, err = blockedNetworks("allow", in.Body.Allow); err != nil {
		return nil, err
	}
	slices.Sort(b.Countries)
	b.Countries = slices.Compact(b.Countries)
	note(ctx, "countries", strings.Join(b.Countries, " "))
	note(ctx, "networks", len(b.Networks))
	note(ctx, "web", b.Web)
	ref, err := s.enqueue(ctx, jobs.BlocksSpec(b, callerAddress(from(ctx).client.IP)))
	return apigen.SetBlocks202JSONResponse(ref), err
}

// callerAddress is empty for somebody who comes through an SSH tunnel: their real address is unknown here.
func callerAddress(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.IsLoopback() {
		return ""
	}
	return a.Unmap().WithZone("").String()
}

func blockedNetworks(field string, in []string) ([]string, error) {
	var out []string
	for _, text := range in {
		network, err := cleanNetwork(text)
		if err != nil {
			return nil, badInput(field, "%q isn't an IP address or network such as 203.0.113.0/24.", text)
		}
		if strings.HasSuffix(network, "/0") {
			return nil, badInput(field, "%s is the whole internet.", text)
		}
		out = append(out, network)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
