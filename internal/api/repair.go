package api

import (
	"context"
	"net/http"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

var (
	errRepairRuns = &Problem{Status: http.StatusConflict, Code: "busy", Message: "The panel is comparing the server already. Wait until that is done."}
	errLookFirst  = &Problem{Status: http.StatusConflict, Code: "look_first", Message: "Look first: the last look is older than 10 minutes or was a repair itself. Putting things right replaces what somebody changed by hand."}
)

// lookCounts is how long a list is good for deciding about a repair.
const lookCounts = 10 * time.Minute

func (s *Server) GetRepair(ctx context.Context, _ apigen.GetRepairRequestObject) (apigen.GetRepairResponseObject, error) {
	p, err := jobs.LoadRepairReport(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	return apigen.GetRepair200JSONResponse{CheckedAt: p.CheckedAt, Fixed: p.Fixed, Findings: mapAll(p.Findings, func(f jobs.RepairFinding) apigen.RepairFinding {
		return apigen.RepairFinding{
			SiteID: f.SiteID, Site: f.Site, Name: f.Name, Area: apigen.RepairFindingArea(f.Area),
			Problem: apigen.RepairFindingProblem(f.Problem), State: apigen.RepairFindingState(f.State),
		}
	})}, nil
}

func (s *Server) StartRepair(ctx context.Context, in apigen.StartRepairRequestObject) (apigen.StartRepairResponseObject, error) {
	if in.Body.Fix && !s.Auth.RecentlyConfirmed(who(ctx).Session) { // looking changes nothing
		return nil, errReauth
	}
	note(ctx, "fix", in.Body.Fix)
	seen, err := jobs.LoadRepairReport(ctx, s.Store)
	if err != nil {
		return nil, err
	}
	if in.Body.Fix && (seen.Fixed || time.Since(time.Unix(seen.CheckedAt, 0)) > lookCounts) {
		return nil, errLookFirst
	}
	ref, err := s.enqueueOnce(ctx, jobs.RepairSpec(in.Body.Fix), errRepairRuns, func(q *db.Queries) error {
		runs, err := jobs.RepairRuns(ctx, q, in.Body.Fix)
		if err == nil && runs {
			err = errRepairRuns
		}
		return err
	})
	return apigen.StartRepair202JSONResponse(ref), err
}
