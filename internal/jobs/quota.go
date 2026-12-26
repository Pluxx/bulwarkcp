package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const (
	quotaFeature  = "quota"
	quotaApplyJob = "quota.apply"
	quotaAlert    = "quota:off"

	quotaStep = 1 << 20 // smaller changes aren't worth a call
)

// EnqueueQuotas is for changes of a customer, in their transaction. id is 0 while the feature is off.
func EnqueueQuotas(ctx context.Context, q *db.Queries, enqueue func(Spec) (int64, error)) (id int64, err error) {
	if !features.EnabledIn(ctx, q, quotaFeature) {
		return 0, nil
	}
	waiting, err := q.CountQueuedJobsOfKind(ctx, quotaApplyJob)
	if err != nil || waiting > 0 {
		return 0, err
	}
	return enqueue(Spec{Kind: quotaApplyJob, Title: "Set the storage limits of the sites", Lock: quotaFeature, Args: struct{}{}})
}

// syncQuotas returns at once while the feature is off.
func syncQuotas(ctx context.Context, d *Deps) error {
	if !features.Enabled(ctx, d.Store, quotaFeature) {
		return nil
	}
	uncounted, err := applyQuotas(ctx, d)
	return errors.Join(append(uncounted, err)...)
}

// applyQuotas also returns the sites whose files could not be counted, which must not keep the others from having limits.
func applyQuotas(ctx context.Context, d *Deps) (uncounted []error, err error) {
	status, err := d.Agent.QuotaStatus(ctx, ops.QuotaStatusIn{})
	if err != nil {
		return nil, fmt.Errorf("read the storage limits: %w", err)
	}
	if !status.Active {
		return nil, RaiseAlert(ctx, d, Alert{
			Key: quotaAlert, Severity: "warning", Title: "The storage limits of the sites are not in force",
			Detail: "The file system doesn't enforce them, for example because the server got another kernel. Switch the feature off and on again under Settings, Features: its job says what is missing.",
		})
	}
	if err := ClearAlert(ctx, d, quotaAlert); err != nil {
		return nil, err
	}
	sites, err := d.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	if uncounted, err = measureNew(ctx, d, sites); err != nil {
		return uncounted, err
	}
	var errs []error
	quotaNotes.Lock()
	defer quotaNotes.Unlock()
	for _, use := range status.Sites {
		i := slices.IndexFunc(sites, func(s db.Site) bool { return s.Name == use.Site && s.State != "trashed" })
		if i < 0 {
			continue
		}
		if err := limitSite(ctx, d, sites[i], use.Limit); err != nil {
			errs = append(errs, fmt.Errorf("storage limit of %s: %w", use.Site, err))
		}
	}
	return uncounted, errors.Join(errs...)
}

// quotaNote is what the kernel charged a site when it was last measured, and the limit that the panel gave it. A limit never follows from
// what a site uses now, or it would grow with every look.
type quotaNote struct {
	Measured bool  `json:"measured"`
	Used     int64 `json:"used"`
	Limit    int64 `json:"limit"`
}

// quotaNotes guards the notes and the order in which limits are set: the last one has to come from the newest measurement.
var quotaNotes sync.Mutex

func quotaNoteKey(siteID int64) string { return fmt.Sprintf("quota-used:%d", siteID) }

func readQuotaNote(ctx context.Context, q *db.Queries, siteID int64) (note quotaNote, err error) {
	text, err := q.GetSetting(ctx, quotaNoteKey(siteID))
	if errors.Is(err, sql.ErrNoRows) {
		return note, nil
	}
	if err != nil {
		return note, err
	}
	return note, json.Unmarshal([]byte(text), &note)
}

func writeQuotaNote(ctx context.Context, q *db.Queries, siteID int64, note quotaNote) error {
	text, err := json.Marshal(note)
	if err != nil {
		return err
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: quotaNoteKey(siteID), Value: string(text)})
}

// measureNew measures the limited sites that have no note yet, as after switching on or when a customer gets a site.
func measureNew(ctx context.Context, d *Deps, sites []db.Site) (uncounted []error, err error) {
	var fresh []db.Site
	for _, site := range sites {
		if site.State == "trashed" {
			continue
		}
		room, err := roomOfCustomer(ctx, d.Store.Queries, site.ID)
		if err != nil {
			return nil, err
		}
		if room == 0 {
			continue
		}
		note, err := readQuotaNote(ctx, d.Store.Queries, site.ID)
		if err != nil {
			return nil, err
		}
		if !note.Measured {
			fresh = append(fresh, site)
		}
	}
	if len(fresh) == 0 {
		return nil, nil
	}
	return measureWith(ctx, d, fresh, chargedSites)
}

// limitSite needs quotaNotes. now is the limit in the kernel.
func limitSite(ctx context.Context, d *Deps, site db.Site, now int64) error {
	room, err := roomOfCustomer(ctx, d.Store.Queries, site.ID)
	if err != nil {
		return err
	}
	note, err := readQuotaNote(ctx, d.Store.Queries, site.ID)
	if err != nil {
		return err
	}
	if room != 0 && !note.Measured { // it came to the server a moment ago
		return nil
	}
	want := quotaFor(note, room)
	if quotaDiffers(now, want) {
		_, err := d.Agent.QuotaSet(ctx, ops.QuotaSetIn{Site: site.Name, LimitBytes: want})
		if ops.ErrorCode(err) == "conflict" { // a dump or restore needs the present limit, the next count comes
			return nil
		}
		if err != nil {
			return err
		}
	}
	if !note.Measured || note.Limit == want {
		return nil
	}
	note.Limit = want
	return writeQuotaNote(ctx, d.Store.Queries, site.ID, note)
}

// quotaFor lets a site keep what it had and use what is left of its customer's storage. Databases and backups belong to other users of the
// server, so they only make that rest smaller. Once nothing is left, a limit only goes down: whatever a site wrote in the higher limit of a
// restore isn't its own.
func quotaFor(note quotaNote, room int64) int64 {
	switch {
	case room == 0:
		return 0 // nothing limits it
	case room > 1:
		return note.Used + room
	case note.Limit > 0:
		return max(min(note.Used, note.Limit), 1)
	}
	return max(note.Used, 1)
}

// chargedSites is what the kernel counts for the users of the sites, wherever their files are. It is empty while the limits aren't in force.
func chargedSites(ctx context.Context, d *Deps) (map[string]int64, error) {
	status, err := d.Agent.QuotaStatus(ctx, ops.QuotaStatusIn{})
	if err != nil || !status.Active {
		return nil, err
	}
	out := map[string]int64{}
	for _, use := range status.Sites {
		out[use.Site] = use.Used
	}
	return out, nil
}

func quotaDiffers(now, want int64) bool {
	if now == 0 || want == 0 {
		return now != want
	}
	return max(now-want, want-now) >= quotaStep
}

func switchOnQuota(ctx context.Context, r *Run) error {
	if _, err := r.Agent.QuotaSwitch(ctx, ops.QuotaSwitchIn{On: true}); err != nil {
		return err
	}
	err := r.Store.DeleteQuotaUses(ctx) // of an earlier time
	if err == nil {
		var uncounted []error
		uncounted, err = applyQuotas(ctx, r.Deps)
		for _, problem := range uncounted {
			r.Printf("%v. The number of the file system counts for it", problem)
		}
	}
	if err == nil {
		return nil
	}
	_, undo := r.Agent.QuotaSwitch(context.WithoutCancel(ctx), ops.QuotaSwitchIn{})
	return errors.Join(err, undo)
}

func switchOffQuota(ctx context.Context, r *Run) error {
	if _, err := r.Agent.QuotaSwitch(ctx, ops.QuotaSwitchIn{}); err != nil {
		return fmt.Errorf("storage limits stay on: %w", err)
	}
	return errors.Join(r.Store.DeleteQuotaUses(ctx), ClearAlert(ctx, r.Deps, quotaAlert))
}

func init() {
	duringPurge = append(duringPurge, func(ctx context.Context, r *Run, site db.Site) error {
		return r.Store.DeleteQuotaUse(ctx, quotaNoteKey(site.ID))
	})
	Handle(quotaApplyJob, func(ctx context.Context, r *Run, _ struct{}) error { return syncQuotas(ctx, r.Deps) })
}
