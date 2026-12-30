package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/kernel"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/traffic"
)

// deps is what shared code of the jobs needs.
func (s *Server) deps() *jobs.Deps {
	return &jobs.Deps{Store: s.Store, Box: s.Box, Agent: s.Agent, Log: s.Log}
}

// monitor holds the one collector of the API. It samples only while someone watches.
type monitor struct {
	mu         sync.Mutex
	collector  *metrics.Collector
	options    metrics.Options
	discovered time.Time
	until      [slowest + 1]time.Time // by the seconds between two samples: how long somebody wants them
	sampled    time.Time
	running    bool
	buf        []byte
}

const (
	usual      = 2  // seconds between two live samples
	slowest    = 10 // the same, at most
	liveFor    = 30 * time.Second
	rediscover = time.Minute
)

// refresh looks for metrics again after changes and from time to time. Call it with the lock held.
func (m *monitor) refresh(ctx context.Context, s *Server, now time.Time, force bool) error {
	o, err := metrics.Load(ctx, s.Store)
	if err != nil {
		return err
	}
	if m.collector == nil {
		m.collector = metrics.New("")
		force = true
	}
	if force || !o.Equal(&m.options) || now.Sub(m.discovered) >= rediscover {
		m.collector.Discover(o)
		m.options, m.discovered = o, now
	}
	return nil
}

// catalog returns the metrics the caller may see. fresh looks for new devices, too.
func (s *Server) catalog(ctx context.Context, fresh bool) ([]metrics.Metric, error) {
	s.monitor.mu.Lock()
	defer s.monitor.mu.Unlock()
	if err := s.monitor.refresh(ctx, s, time.Now(), fresh); err != nil {
		return nil, err
	}
	p := who(ctx)
	return slices.DeleteFunc(s.monitor.collector.Catalog(), func(m metrics.Metric) bool {
		return m.SiteID != 0 && !p.CanSite(m.SiteID) || metrics.OfDevice(m.ID) && !p.AllSites()
	}), nil
}

func positive(v float64) *float32 {
	if v <= 0 {
		return nil
	}
	return new(float32(v))
}

func (s *Server) ListMetrics(ctx context.Context, in apigen.ListMetricsRequestObject) (apigen.ListMetricsResponseObject, error) {
	all, err := s.catalog(ctx, true)
	all = slices.DeleteFunc(all, func(m metrics.Metric) bool {
		return in.Params.Group != nil && string(*in.Params.Group) != m.Group || in.Params.Enabled != nil && *in.Params.Enabled != m.Enabled
	})
	return apigen.ListMetrics200JSONResponse(mapAll(all, func(m metrics.Metric) apigen.Metric {
		out := apigen.Metric{ID: m.ID, Group: apigen.MetricGroup(m.Group), Title: m.Title, Help: &m.Help, Unit: apigen.MetricUnit(m.Unit), Kind: "gauge", Max: positive(m.Max), Warn: positive(m.Warn), Enabled: m.Enabled, Default: m.Default}
		out.Virtual, out.Chart, out.ChartTitle = some(m.Virtual), some(m.Chart), some(m.ChartTitle)
		if m.Rate() {
			out.Kind = "rate"
		}
		return out
	})), err
}

// ownersOfMetrics tells whether the site or stack of a metric is still there. True for all other metrics.
func (s *Server) ownersOfMetrics(ctx context.Context) (func(id string) bool, error) {
	sites, err := s.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	stacks, err := s.Store.ListStacks(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, site := range sites {
		names["site."+site.Name] = true
	}
	for _, stack := range stacks {
		names["stack."+stack.Name] = true
	}
	return func(id string) bool {
		kind, rest, _ := strings.Cut(id, ".")
		name, _, _ := strings.Cut(rest, ".")
		return kind != "site" && kind != "stack" || names[kind+"."+name]
	}, nil
}

func (s *Server) SelectMetrics(ctx context.Context, in apigen.SelectMetricsRequestObject) (apigen.SelectMetricsResponseObject, error) {
	all, err := s.catalog(ctx, false)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, m := range all {
		known[m.ID] = true
	}
	before, err := metrics.Load(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	exists, err := s.ownersOfMetrics(ctx)
	if err != nil {
		return nil, err
	}
	var absent []string // selected before, but the device isn't there right now
	for _, id := range before.Selected {
		if !known[id] && exists(id) {
			absent = append(absent, id)
		}
	}
	chosen := []string{}
	for _, id := range in.Body.Enabled {
		if !known[id] && !slices.Contains(absent, id) {
			return nil, badInput("enabled", "This server has no metric called %q. Reload the page.", id)
		}
		chosen = append(chosen, id)
	}
	slices.Sort(chosen)
	chosen = slices.Compact(chosen)
	if len(chosen) > metrics.MaxEnabled {
		return nil, badInput("enabled", "Choose at most %d metrics.", metrics.MaxEnabled)
	}
	// The page can't show them, so nobody could deselect them. What finds no more room is dropped.
	for _, id := range absent {
		if len(chosen) < metrics.MaxEnabled && !slices.Contains(chosen, id) {
			chosen = append(chosen, id)
		}
	}
	slices.Sort(chosen)
	note(ctx, "count", len(chosen))
	return apigen.SelectMetrics204Response{}, metrics.Select(ctx, s.Store, chosen)
}

func (s *Server) GetServerTraffic(ctx context.Context, _ apigen.GetServerTrafficRequestObject) (apigen.GetServerTrafficResponseObject, error) {
	plan, err := metrics.LoadTrafficPlan(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	counted, err := metrics.LoadTrafficMonths(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	out := apigen.GetServerTraffic200JSONResponse{
		Plan: apigen.TrafficPlan{Enabled: plan.Enabled, LimitGb: plan.LimitGB, Received: plan.Received, StartDay: plan.StartDay},
	}
	slices.Reverse(counted.Months)
	if len(counted.Months) > 0 {
		out.Used = plan.Used(counted.Months[0])
	}
	raw, err := json.Marshal(append([]metrics.TrafficMonth{}, counted.Months...))
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(raw, &out.Months)
}

func (s *Server) SetServerTraffic(ctx context.Context, in apigen.SetServerTrafficRequestObject) (apigen.SetServerTrafficResponseObject, error) {
	plan := metrics.TrafficPlan{Enabled: in.Body.Enabled, LimitGB: in.Body.LimitGb, Received: in.Body.Received, StartDay: in.Body.StartDay}
	if plan.LimitGB < 0 || plan.LimitGB > 100_000_000 {
		return nil, badInput("limit_gb", "Enter up to 100000000 GB, or 0 for no limit.")
	}
	if plan.StartDay < 1 || plan.StartDay > 28 {
		return nil, badInput("start_day", "Choose a day from 1 to 28.")
	}
	note(ctx, "plan", plan)
	return apigen.SetServerTraffic204Response{}, metrics.SaveTrafficPlan(ctx, s.Store, plan)
}

func (s *Server) GetMetrics(ctx context.Context, in apigen.GetMetricsRequestObject) (apigen.GetMetricsResponseObject, error) {
	all, err := s.catalog(ctx, false)
	if err != nil {
		return nil, err
	}
	var wanted []string
	if in.Params.Ids != nil && *in.Params.Ids != "" {
		wanted = strings.Split(*in.Params.Ids, ",")
	}
	ids := []string{}
	for _, m := range all {
		if (wanted == nil && m.Enabled) || slices.Contains(wanted, m.ID) {
			ids = append(ids, m.ID)
		}
	}
	if len(wanted) > 0 && len(ids) == 0 {
		return nil, badInput("ids", "There is no such metric. The list of metrics has the names, such as cpu.used.")
	}
	hours := 24
	if in.Params.Hours != nil {
		hours = min(max(*in.Params.Hours, 1), 720)
	}
	h, err := metrics.History(ctx, s.Store, time.Now(), hours, ids)
	return apigen.GetMetrics200JSONResponse{Step: h.Step, At: h.At, Series: h.Values}, err
}

// WatchMetrics keeps one sampler running for all viewers. It ends by itself when nobody asks again.
func (s *Server) WatchMetrics(ctx context.Context, in apigen.WatchMetricsRequestObject) (apigen.WatchMetricsResponseObject, error) {
	every := usual
	if in.Params.Every != nil {
		every = min(max(*in.Params.Every, 1), slowest)
	}
	m := &s.monitor
	m.mu.Lock()
	defer m.mu.Unlock()
	m.until[every] = time.Now().Add(liveFor)
	if !m.running {
		m.running, m.sampled = true, time.Time{}
		if m.collector != nil {
			m.collector.Reset()
		}
		go s.sampleLive(context.WithoutCancel(ctx))
	}
	return apigen.WatchMetrics204Response{}, nil
}

func (s *Server) sampleLive(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for s.sampleOnce(ctx, time.Now()) {
		<-tick.C
	}
}

// pace is the shortest time between two samples that somebody wants now, 0 when nobody watches.
func (m *monitor) pace(now time.Time) time.Duration {
	for every, until := range m.until {
		if now.Before(until) {
			return time.Duration(every) * time.Second
		}
	}
	return 0
}

// sampleOnce sends a sample when one is due and reports whether someone still watches.
func (s *Server) sampleOnce(ctx context.Context, now time.Time) bool {
	m := &s.monitor
	m.mu.Lock()
	defer m.mu.Unlock()
	pace := m.pace(now)
	if pace == 0 {
		m.running = false
		return false
	}
	if now.Sub(m.sampled) < pace-time.Second/2 { // the clock never ticks exactly
		return true
	}
	m.sampled = now
	if err := m.refresh(ctx, s, now, false); err != nil {
		s.Log.Error("live metrics", "error", err)
		m.running = false
		return false
	}
	m.collector.Sample(now)
	s.broadcastSample(now, nil)
	for _, site := range m.options.Sites { // only people with access to a site get its values
		s.broadcastSample(now, &site.ID)
	}
	return true
}

// sampleEvent has the form the page expects. Broadcast encodes it at once, so values may be reused afterwards.
func sampleEvent(now time.Time, siteID *int64, values []byte) events.Event {
	return events.Event{Type: "metrics", SiteID: siteID, Data: struct {
		At     int64           `json:"at"`
		Values json.RawMessage `json:"values"`
	}{now.Unix(), values}}
}

func (s *Server) broadcastSample(now time.Time, siteID *int64) {
	m := &s.monitor
	m.buf = m.collector.AppendJSON(m.buf[:0], deref(siteID), false)
	if len(m.buf) <= len("{}") {
		return
	}
	if err := s.Hub.Broadcast(sampleEvent(now, siteID, m.buf)); err != nil {
		s.Log.Error("live metrics", "error", err)
	}
}

func (s *Server) GetDashboard(ctx context.Context, _ apigen.GetDashboardRequestObject) (apigen.GetDashboardResponseObject, error) {
	p := who(ctx)
	out := apigen.GetDashboard200JSONResponse{Alerts: []apigen.Alert{}, Jobs: []apigen.Job{}}
	sites, err := s.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	certificates := map[int64]bool{}
	for _, site := range sites {
		if site.State == "trashed" || !p.CanSite(site.ID) {
			continue
		}
		out.Sites++
		if site.State == "failed" {
			out.SitesFailed++
		}
		if site.CertificateID != nil {
			certificates[*site.CertificateID] = true
		}
	}
	if p.Customer != nil {
		account, err := s.customerOut(ctx, *p.Customer)
		if err != nil {
			return nil, err
		}
		out.Customer = &account
	}
	if err := s.countResources(ctx, &out, certificates); err != nil {
		return nil, err
	}
	if out.Alerts, err = s.visibleAlerts(ctx, true); err != nil {
		return nil, err
	}
	recent, err := s.visibleJobs(ctx, db.ListJobsParams{})
	if err != nil {
		return nil, err
	}
	for _, j := range recent[:min(len(recent), 8)] {
		out.Jobs = append(out.Jobs, s.jobFor(ctx, j))
	}
	if out.LastVisit, err = s.lastVisit(ctx, time.Now()); err != nil {
		return nil, err
	}
	if p.Customer == nil {
		out.Now, err = s.latestValues(ctx)
	}
	return out, err
}

const (
	visitEnds  = time.Hour       // without a look at the overview
	visitNoted = 5 * time.Minute // not with every look
)

// lastVisit is nil on the first visit, for those who may not read the audit log, and for programs.
func (s *Server) lastVisit(ctx context.Context, now time.Time) (*apigen.LastVisit, error) {
	p := who(ctx)
	if p.Session == nil || !s.may(ctx, "ListAudit") {
		return nil, nil
	}
	v, err := s.Store.GetVisit(ctx, p.User.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	since := now.Sub(time.Unix(v.SeenAt, 0))
	if v.SeenAt != 0 && since > visitEnds {
		v.BeforeAt = v.SeenAt
	}
	if since > visitNoted {
		if err := s.Store.SetVisit(ctx, db.SetVisitParams{UserID: p.User.ID, SeenAt: now.Unix(), BeforeAt: v.BeforeAt}); err != nil {
			return nil, err
		}
	}
	if v.BeforeAt == 0 {
		return nil, nil
	}
	failed, err := s.Store.CountFailedSignIns(ctx, v.BeforeAt)
	return &apigen.LastVisit{At: v.BeforeAt, FailedSignIns: int(failed)}, err
}

func (s *Server) countResources(ctx context.Context, out *apigen.GetDashboard200JSONResponse, siteCertificates map[int64]bool) error {
	p := who(ctx)
	certificates, err := s.Store.ListCertificates(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, c := range certificates {
		if jobs.RunsOutSoon(c, now, 14*24*time.Hour) && (p.AllSites() || siteCertificates[c.ID]) {
			out.CertificatesExpiring++
		}
	}
	databases, err := s.Store.DashboardDatabases(ctx)
	if err != nil {
		return err
	}
	for _, siteID := range databases {
		if p.AllSites() || (siteID != nil && p.CanSite(*siteID)) {
			out.Databases++
		}
	}
	if !p.AllSites() { // the rest is about the server
		return nil
	}
	stacks, err := s.Store.DashboardStacks(ctx)
	if err != nil {
		return err
	}
	updates, err := jobs.PendingUpdates(ctx, s.Store)
	if err != nil {
		return err
	}
	out.Stacks, out.Updates, out.SecurityUpdates = int(stacks), updates.All, updates.Security
	if err := s.countStackStates(ctx, out); err != nil {
		return err
	}
	out.RebootRequired = kernel.RestartNeeded()
	return nil
}

// countStackStates counts those that run and those that failed or keep crashing.
func (s *Server) countStackStates(ctx context.Context, out *apigen.GetDashboard200JSONResponse) error {
	stacks, err := s.Store.ListStacks(ctx)
	if err != nil {
		return err
	}
	alerts, err := s.Store.ListAlerts(ctx, 1)
	if err != nil {
		return err
	}
	crashing := map[string]bool{}
	for _, a := range alerts {
		if a.ResolvedAt == 0 {
			crashing[a.Key] = true
		}
	}
	running, troubled := 0, 0
	for _, stack := range stacks {
		switch {
		case stack.State == jobs.StackFailed, crashing[jobs.StackHealthKey(stack.ID)]:
			troubled++
		case stack.State == jobs.StackActive:
			running++
		}
	}
	out.StacksRunning, out.StacksTroubled = &running, &troubled
	return nil
}

// latestValues returns the last recorded row, unless recording has stopped.
func (s *Server) latestValues(ctx context.Context) (*map[string]float32, error) {
	rows, err := s.Store.LatestSample(ctx, time.Now().Add(-5*time.Minute).Unix())
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	all, err := s.catalog(ctx, false)
	if err != nil {
		return nil, err
	}
	recorded, visible := fromJSON[map[string]float32](rows[0].Sample), map[string]float32{}
	for _, m := range all {
		if v, ok := recorded[m.ID]; ok {
			visible[m.ID] = v
		}
	}
	return &visible, nil
}

func (s *Server) trafficSince(ctx context.Context, siteID int64, hours int, onlyPaths bool) (apigen.Traffic, error) {
	since := time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
	var rows []db.SiteTraffic
	if !onlyPaths {
		var err error
		if rows, err = s.Store.SiteTraffic(ctx, db.SiteTrafficParams{SiteID: siteID, Hour: since}); err != nil {
			return apigen.Traffic{}, err
		}
	}
	paths, err := s.Store.SiteTopPaths(ctx, db.SiteTopPathsParams{SiteID: siteID, Day: since / 86400 * 86400})
	return apigen.Traffic{
		Hours: mapAll(rows, func(h db.SiteTraffic) apigen.TrafficHour {
			return apigen.TrafficHour{
				Hour: h.Hour, Requests: h.Requests, Visitors: h.Visitors, Bytes: h.Bytes, S2Xx: h.S2xx, S3Xx: h.S3xx, S4Xx: h.S4xx, S5Xx: h.S5xx, AvgMs: int(h.MsTotal / max(h.Requests, 1)),
			}
		}),
		TopPaths: mapAll(paths, func(p db.SiteTopPathsRow) apigen.TopPath {
			return apigen.TopPath{Path: p.Path, Requests: p.Requests, Errors: p.Errors}
		}),
	}, err
}

func (s *Server) GetSiteTraffic(ctx context.Context, in apigen.GetSiteTrafficRequestObject) (apigen.GetSiteTrafficResponseObject, error) {
	hours := 24
	if in.Params.Hours != nil {
		hours = min(max(*in.Params.Hours, 1), 2160)
	}
	out, err := s.trafficSince(ctx, in.SiteID, hours, deref(in.Params.OnlyPaths))
	return apigen.GetSiteTraffic200JSONResponse(out), err
}

// requestSteps picks the steps to read and how many seconds a point of the graph covers: at most about 600 points.
func requestSteps(hours int) (step, width int64) {
	switch {
	case hours <= int(traffic.FineFor.Hours()):
		return traffic.Fine, traffic.Fine
	case hours <= 7*24:
		return traffic.Coarse, traffic.Coarse
	case hours <= 30*24:
		return traffic.Coarse, 2 * 3600
	default:
		return traffic.Coarse, 6 * 3600
	}
}

func (s *Server) GetSiteRequests(ctx context.Context, in apigen.GetSiteRequestsRequestObject) (apigen.GetSiteRequestsResponseObject, error) {
	hours := 24
	if in.Params.Hours != nil {
		hours = min(max(*in.Params.Hours, 1), 2160)
	}
	step, width := requestSteps(hours)
	now := time.Now().Unix()
	since := (now - int64(hours)*3600) / width * width
	points, err := s.Store.SiteRequests(ctx, db.SiteRequestsParams{Width: width, SiteID: in.SiteID, Step: step, Since: since, Domain: in.Params.Domain})
	if err != nil {
		return nil, err
	}
	domains, err := s.Store.RequestsByDomain(ctx, db.RequestsByDomainParams{SiteID: in.SiteID, Step: step, Since: since})
	return apigen.GetSiteRequests200JSONResponse{
		Step: width, Since: since, Until: now,
		Points: mapAll(points, func(p db.SiteRequestsRow) apigen.RequestPoint {
			return apigen.RequestPoint{At: p.Start, Requests: p.Requests, Bytes: p.Bytes, S2Xx: p.S2xx, S3Xx: p.S3xx, S4Xx: p.S4xx, S5Xx: p.S5xx, AvgMs: int(p.MsTotal / max(p.Requests, 1))}
		}),
		Domains: mapAll(domains, func(d db.RequestsByDomainRow) apigen.DomainRequests {
			return apigen.DomainRequests{Domain: d.Domain, Requests: d.Requests, Bytes: d.Bytes, S4Xx: d.S4xx, S5Xx: d.S5xx, AvgMs: int(d.MsTotal / max(d.Requests, 1))}
		}),
	}, err
}

const processInterval = 500 * time.Millisecond

func (s *Server) ListProcesses(ctx context.Context, _ apigen.ListProcessesRequestObject) (apigen.ListProcessesResponseObject, error) {
	list, err := metrics.TopProcesses(ctx, "", processInterval)
	subuid := readSubUIDs()
	return apigen.ListProcesses200JSONResponse(mapAll(list, func(p metrics.Process) apigen.Process { return processOut(p, subuid) })), err
}

// ListPorts names the user a port belongs to, because only root may see the process itself.
func (s *Server) ListPorts(context.Context, apigen.ListPortsRequestObject) (apigen.ListPortsResponseObject, error) {
	return apigen.ListPorts200JSONResponse(mapAll(metrics.Listeners(""), func(l metrics.Listener) apigen.Listener {
		return apigen.Listener{Port: l.Port, Protocol: l.Protocol, Address: l.Address, Process: l.Owner}
	})), nil
}

func alertOut(a db.Alert) apigen.Alert {
	return apigen.Alert{ID: a.ID, Severity: apigen.AlertSeverity(a.Severity), Title: a.Title, Detail: a.Detail, OpenedAt: a.OpenedAt, ResolvedAt: a.ResolvedAt, SiteID: a.SiteID}
}

// visibleAlerts: alerts of a site follow access to it, those of the server are for admins.
func (s *Server) visibleAlerts(ctx context.Context, open bool) ([]apigen.Alert, error) {
	rows, err := s.Store.ListAlerts(ctx, flag(open))
	p := who(ctx)
	own := []string{auth.GuessAlertKey(p.User.ID), jobs.NewBrowserKey(p.User.ID)}
	rows = slices.DeleteFunc(rows, func(a db.Alert) bool {
		return (p.Restricted() || !slices.Contains(own, a.Key)) && !p.AllSites() && (a.SiteID == nil || !p.CanSite(*a.SiteID))
	})
	if err != nil {
		return nil, err
	}
	read, err := s.Store.ListAlertReads(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	pages := alertPages{s: s}
	out := make([]apigen.Alert, 0, len(rows))
	for _, a := range rows {
		alert := alertOut(a)
		alert.Read = slices.Contains(read, a.ID)
		page, err := pages.of(ctx, a)
		if err != nil {
			return nil, err
		}
		alert.Page = some(page)
		out = append(out, alert)
	}
	return out, nil
}

func (s *Server) ListAlerts(ctx context.Context, in apigen.ListAlertsRequestObject) (apigen.ListAlertsResponseObject, error) {
	out, err := s.visibleAlerts(ctx, deref(in.Params.Open))
	return apigen.ListAlerts200JSONResponse(out), err
}

// ReadAlerts leaves out what the caller can't see, and says nothing about it.
func (s *Server) ReadAlerts(ctx context.Context, in apigen.ReadAlertsRequestObject) (apigen.ReadAlertsResponseObject, error) {
	alerts, err := s.visibleAlerts(ctx, false)
	if err != nil {
		return nil, err
	}
	return apigen.ReadAlerts204Response{}, s.Store.Tx(ctx, func(q *db.Queries) error {
		for _, a := range alerts {
			if a.Read || !slices.Contains(in.Body.Ids, a.ID) {
				continue
			}
			if err := q.ReadAlert(ctx, db.ReadAlertParams{AlertID: a.ID, UserID: who(ctx).User.ID}); err != nil {
				return err
			}
		}
		return nil
	})
}
