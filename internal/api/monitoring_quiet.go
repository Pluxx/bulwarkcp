package api

import (
	"context"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/store/db"
)

func (s *Server) GetAlertMutes(ctx context.Context, _ apigen.GetAlertMutesRequestObject) (apigen.GetAlertMutesResponseObject, error) {
	rows, err := s.Store.ListMutes(ctx, time.Now().Unix())
	out := apigen.GetAlertMutes200JSONResponse{Sites: []apigen.SiteMute{}}
	for _, m := range rows {
		switch {
		case m.SiteID == nil:
			out.Until = m.Until
		case who(ctx).CanSite(*m.SiteID):
			out.Sites = append(out.Sites, apigen.SiteMute{SiteID: *m.SiteID, Until: m.Until})
		}
	}
	return out, err
}

func (s *Server) mute(ctx context.Context, siteID *int64, hours apigen.AlertMuteInputHours) error {
	if !hours.Valid() {
		return badInput("hours", "Choose 1, 8 or 24 hours, or 0 to end the mute.")
	}
	note(ctx, "hours", int(hours))
	return s.Store.Tx(ctx, func(q *db.Queries) error {
		return jobs.SetMute(ctx, q, siteID, int(hours), time.Now())
	})
}

func (s *Server) SetAlertMute(ctx context.Context, in apigen.SetAlertMuteRequestObject) (apigen.SetAlertMuteResponseObject, error) {
	return apigen.SetAlertMute204Response{}, s.mute(ctx, nil, in.Body.Hours)
}

func (s *Server) SetSiteAlertMute(ctx context.Context, in apigen.SetSiteAlertMuteRequestObject) (apigen.SetSiteAlertMuteResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	return apigen.SetSiteAlertMute204Response{}, s.mute(ctx, &site.ID, in.Body.Hours)
}

func (s *Server) GetDiskForecast(ctx context.Context, _ apigen.GetDiskForecastRequestObject) (apigen.GetDiskForecastResponseObject, error) {
	found, err := metrics.DiskForecasts(ctx, s.Store, time.Now())
	out := apigen.GetDiskForecast200JSONResponse{}
	for _, f := range found {
		out = append(out, apigen.DiskForecast{Mount: jobs.MountPath(f.Mount), UsedPercent: float32(f.Used), Days: float32(f.Days)})
	}
	return out, err
}

func (s *Server) GetDomainExpiry(ctx context.Context, _ apigen.GetDomainExpiryRequestObject) (apigen.GetDomainExpiryResponseObject, error) {
	on, err := s.Store.Setting(ctx, jobs.SettingDomainExpiry)
	out := apigen.GetDomainExpiry200JSONResponse{Enabled: on == "1", Domains: []apigen.DomainRegistration{}}
	if err != nil || !out.Enabled {
		return out, err
	}
	rows, err := s.Store.ListDomainExpiry(ctx)
	for _, r := range rows {
		out.Domains = append(out.Domains, apigen.DomainRegistration{Domain: r.Domain, ExpiresAt: r.ExpiresAt, CheckedAt: r.CheckedAt})
	}
	return out, err
}

// SetDomainExpiry only stores the choice. The worker looks up, and forgets everything once it is off.
func (s *Server) SetDomainExpiry(ctx context.Context, in apigen.SetDomainExpiryRequestObject) (apigen.SetDomainExpiryResponseObject, error) {
	note(ctx, "enabled", in.Body.Enabled)
	return apigen.SetDomainExpiry204Response{}, s.Store.SetSetting(ctx, db.SetSettingParams{Key: jobs.SettingDomainExpiry, Value: itoa(int(flag(in.Body.Enabled)))})
}

// availability counts the watched time of the last 30 days, see jobs.Availability.
func availability(periods []db.UptimePeriod, outages []db.UptimeOutage, now time.Time) (*float32, int64) {
	percent, since := jobs.Availability(periods, outages, now.Add(-jobs.AvailabilityWindow).Unix(), now.Unix())
	if since == 0 {
		return nil, 0
	}
	return new(float32(percent)), since
}

func (s *Server) GetUptimeHistory(ctx context.Context, in apigen.GetUptimeHistoryRequestObject) (apigen.GetUptimeHistoryResponseObject, error) {
	c, err := s.uptimeCheck(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	periods, err := s.Store.CheckPeriods(ctx, db.CheckPeriodsParams{CheckID: c.ID, Since: now.Add(-jobs.AvailabilityWindow).Unix()})
	if err != nil {
		return nil, err
	}
	outages, err := s.Store.CheckOutages(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.GetUptimeHistory200JSONResponse{Outages: []apigen.Outage{}}
	out.Availability, out.Since = availability(periods, outages, now)
	for _, o := range outages {
		out.Outages = append(out.Outages, apigen.Outage{StartedAt: o.StartedAt, EndedAt: o.EndedAt, Reason: o.Reason})
	}
	return out, nil
}

// addAvailability fills in what the list shows, with two queries for all checks.
func (s *Server) addAvailability(ctx context.Context, checks []apigen.UptimeCheck) error {
	now := time.Now()
	since := now.Add(-jobs.AvailabilityWindow).Unix()
	periods, err := s.Store.PeriodsSince(ctx, since)
	if err != nil {
		return err
	}
	outages, err := s.Store.OutagesSince(ctx, since)
	if err != nil {
		return err
	}
	ownPeriods, ownOutages := map[int64][]db.UptimePeriod{}, map[int64][]db.UptimeOutage{}
	for _, p := range periods {
		ownPeriods[p.CheckID] = append(ownPeriods[p.CheckID], p)
	}
	for _, o := range outages {
		ownOutages[o.CheckID] = append(ownOutages[o.CheckID], o)
	}
	for i := range checks {
		percent, from := availability(ownPeriods[checks[i].ID], ownOutages[checks[i].ID], now)
		checks[i].Availability, checks[i].WatchedSince = percent, some(from)
	}
	return nil
}
