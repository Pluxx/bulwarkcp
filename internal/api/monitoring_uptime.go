package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/netguard"
	"bulwarkcp/internal/store/db"
)

const (
	maxUptimeChecks  = 100
	maxUptimePerSite = 10 // else one site could use up the checks of all

	defaultUptimeInterval = 300 // seconds
)

func maySeeUptime(p *auth.Principal, c db.UptimeCheck) bool {
	return p.AllSites() || (c.SiteID != nil && p.CanSite(*c.SiteID))
}

func (s *Server) ListUptime(ctx context.Context, in apigen.ListUptimeRequestObject) (apigen.ListUptimeResponseObject, error) {
	rows, err := s.Store.ListUptimeChecks(ctx)
	out := apigen.ListUptime200JSONResponse{}
	for _, c := range rows {
		if !maySeeUptime(who(ctx), c) || (in.Params.SiteID != nil && deref(c.SiteID) != *in.Params.SiteID) {
			continue
		}
		out = append(out, uptimeOut(c))
	}
	return out, err
}

// checkUptimeInput returns the cleaned address. The worker checks again where it really leads.
func (s *Server) checkUptimeInput(ctx context.Context, in *apigen.UptimeInput) (string, error) {
	p := who(ctx)
	switch {
	case in.SiteID == nil && !p.AllSites():
		return "", badInput("site_id", "Choose the site this check belongs to.")
	case in.SiteID != nil:
		if !p.CanSite(*in.SiteID) {
			return "", badInput("site_id", "Choose one of your sites.")
		}
		if _, err := s.site(ctx, *in.SiteID, false); err != nil {
			return "", badInput("site_id", "Choose one of your sites.")
		}
	}
	u, err := url.Parse(strings.TrimSpace(in.URL))
	if err != nil {
		return "", badInput("url", "Enter a full address that starts with https:// or http://.")
	}
	if err := netguard.CheckURL(u); err != nil {
		return "", badInput("url", "%s", sentence(err))
	}
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		return "", badInput("url", "Uptime checks work on ports 80 and 443 only.")
	}
	if len(in.URL) > 1000 || len(in.Keyword) > 200 {
		return "", badInput("url", "The address or the text to look for is too long.")
	}
	if in.IntervalS < 60 || in.IntervalS > 86400 {
		return "", badInput("interval_s", "Choose an interval between one minute and one day.")
	}
	u.Fragment = ""
	return u.String(), nil
}

// uptimeRoom refuses one check too many. except is the check that is being changed, or 0.
func uptimeRoom(ctx context.Context, q *db.Queries, except int64, siteID *int64) error {
	rows, err := q.ListUptimeChecks(ctx)
	if err != nil {
		return err
	}
	all, ofSite := 0, 0
	for _, c := range rows {
		if c.ID == except {
			continue
		}
		all++
		if siteID != nil && c.SiteID != nil && *c.SiteID == *siteID {
			ofSite++
		}
	}
	switch {
	case all >= maxUptimeChecks:
		return problem(http.StatusConflict, "limit", "There are %d uptime checks already, which is the maximum. Delete one first.", maxUptimeChecks)
	case ofSite >= maxUptimePerSite:
		return problem(http.StatusConflict, "limit", "This site has %d uptime checks already, which is the maximum. Delete one first.", maxUptimePerSite)
	}
	return nil
}

func (s *Server) CreateUptime(ctx context.Context, in apigen.CreateUptimeRequestObject) (apigen.CreateUptimeResponseObject, error) {
	address, err := s.checkUptimeInput(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	from(ctx).siteID = in.Body.SiteID
	var id int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := uptimeRoom(ctx, q, 0, in.Body.SiteID); err != nil {
			return err
		}
		id, err = q.CreateUptimeCheck(ctx, db.CreateUptimeCheckParams{SiteID: in.Body.SiteID, Url: address, Keyword: in.Body.Keyword, IntervalS: int64(in.Body.IntervalS), Enabled: flag(in.Body.Enabled)})
		return err
	})
	return apigen.CreateUptime200JSONResponse{ID: id}, err
}

func (s *Server) uptimeCheck(ctx context.Context, id int64) (db.UptimeCheck, error) {
	c, err := s.Store.GetUptimeCheck(ctx, id)
	if err != nil {
		return c, notFoundOr(err)
	}
	if !maySeeUptime(who(ctx), c) {
		return c, errNotFound
	}
	from(ctx).siteID = c.SiteID
	return c, nil
}

func (s *Server) UpdateUptime(ctx context.Context, in apigen.UpdateUptimeRequestObject) (apigen.UpdateUptimeResponseObject, error) {
	c, err := s.uptimeCheck(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	address, err := s.checkUptimeInput(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if deref(c.SiteID) != deref(in.Body.SiteID) {
			if err := uptimeRoom(ctx, q, c.ID, in.Body.SiteID); err != nil {
				return err
			}
		}
		return q.UpdateUptimeCheck(ctx, db.UpdateUptimeCheckParams{SiteID: in.Body.SiteID, Url: address, Keyword: in.Body.Keyword, IntervalS: int64(in.Body.IntervalS), Enabled: flag(in.Body.Enabled), ID: c.ID})
	})
	if err != nil {
		return nil, err
	}
	return apigen.UpdateUptime204Response{}, jobs.ClearAlert(ctx, s.deps(), jobs.UptimeKey(c.ID))
}

func (s *Server) DeleteUptime(ctx context.Context, in apigen.DeleteUptimeRequestObject) (apigen.DeleteUptimeResponseObject, error) {
	c, err := s.uptimeCheck(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if err := s.Store.DeleteUptimeCheck(ctx, c.ID); err != nil {
		return nil, err
	}
	return apigen.DeleteUptime204Response{}, jobs.ClearAlert(ctx, s.deps(), jobs.UptimeKey(c.ID))
}
