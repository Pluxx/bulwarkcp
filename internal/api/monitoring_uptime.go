package api

import (
	"cmp"
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/validate"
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
	defaultWarnDays       = 14
	maxWarnDays           = 90
	maxFileAge            = 10 * 365 * 24 * 60 // minutes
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
	if err != nil {
		return out, err
	}
	return out, s.addAvailability(ctx, out)
}

// uptimeInput returns what is stored. The worker checks again where an address really leads.
func (s *Server) uptimeInput(ctx context.Context, in *apigen.UptimeInput) (c db.CreateUptimeCheckParams, err error) {
	if err := s.checkUptimeSite(ctx, in.SiteID); err != nil {
		return c, err
	}
	if len(in.URL) > 1000 || len(in.Keyword) > 200 {
		return c, badInput("url", "The address or the text to look for is too long.")
	}
	if in.IntervalS < 60 || in.IntervalS > 86400 {
		return c, badInput("interval_s", "Choose an interval between one minute and one day.")
	}
	c = db.CreateUptimeCheckParams{SiteID: in.SiteID, Kind: jobs.UptimeHTTP, AlertAfter: jobs.DefaultAlertAfter, IntervalS: int64(in.IntervalS), Enabled: flag(in.Enabled)}
	if in.Kind != nil {
		c.Kind = string(*in.Kind)
	}
	if in.AlertAfter != nil {
		c.AlertAfter = int64(*in.AlertAfter)
	}
	if c.AlertAfter < 1 || c.AlertAfter > 10 {
		return c, badInput("alert_after", "Choose between 1 and 10 failures.")
	}
	target := strings.TrimSpace(in.URL)
	options := jobs.UptimeOptions{}
	switch c.Kind {
	case jobs.UptimeHTTP:
		c.Keyword = in.Keyword
		c.Url, err = uptimeAddress(target)
	case jobs.UptimeTCP:
		options.OwnPorts = who(ctx).AllSites()
		c.Url, err = uptimePort(target, "")
	case jobs.UptimeCertificate:
		options.OwnPorts, options.WarnDays = who(ctx).AllSites(), defaultWarnDays
		if in.Options != nil && in.Options.WarnDays != nil {
			options.WarnDays = *in.Options.WarnDays
		}
		if options.WarnDays < 1 || options.WarnDays > maxWarnDays {
			return c, badInput("options", "Choose between 1 and %d days before the end.", maxWarnDays)
		}
		c.Url, err = uptimePort(target, "443")
	case jobs.UptimeFile:
		c.Url = target
		options, err = uptimeFile(in, target)
	default:
		err = badInput("kind", "Choose what to check: http, tcp, certificate or file.")
	}
	c.Options = toJSON(options)
	if note(ctx, "kind", c.Kind); c.Kind != jobs.UptimeHTTP { // the address of a page may hold a token
		note(ctx, "target", c.Url)
	}
	return c, err
}

func (s *Server) checkUptimeSite(ctx context.Context, siteID *int64) error {
	p := who(ctx)
	if siteID == nil {
		if !p.AllSites() {
			return badInput("site_id", "Choose the site this check belongs to.")
		}
		return nil
	}
	if !p.CanSite(*siteID) {
		return badInput("site_id", "Choose one of your sites.")
	}
	if _, err := s.site(ctx, *siteID, false); err != nil {
		return badInput("site_id", "Choose one of your sites.")
	}
	return nil
}

func uptimeAddress(target string) (string, error) {
	u, err := url.Parse(target)
	if err != nil {
		return "", badInput("url", "Enter a full address that starts with https:// or http://.")
	}
	if err := netguard.CheckURL(u); err != nil {
		return "", badInput("url", "%s", sentence(err))
	}
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		return "", badInput("url", "Uptime checks of a page work on ports 80 and 443 only. Check another port as tcp.")
	}
	host := strings.ToLower(u.Hostname()) // it is the subject of the alert
	if _, err := netip.ParseAddr(host); err != nil && validate.Domain(host) != nil || strings.HasPrefix(host, "*") {
		return "", badInput("url", "Enter a full address that starts with https:// or http://.")
	}
	u.Host, u.Fragment = strings.ToLower(u.Host), ""
	return u.String(), nil
}

// uptimePort returns host:port. Without fallback, the port has to be given.
func uptimePort(target, fallback string) (string, error) {
	host, port, err := net.SplitHostPort(target)
	if err != nil && fallback != "" { // no port
		host, port = strings.TrimSuffix(strings.TrimPrefix(target, "["), "]"), fallback
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return "", badInput("url", "Enter a name and a port, such as example.com:%s.", cmp.Or(fallback, "25565"))
	}
	host = strings.ToLower(host)
	ip, err := netip.ParseAddr(host)
	switch {
	case err == nil && !netguard.Public(ip):
		return "", badInput("url", "%s", sentence(netguard.ErrBlocked))
	case err == nil:
		host = ip.Unmap().WithZone("").String()
	case validate.Domain(host) != nil || strings.HasPrefix(host, "*"):
		return "", badInput("url", "Enter a name such as example.com, without https:// and without a path.")
	}
	return net.JoinHostPort(host, strconv.FormatUint(number, 10)), nil
}

func uptimeFile(in *apigen.UptimeInput, target string) (jobs.UptimeOptions, error) {
	if in.SiteID == nil {
		return jobs.UptimeOptions{}, badInput("site_id", "Choose the site this file belongs to.")
	}
	if err := entryPath("url", target); err != nil {
		return jobs.UptimeOptions{}, err
	}
	o := deref(in.Options)
	out := jobs.UptimeOptions{MaxAgeMinutes: deref(o.MaxAgeMinutes), MaxBytes: deref(o.MaxBytes), MinBytes: deref(o.MinBytes)}
	switch {
	case out.MaxAgeMinutes < 0 || out.MaxAgeMinutes > maxFileAge:
		return out, badInput("options", "Choose an age between one minute and ten years.")
	case out.MinBytes < 0 || out.MaxBytes < 0:
		return out, badInput("options", "A size can't be negative.")
	case out.MaxBytes > 0 && out.MinBytes > out.MaxBytes:
		return out, badInput("options", "The smallest size is larger than the largest one.")
	}
	return out, nil
}

func uptimeOptionsOut(c db.UptimeCheck) *apigen.UptimeOptions {
	o := fromJSON[jobs.UptimeOptions](c.Options)
	switch c.Kind {
	case jobs.UptimeCertificate:
		return &apigen.UptimeOptions{WarnDays: &o.WarnDays}
	case jobs.UptimeFile:
		return &apigen.UptimeOptions{MaxAgeMinutes: some(o.MaxAgeMinutes), MaxBytes: some(o.MaxBytes), MinBytes: some(o.MinBytes)}
	}
	return nil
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
	row, err := s.uptimeInput(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	from(ctx).siteID = in.Body.SiteID
	var id int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if err := uptimeRoom(ctx, q, 0, in.Body.SiteID); err != nil {
			return err
		}
		id, err = q.CreateUptimeCheck(ctx, row)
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
	row, err := s.uptimeInput(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if deref(c.SiteID) != deref(in.Body.SiteID) {
			if err := uptimeRoom(ctx, q, c.ID, in.Body.SiteID); err != nil {
				return err
			}
		}
		if err := jobs.StopWatching(ctx, q, c.ID, c.CheckedAt); err != nil {
			return err
		}
		return q.UpdateUptimeCheck(ctx, db.UpdateUptimeCheckParams{SiteID: row.SiteID, Kind: row.Kind, Url: row.Url, Keyword: row.Keyword, Options: row.Options, AlertAfter: row.AlertAfter,
			IntervalS: row.IntervalS, Enabled: row.Enabled, ID: c.ID})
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
