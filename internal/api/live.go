package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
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
	out := apigen.Job{
		ID: j.ID, Kind: j.Kind, Title: j.Title, State: apigen.JobState(j.State), Actor: j.Actor, Error: j.Error, Result: ptr(j.Result), RunAfter: j.RunAfter,
		CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt, SiteID: j.SiteID, StackID: j.StackID,
	}
	if folder := jobs.RestoredFolder(j, time.Now()); folder != "" {
		out.Folder = &folder
	}
	return out
}

// maySee: jobs of a site follow access to the site, all others are for admins and whoever started them. An agent acts
// under the name of its owner, so what the owner started doesn't count as its own.
func maySeeJob(p *auth.Principal, j db.Job) bool {
	if j.SiteID != nil {
		return p.CanSite(*j.SiteID)
	}
	return p.AllSites() || (!p.Restricted() && j.UserID != nil && *j.UserID == p.User.ID)
}

func (s *Server) ListJobs(ctx context.Context, in apigen.ListJobsRequestObject) (apigen.ListJobsResponseObject, error) {
	rows, err := s.Store.ListJobs(ctx, db.ListJobsParams{Before: in.Params.Before, SiteID: in.Params.SiteID, StackID: in.Params.StackID, State: in.Params.State})
	out := apigen.ListJobs200JSONResponse{}
	for _, j := range rows {
		if maySeeJob(who(ctx), j) {
			out = append(out, s.jobFor(ctx, j))
		}
	}
	return out, err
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
	n, err := s.Store.CancelQueuedJob(ctx, db.CancelQueuedJobParams{FinishedAt: time.Now().Unix(), ID: j.ID})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		if err := s.Store.RequestJobCancel(ctx, j.ID); err != nil {
			return nil, err
		}
	}
	s.announce(ctx, j.ID)
	return apigen.CancelJob204Response{}, nil
}

func (s *Server) ListFeatures(ctx context.Context, _ apigen.ListFeaturesRequestObject) (apigen.ListFeaturesResponseObject, error) {
	return apigen.ListFeatures200JSONResponse(mapAll(features.All, func(f features.Feature) apigen.Feature {
		needs := f.Needs
		if needs == nil {
			needs = []string{}
		}
		return apigen.Feature{Name: apigen.FeatureName(f.Name), Title: f.Title, Summary: f.Summary, Cost: f.Cost, Needs: needs, Enabled: features.Enabled(ctx, s.Store, f.Name)}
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
	if !in.Body.Enabled && (name == "agents" || name == "assistant" || name == "ssh") { // must not wait for a long job
		if err := jobs.SwitchOff(ctx, s.Store, name); err != nil {
			return nil, err
		}
	}
	ref, err := s.enqueue(ctx, jobs.Spec{Kind: "feature.set", Title: title + name, Lock: "system", Args: jobs.FeatureArgs{Name: name, Enabled: in.Body.Enabled}})
	return apigen.SetFeature202JSONResponse(ref), err
}
