package api

import (
	"context"
	"encoding/json"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

type dayCount struct{ requests, errors int64 }

// trafficToday sums the last 24 hours per site; empty while the traffic feature is off.
func (s *Server) trafficToday(ctx context.Context) (map[int64]dayCount, error) {
	out := map[int64]dayCount{}
	if !features.Enabled(ctx, s.Store, "traffic") {
		return out, nil
	}
	rows, err := s.Store.TrafficTotals(ctx, time.Now().Add(-24*time.Hour).Unix())
	for _, r := range rows {
		out[r.SiteID] = dayCount{r.Requests, r.Errors}
	}
	return out, err
}

func certificateOut(c db.Certificate, sites []string) apigen.Certificate {
	if sites == nil {
		sites = []string{}
	}
	domains := []string{}
	_ = json.Unmarshal([]byte(c.Domains), &domains)
	return apigen.Certificate{
		ID: c.ID, Name: c.Name, Domains: domains, Kind: apigen.CertificateKind(c.Kind), Challenge: apigen.CertificateChallenge(c.Challenge),
		State: apigen.CertificateState(c.State), Issuer: c.Issuer, NotAfter: c.NotAfter, RenewAt: c.RenewAt, LastError: c.LastError, Sites: sites, DNSAccountID: c.DnsAccountID,
	}
}
