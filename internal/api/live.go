package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/metrics"
	"bulwarkcp/internal/store/db"
)

// eventStream writes server-sent events until the client leaves.
type eventStream struct {
	ctx  context.Context
	s    *Server
	last string
}

const heartbeat = 25 * time.Second

func mayReceive(p *auth.Principal, e db.Event) bool {
	if e.Type == "job.log" {
		var line struct {
			Only   *int64 `json:"only"`
			Review bool   `json:"review"`
		}
		if json.Unmarshal([]byte(e.Data), &line) != nil || line.Only != nil && !ownsDriveLog(p, line.Only) || line.Review && !administratorInBrowser(p) {
			return false
		}
	}
	if e.AdminOnly != 0 && !p.Role().Has(auth.RoleAdmin) {
		return false
	}
	if e.SiteID == nil {
		return p.Customer == nil
	}
	return p.CanSite(*e.SiteID)
}

func (st eventStream) VisitStreamEventsResponse(w http.ResponseWriter) error {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	_ = rc.SetReadDeadline(time.Time{}) // else the server ends the stream after its read timeout
	defer st.s.streams.leave(who(st.ctx).User.ID)
	ch, leave := st.s.Hub.Subscribe()
	defer leave()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	p := who(st.ctx)
	after, _ := strconv.ParseInt(st.last, 10, 64)
	if after > 0 {
		if err := st.replay(w, p, &after); err != nil {
			return nil //nolint:nilerr // the client is gone or reconnects
		}
	}
	if _, err := fmt.Fprint(w, "retry: 3000\n\n"); err != nil || rc.Flush() != nil {
		return nil
	}
	var checked time.Time
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-st.ctx.Done():
			return nil
		case e, ok := <-ch:
			if !ok { // too slow: the browser reconnects and reloads
				_, _ = fmt.Fprint(w, "event: message\ndata: {\"type\":\"resync\"}\n\n")
				_ = rc.Flush()
				return nil
			}
			if p.Customer != nil && e.SiteID != nil && !p.CanSite(*e.SiteID) && time.Since(checked) > 2*time.Second { // perhaps a site they have just created
				checked = time.Now()
				if fresh, err := st.s.Auth.Refresh(st.ctx, p); err == nil && fresh != nil {
					p = fresh
				}
			}
			stored := e.ID != 0
			if (stored && e.ID <= after) || !mayReceive(p, e) {
				continue
			}
			if stored {
				after = e.ID
			}
			if e.Type == "metrics" && e.SiteID == nil && !p.AllSites() {
				e.Data = withoutDevices(e.Data)
			}
			if writeEvent(w, e) != nil || rc.Flush() != nil {
				return nil
			}
		case <-beat.C:
			fresh, err := st.s.Auth.Refresh(st.ctx, p) // access may have been withdrawn
			if err != nil || fresh == nil {
				return nil
			}
			p = fresh
			if _, err := fmt.Fprint(w, ": \n\n"); err != nil || rc.Flush() != nil {
				return nil
			}
		}
	}
}

func (st eventStream) replay(w http.ResponseWriter, p *auth.Principal, after *int64) error {
	first, err := st.s.Store.FirstEventID(st.ctx)
	if err != nil {
		return err
	}
	if *after+1 < first {
		_, err := fmt.Fprint(w, "data: {\"type\":\"resync\"}\n\n")
		return err
	}
	for {
		rows, err := st.s.Store.EventsAfter(st.ctx, *after)
		if err != nil || len(rows) == 0 {
			return err
		}
		for _, e := range rows {
			*after = e.ID
			if mayReceive(p, e) {
				if err := writeEvent(w, e); err != nil {
					return err
				}
			}
		}
	}
}

// withoutDevices does for live values what catalog does for recorded ones.
func withoutDevices(sample string) string {
	var data struct {
		At     int64                      `json:"at"`
		Values map[string]json.RawMessage `json:"values"`
	}
	if json.Unmarshal([]byte(sample), &data) != nil {
		return "null"
	}
	maps.DeleteFunc(data.Values, func(id string, _ json.RawMessage) bool { return metrics.OfDevice(id) })
	out, _ := json.Marshal(data) // was just decoded
	return string(out)
}

func writeEvent(w http.ResponseWriter, e db.Event) error {
	site := "null"
	if e.SiteID != nil {
		site = strconv.FormatInt(*e.SiteID, 10)
	}
	id := ""
	if e.ID != 0 {
		id = fmt.Sprintf("id: %d\n", e.ID)
	}
	_, err := fmt.Fprintf(w, "%sdata: {\"type\":%q,\"site_id\":%s,\"data\":%s}\n\n", id, e.Type, site, e.Data)
	return err
}

func (s *Server) StreamEvents(ctx context.Context, in apigen.StreamEventsRequestObject) (apigen.StreamEventsResponseObject, error) {
	if !s.streams.enter(who(ctx).User.ID) {
		return nil, problem(http.StatusTooManyRequests, "too_many", "The panel is open in too many tabs.")
	}
	return eventStream{ctx: ctx, s: s, last: deref(in.Params.LastEventID)}, nil
}

func (s *Server) jobOut(j db.Job) apigen.Job {
	return apigen.Job{
		ID: j.ID, Kind: j.Kind, Title: j.Title, State: apigen.JobState(j.State), Actor: j.Actor, Error: j.Error, Result: new(j.Result), RunAfter: j.RunAfter,
		CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt, SiteID: j.SiteID, StackID: j.StackID,
		Cancelable: j.FinishedAt == 0 && j.Cancel == 0 && jobs.MayCancel(j), Folder: some(jobs.RestoredFolder(j, time.Now())),
	}
}

// maySeeJob: jobs of a site follow access to the site, all others are for admins and whoever started them. An agent acts
// under the name of its owner, so what the owner started doesn't count as its own.
func maySeeJob(p *auth.Principal, j db.Job) bool {
	if j.SiteID != nil {
		return p.CanSite(*j.SiteID)
	}
	return p.AllSites() || (!p.Restricted() && j.UserID != nil && *j.UserID == p.User.ID)
}

func (s *Server) ListJobs(ctx context.Context, in apigen.ListJobsRequestObject) (apigen.ListJobsResponseObject, error) {
	rows, err := s.visibleJobs(ctx, db.ListJobsParams{Before: in.Params.Before, SiteID: in.Params.SiteID, StackID: in.Params.StackID, State: in.Params.State})
	return apigen.ListJobs200JSONResponse(mapAll(rows, func(j db.Job) apigen.Job { return s.jobFor(ctx, j) })), err
}

// visibleJobs follows maySeeJob, but in the database: its limit would otherwise cut off the jobs of people with few sites.
func (s *Server) visibleJobs(ctx context.Context, search db.ListJobsParams) ([]db.Job, error) {
	p := who(ctx)
	if p.AllSites() {
		return s.Store.ListJobs(ctx, search)
	}
	ids, err := s.Store.ListSiteIDs(ctx)
	if err != nil {
		return nil, err
	}
	visible := db.ListVisibleJobsParams{Before: search.Before, SiteID: search.SiteID, StackID: search.StackID, State: search.State}
	for _, id := range ids {
		if p.CanSite(id) {
			visible.Sites = append(visible.Sites, &id)
		}
	}
	if !p.Restricted() {
		visible.UserID = &p.User.ID
	}
	return s.Store.ListVisibleJobs(ctx, visible)
}

func (s *Server) visibleJob(ctx context.Context, id int64) (db.Job, error) {
	j, err := s.Store.GetJob(ctx, id)
	if err != nil {
		return j, notFoundOr(err)
	}
	if !maySeeJob(who(ctx), j) {
		return j, errNotFound
	}
	return j, nil
}

func (s *Server) GetJob(ctx context.Context, in apigen.GetJobRequestObject) (apigen.GetJobResponseObject, error) {
	j, err := s.visibleJob(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	log, err := s.Store.JobLog(ctx, j.ID)
	if who(ctx).Customer != nil && strings.HasPrefix(j.Kind, "backup.") {
		log = []string{} // names the storage
	}
	if j.Kind == jobs.DriveCopyKind && !ownsDriveLog(who(ctx), j.UserID) || j.Kind == jobs.ReviewKind && !readsReviewLog(ctx) {
		log = []string{}
	}
	return apigen.GetJob200JSONResponse{Job: s.jobFor(ctx, j), Log: log}, err
}

func (s *Server) CancelJob(ctx context.Context, in apigen.CancelJobRequestObject) (apigen.CancelJobResponseObject, error) {
	j, err := s.visibleJob(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if p := who(ctx); !p.AllSites() && (j.UserID == nil || *j.UserID != p.User.ID) {
		return nil, problem(http.StatusForbidden, "forbidden", "Only the person who started this job or an admin can cancel it.")
	}
	if j.FinishedAt == 0 && !jobs.MayCancel(j) {
		return nil, problem(http.StatusConflict, "must_finish", "This job can't be canceled now, because its change is stored already. Wait until it is done, then change it back.")
	}
	if err := jobs.Cancel(ctx, s.Store.Queries, j); err != nil {
		return nil, err
	}
	s.announce(ctx, j.ID)
	return apigen.CancelJob204Response{}, nil
}

func (s *Server) ListFeatures(ctx context.Context, _ apigen.ListFeaturesRequestObject) (apigen.ListFeaturesResponseObject, error) {
	list := slices.DeleteFunc(slices.Clone(features.All), func(f features.Feature) bool { return !hearsOf(who(ctx), f.Name) })
	return apigen.ListFeatures200JSONResponse(mapAll(list, func(f features.Feature) apigen.Feature {
		return apigen.Feature{Name: apigen.FeatureName(f.Name), Title: f.Title, Summary: f.Summary, Cost: f.Cost, Needs: append([]string{}, f.Needs...), Enabled: features.Enabled(ctx, s.Store, f.Name)}
	})), nil
}

func databasesGone(ctx context.Context, q *db.Queries) error {
	err := jobs.DatabasesGone(ctx, q)
	if left := jobs.ErrDatabasesLeft(0); errors.As(err, &left) {
		return problem(http.StatusConflict, "in_use", "%s", left.Error())
	}
	return err
}

func (s *Server) SetFeature(ctx context.Context, in apigen.SetFeatureRequestObject) (apigen.SetFeatureResponseObject, error) {
	name, title := string(in.Name), "Switch off "
	if !features.Known(name) {
		return nil, errNotFound
	}
	if in.Body.Enabled {
		title = "Switch on "
	}
	note(ctx, "enabled", in.Body.Enabled)
	if !in.Body.Enabled && name == "vpn" {
		if err := s.notThroughVPN(ctx, "Switching it off"); err != nil {
			return nil, err
		}
	}
	if !in.Body.Enabled && name == "databases" {
		if err := databasesGone(ctx, s.Store.Queries); err != nil {
			return nil, err
		}
	}
	if !in.Body.Enabled && name == "cloud" {
		if err := jobs.CloudUnused(ctx, s.Store.Queries); errors.Is(err, jobs.ErrCloudInUse) {
			return nil, problem(http.StatusConflict, "in_use", "%s.", err)
		} else if err != nil {
			return nil, err
		}
	}
	if !in.Body.Enabled && (name == "agents" || name == "assistant" || name == "ssh" || name == "logcheck" || name == "errors" || name == "diskhealth" || name == "drives" || name == "attackmap") { // must not wait for a long job
		if err := jobs.SwitchOff(ctx, s.Store, name); err != nil {
			return nil, err
		}
	}
	if !in.Body.Enabled && name == "drives" {
		s.driveGrants.close(0)
	}
	if name == "attackmap" {
		s.attacks.forget()
	}
	ref, err := s.enqueue(ctx, jobs.Spec{Kind: "feature.set", Title: title + name, Lock: "system", Args: jobs.FeatureArgs{Name: name, Enabled: in.Body.Enabled}})
	return apigen.SetFeature202JSONResponse(ref), err
}
