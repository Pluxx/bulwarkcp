package api

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

func (s *Server) GetBlocks(ctx context.Context, _ apigen.GetBlocksRequestObject) (apigen.GetBlocksResponseObject, error) {
	b, err := jobs.ActiveBlocks(ctx, s.Store)
	list := func(v []string) []string { return append([]string{}, v...) }
	return apigen.GetBlocks200JSONResponse{
		Countries: list(b.Countries), Networks: list(b.Networks), Allow: list(b.Allow), Web: b.Web, Ranges: b.Ranges, AppliedAt: b.AppliedAt,
	}, err
}

func (s *Server) SetBlocks(ctx context.Context, in apigen.SetBlocksRequestObject) (apigen.SetBlocksResponseObject, error) {
	b, err := cleanBlocks(*in.Body)
	if err != nil {
		return nil, err
	}
	note(ctx, "countries", strings.Join(b.Countries, " "))
	note(ctx, "networks", len(b.Networks))
	note(ctx, "web", b.Web)
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		if err := blocksSettled(ctx, q); err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.BlocksSpec(b, callerAddress(from(ctx).client.IP)))
	})
	return apigen.SetBlocks202JSONResponse(ref), err
}

// blocksSettled refuses a second change while one is on its way: its form still shows the list from before and would undo the first.
// A delayed job only brings back what is stored, and gives way to a change.
func blocksSettled(ctx context.Context, q *db.Queries) error {
	for _, state := range []string{"queued", "running"} {
		list, err := q.ListJobs(ctx, db.ListJobsParams{State: &state})
		if err != nil {
			return err
		}
		if slices.ContainsFunc(list, func(j db.Job) bool { return j.Kind == "firewall.block" && j.RunAfter <= time.Now().Unix() }) {
			return problem(http.StatusConflict, "conflict", "Another change of the blocked networks is still being loaded. Wait for its end, then open this again.")
		}
	}
	return nil
}

func cleanBlocks(in apigen.BlocksInput) (b jobs.Blocks, err error) {
	b.Web = in.Web
	for _, c := range in.Countries {
		c = strings.ToUpper(strings.TrimSpace(c))
		if validate.Country(c) != nil {
			return b, badInput("countries", "%q isn't a country code.", c)
		}
		b.Countries = append(b.Countries, c)
	}
	if b.Networks, err = blockedNetworks("networks", in.Networks); err != nil {
		return b, err
	}
	if b.Allow, err = blockedNetworks("allow", in.Allow); err != nil {
		return b, err
	}
	slices.Sort(b.Countries)
	b.Countries = slices.Compact(b.Countries)
	return b, nil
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
