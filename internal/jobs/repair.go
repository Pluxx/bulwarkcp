package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	RepairKind     = "repair"
	repairSiteKind = "repair.site"
	repairSetting  = "repair"
	// repairPatience is how long the command line waits for sites whose number doesn't get smaller.
	repairPatience = 2 * time.Minute
)

// States of a RepairFinding. Before a repair, "open" means that it can be put right.
const (
	repairOpen   = "open"
	repairFixed  = "fixed"
	repairByHand = "by_hand"
)

type RepairArgs struct {
	Fix bool `json:"fix"`
}

func RepairSpec(fix bool) Spec {
	title := "Compare the server with the settings of the panel"
	if fix {
		title = "Put right what differs from the settings of the panel"
	}
	return Spec{Kind: RepairKind, Title: title, Lock: RepairKind, Args: RepairArgs{Fix: fix}}
}

// RepairFinding has the names of the API, which hands it on as it is.
type RepairFinding struct {
	SiteID  int64  `json:"site_id"` // 0: the server itself
	Site    string `json:"site"`
	Area    string `json:"area"`
	Name    string `json:"name"`
	Problem string `json:"problem"`
	State   string `json:"state"`
}

func (f RepairFinding) same(other RepairFinding) bool {
	f.State = other.State
	return f == other
}

type RepairReport struct {
	CheckedAt int64           `json:"checked_at"`
	Fixed     bool            `json:"fixed"`
	Findings  []RepairFinding `json:"findings"`
}

// Count returns how many findings have a state.
func (p RepairReport) Count(state string) (n int) {
	for _, f := range p.Findings {
		if f.State == state {
			n++
		}
	}
	return n
}

// Left are those that nobody has put right.
func (p RepairReport) Left() int { return p.Count(repairOpen) + p.Count(repairByHand) }

// LoadRepairReport returns an empty report before the first look.
func LoadRepairReport(ctx context.Context, s *store.Store) (p RepairReport, err error) {
	p.Findings = []RepairFinding{}
	raw, err := s.Setting(ctx, repairSetting)
	if err != nil || raw == "" {
		return p, err
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return p, fmt.Errorf("setting %s: %w", repairSetting, err)
	}
	return p, nil
}

func saveRepair(ctx context.Context, s *store.Store, p RepairReport) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, db.SetSettingParams{Key: repairSetting, Value: string(raw)})
}

// repairer also works without a job, whose log nobody would see.
type repairer struct {
	*Run
	say func(format string, args ...any)
}

var ErrRepairRuns = errors.New("the panel is comparing the server or putting it right already; wait until that is done")

// RepairRuns: sites that still wait for their turn, such as behind a long backup, hold up the next repair, but no look.
func RepairRuns(ctx context.Context, q *db.Queries, fix bool) (bool, error) {
	open, err := q.CountOpenJobsOfKind(ctx, RepairKind)
	if err != nil || open > 0 || !fix {
		return open > 0, err
	}
	open, err = q.CountOpenJobsOfKind(ctx, repairSiteKind)
	return open > 0, err
}

// Repair is for the command line. It does the work on the server itself, since the worker may be what is broken; the sites are for the worker,
// see putRight. show gets the report before anything is changed.
func Repair(ctx context.Context, d *Deps, fix bool, say func(format string, args ...any), show func(RepairReport)) (RepairReport, error) {
	if runs, err := RepairRuns(ctx, d.Store.Queries, fix); err != nil || runs {
		return RepairReport{}, cmp.Or(err, ErrRepairRuns)
	}
	r := repairer{&Run{Deps: d, quiet: true}, say}
	p, err := r.repair(ctx, fix, show)
	if err != nil || !fix {
		return p, err
	}
	if err := r.waitForSites(ctx, repairPatience); err != nil {
		return p, err
	}
	return LoadRepairReport(ctx, d.Store)
}

func (r repairer) waitForSites(ctx context.Context, patience time.Duration) error {
	last, since := int64(-1), time.Now()
	for {
		open, err := r.Store.CountOpenJobsOfKind(ctx, repairSiteKind)
		if err != nil || open == 0 {
			return err
		}
		if open != last {
			last, since = open, time.Now()
		}
		if time.Since(since) > patience {
			return r.cancelSites(ctx)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// cancelSites takes back what still waits: without a worker it would wait for good and hold up every later repair.
func (r repairer) cancelSites(ctx context.Context) error {
	sites, err := r.Store.ListSites(ctx)
	if err != nil {
		return err
	}
	for _, site := range sites {
		waiting, err := r.Store.QueuedAfter(ctx, db.QueuedAfterParams{Kind: repairSiteKind, LockKey: SiteLock(site.ID)})
		if err != nil {
			return err
		}
		for _, job := range waiting {
			n, err := r.Store.CancelQueuedJob(ctx, db.CancelQueuedJobParams{FinishedAt: time.Now().Unix(), ID: job.ID})
			if err != nil {
				return fmt.Errorf("cancel job %d: %w", job.ID, err)
			}
			if n > 0 {
				r.say("The site %s waits for the worker or for another job, so it was left as it is. Try again later.", site.Name)
			}
		}
	}
	return nil
}

func repairJob(ctx context.Context, r *Run, a RepairArgs) error {
	p, err := repairer{r, r.Printf}.repair(ctx, a.Fix, func(p RepairReport) {
		for _, f := range p.Findings {
			r.Printf("%s", f)
		}
	})
	if err != nil {
		return err
	}
	r.Result = p.String()
	return systemChanged(ctx, r)
}

func (f RepairFinding) String() string {
	where := "Server"
	if f.SiteID != 0 {
		where = f.Site
	}
	return fmt.Sprintf("%s: %s %s: %s", where, f.Area, f.Name, strings.ReplaceAll(f.Problem, "_", " "))
}

func (p RepairReport) String() string {
	if len(p.Findings) == 0 {
		return "Everything is as the panel left it."
	}
	return fmt.Sprintf("Put right: %d. Can be put right: %d. Need a person: %d.", p.Count(repairFixed), p.Count(repairOpen), p.Count(repairByHand))
}

// repair stores what it found before it changes anything, because changes that somebody made to the files by hand get lost.
func (r repairer) repair(ctx context.Context, fix bool, show func(RepairReport)) (RepairReport, error) {
	p := RepairReport{CheckedAt: time.Now().Unix(), Findings: []RepairFinding{}}
	sites, err := r.sitesToCheck(ctx)
	if err != nil {
		return p, err
	}
	if p.Findings, err = r.lookEverywhere(ctx, sites); err != nil {
		return p, err
	}
	if err := saveRepair(ctx, r.Store, p); err != nil {
		return p, err
	}
	show(p)
	if !fix {
		return p, nil
	}
	if p.Count(repairOpen) > 0 {
		if p.Findings, err = r.putServerRight(ctx, p.Findings); err != nil {
			return p, err
		}
	}
	p.CheckedAt, p.Fixed = time.Now().Unix(), true
	if err := saveRepair(ctx, r.Store, p); err != nil { // before the sites, whose jobs write into it
		return p, err
	}
	return p, r.queueSites(ctx, sites, p.Findings)
}

// sitesToCheck leaves out those that are not on the server yet, or not any more.
func (r repairer) sitesToCheck(ctx context.Context) ([]db.Site, error) {
	sites, err := r.Store.ListSites(ctx)
	return slices.DeleteFunc(sites, func(s db.Site) bool { return !isLive(s) }), err
}

func isLive(s db.Site) bool {
	return s.TrashID == "" && s.State != "pending" && s.State != "trashed"
}

// lookEverywhere only fails when the job itself has to end.
func (r repairer) lookEverywhere(ctx context.Context, sites []db.Site) ([]RepairFinding, error) {
	found := r.lookAtServer(ctx)
	for _, site := range sites {
		found = append(found, r.lookAtSite(ctx, site)...)
	}
	missing, err := r.lookAtDatabases(ctx, found)
	if err != nil {
		return nil, err
	}
	return distinct(append(found, missing...)), ctx.Err()
}

func distinct(found []RepairFinding) []RepairFinding {
	out := []RepairFinding{}
	for _, f := range found {
		if !slices.ContainsFunc(out, f.same) {
			out = append(out, f)
		}
	}
	return out
}

func (r repairer) lookAtServer(ctx context.Context) []RepairFinding {
	out, err := r.Agent.SystemCheck(ctx, ops.SystemCheckIn{})
	if err != nil {
		r.say("The server can't be checked: %v", err)
		return []RepairFinding{{Area: "service", Name: "bulwarkcp-agent", Problem: "unreadable", State: repairByHand}}
	}
	return repairFindings(db.Site{}, out.Findings)
}

func (r repairer) lookAtSite(ctx context.Context, site db.Site) []RepairFinding {
	want, err := siteconf.Build(ctx, r.Store.Queries, r.Box, site)
	var out ops.SiteCheckOut
	if err == nil {
		out, err = r.Agent.SiteCheck(ctx, ops.SiteCheckIn{Site: want})
	}
	if err != nil {
		r.say("The site %s can't be checked: %v", site.Name, err)
		return []RepairFinding{{SiteID: site.ID, Site: site.Name, Area: "site", Name: site.Name, Problem: "unreadable", State: repairByHand}}
	}
	return repairFindings(site, out.Findings)
}

func repairFindings(site db.Site, list []ops.Finding) []RepairFinding {
	out := make([]RepairFinding, len(list))
	for i, f := range list {
		out[i] = RepairFinding{SiteID: site.ID, Site: site.Name, Area: f.Area, Name: f.Name, Problem: f.Problem, State: repairByHand}
		if f.Fixable {
			out[i].State = repairOpen
		}
	}
	return out
}

// lookAtDatabases never leads to a new database: an empty one would hide that the data is gone.
func (r repairer) lookAtDatabases(ctx context.Context, found []RepairFinding) (missing []RepairFinding, err error) {
	rows, err := r.Store.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	sites, err := r.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range sites {
		names[s.ID] = s.Name
	}
	for _, engine := range []string{"mariadb", "postgresql"} {
		mine := slices.DeleteFunc(slices.Clone(rows), func(d db.Database) bool { return d.Engine != engine || d.State != DatabaseActive })
		if len(mine) == 0 {
			continue
		}
		there, err := r.Agent.DBList(ctx, ops.DBListIn{Engine: engine})
		if err != nil {
			r.say("The databases of %s can't be checked: %v", engine, err)
			if !slices.ContainsFunc(found, func(f RepairFinding) bool { return f.Area == "service" && f.Name == engine }) {
				missing = append(missing, RepairFinding{Area: "database", Name: engine, Problem: "unreadable", State: repairByHand})
			}
			continue
		}
		for _, d := range mine {
			if slices.ContainsFunc(there.Databases, func(known ops.DBInfo) bool { return known.Name == d.Name }) {
				continue
			}
			f := RepairFinding{Area: "database", Name: d.Name, Problem: "missing", State: repairByHand}
			if d.SiteID != nil {
				f.SiteID, f.Site = *d.SiteID, names[*d.SiteID]
			}
			missing = append(missing, f)
		}
	}
	return missing, nil
}

func ofServer(f RepairFinding) bool { return f.SiteID == 0 || f.Area == "database" }

// putServerRight returns the findings with what became of those of the server.
func (r repairer) putServerRight(ctx context.Context, before []RepairFinding) ([]RepairFinding, error) {
	r.say("Putting right the server")
	if out, err := r.Agent.SystemRepair(ctx, ops.SystemRepairIn{}); err != nil {
		r.say("The server could not be put right: %v", err)
	} else {
		r.say("Put right on the server: %d, left: %d", len(out.Fixed), len(out.Left))
	}
	after := r.lookAtServer(ctx)
	missing, err := r.lookAtDatabases(ctx, after)
	if err != nil {
		return before, err
	}
	return repairOutcome(before, append(after, missing...), ofServer), ctx.Err()
}

// queueSites gives each site a job of its own under its lock: otherwise a repair could bring back a site that somebody is just moving to
// the trash or suspending.
func (r repairer) queueSites(ctx context.Context, sites []db.Site, found []RepairFinding) error {
	queued := 0
	for _, site := range sites {
		if !slices.ContainsFunc(found, func(f RepairFinding) bool { return f.SiteID == site.ID && f.State == repairOpen }) {
			continue
		}
		_, err := Enqueue(ctx, r.Store.Queries, r.Box, Spec{
			Kind: repairSiteKind, Title: "Put right the site " + site.Name, Lock: SiteLock(site.ID), Actor: cmp.Or(r.Job.Actor, "system"), UserID: r.Job.UserID,
			SiteID: &site.ID, Args: SiteArgs{SiteID: site.ID},
		})
		if err != nil {
			return fmt.Errorf("put right the site %s: %w", site.Name, err)
		}
		queued++
	}
	if queued > 0 {
		r.say("Sites that follow, each in a job of its own: %d", queued)
		Wake()
	}
	return nil
}

func repairSite(ctx context.Context, r *Run, a SiteArgs) error {
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed error
	var after []RepairFinding
	if isLive(site) { // moved to the trash while this job waited: nothing is left to put right
		failed = putSiteRight(ctx, r, site)
		if ctx.Err() != nil {
			return errors.Join(failed, ctx.Err())
		}
		if site, err = r.Store.GetSite(ctx, site.ID); err != nil {
			return err
		}
		after = repairer{r, r.Printf}.lookAtSite(ctx, site)
	}
	if err := noteSite(ctx, r, site.ID, after); err != nil {
		return errors.Join(failed, err)
	}
	return errors.Join(failed, systemChanged(ctx, r))
}

func putSiteRight(ctx context.Context, r *Run, site db.Site) error {
	if err := ApplySite(ctx, r, site.ID); err != nil {
		return err
	}
	if site.State == "failed" { // it may also lack its timers, see applyOrRevert
		return bringBack(ctx, r, site)
	}
	return nil
}

// noteSite writes into the report what became of a site. The jobs of other sites do the same meanwhile.
func noteSite(ctx context.Context, r *Run, id int64, after []RepairFinding) error {
	return r.Store.Tx(ctx, func(q *db.Queries) error {
		s := &store.Store{Queries: q}
		p, err := LoadRepairReport(ctx, s)
		if err != nil {
			return err
		}
		p.Findings = repairOutcome(p.Findings, after, func(f RepairFinding) bool { return f.SiteID == id && !ofServer(f) })
		return saveRepair(ctx, s, p)
	})
}

// repairOutcome judges the findings that somebody has just tried to put right: what is still there needs a person. What only came to light
// now wasn't shown before, so it waits for the next repair.
func repairOutcome(before, after []RepairFinding, tried func(RepairFinding) bool) []RepairFinding {
	out := slices.Clone(before)
	for i, f := range out {
		if !tried(f) {
			continue
		}
		out[i].State = repairFixed
		if slices.ContainsFunc(after, f.same) {
			out[i].State = repairByHand
		}
	}
	for _, f := range after {
		if !slices.ContainsFunc(before, f.same) {
			out = append(out, f)
		}
	}
	return out
}

func init() {
	Handle(RepairKind, repairJob)
	Handle(repairSiteKind, repairSite)
}
