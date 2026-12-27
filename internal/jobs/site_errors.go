package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	errorsFeature = "errors"
	siteErrorsJob = "errors.read"
	// SiteErrorsTopic is the first part of the keys of its alerts.
	SiteErrorsTopic = "errors"

	errorsFirstLook = 24 * time.Hour
	errorsKept      = 30 * 24 * time.Hour
	errorsPerSite   = 500 // as many as ListSiteErrors returns
	errorsRounds    = 3   // of one job; the next one goes on

	// Of one place and level, over all looks: more of them have words of visitors in it. The agent does the same in one look.
	messagesPerPlace = 10
	messagesNowhere  = 20
	manyMessages     = "(many different messages)"
)

type siteErrorsArgs struct {
	SiteID int64 `json:"site_id"` // 0: all
}

// SiteErrorsSpec looks at one site. It waits for the hourly look, so that no error counts twice.
func SiteErrorsSpec(site db.Site) Spec {
	return Spec{Kind: siteErrorsJob, Title: "Look for errors of " + site.Name, Lock: errorsFeature, SiteID: &site.ID, Args: siteErrorsArgs{SiteID: site.ID}}
}

func planSiteErrors(ctx context.Context, d *Deps) error {
	if !features.Enabled(ctx, d.Store, errorsFeature) {
		return nil
	}
	sites, err := d.Store.ListSites(ctx)
	if err != nil || len(sites) == 0 {
		return err
	}
	waiting, err := d.Store.CountQueuedJobsOfKind(ctx, siteErrorsJob)
	if err != nil || waiting > 0 {
		return err
	}
	return enqueueAndWake(ctx, d, Spec{Kind: siteErrorsJob, Title: "Look for errors of the sites", Lock: errorsFeature, Actor: "system", Args: siteErrorsArgs{}})
}

func readSiteErrors(ctx context.Context, r *Run, a siteErrorsArgs) error {
	if !features.Enabled(ctx, r.Store, errorsFeature) {
		r.Result = "Not run: the error overview is switched off."
		return nil
	}
	if a.SiteID != 0 {
		site, err := r.Store.GetSite(ctx, a.SiteID)
		if errors.Is(err, sql.ErrNoRows) { // deleted meanwhile
			return nil
		}
		if err != nil {
			return err
		}
		return readErrorsOf(ctx, r, site)
	}
	if err := r.Store.DeleteOldSiteErrors(ctx, time.Now().Add(-errorsKept).Unix()); err != nil {
		return err
	}
	sites, err := r.Store.ListSites(ctx)
	if err != nil {
		return err
	}
	here, failed := map[string]bool{}, 0
	for _, site := range sites {
		here[strconv.FormatInt(site.ID, 10)] = true
		if err := readErrorsOf(ctx, r, site); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, gone := r.Store.GetSite(ctx, site.ID); errors.Is(gone, sql.ErrNoRows) {
				continue
			}
			failed++
			r.Printf("%s: %v", site.Name, err)
		}
	}
	if err := clearStaleAlerts(ctx, r.Deps, SiteErrorsTopic+":", func(id string) bool { return here[id] }); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("the logs of %d sites could not be read. The log names them", failed)
	}
	return nil
}

func readErrorsOf(ctx context.Context, r *Run, site db.Site) error {
	if site.State != "active" && site.State != "failed" {
		return ClearAlert(ctx, r.Deps, siteErrorsKey(site.ID))
	}
	since, first, err := errorsSince(ctx, r.Store.Queries, site)
	if err != nil {
		return err
	}
	start := time.Now().Unix()
	fresh := map[int64]db.SiteError{}
	for range errorsRounds {
		out, err := r.Agent.SiteErrors(ctx, ops.SiteErrorsIn{Name: site.Name, Since: since})
		if err != nil {
			return err
		}
		added, err := storeSiteErrors(ctx, r.Store, site.ID, out)
		if err != nil {
			return err
		}
		for _, e := range added {
			fresh[e.ID] = e
		}
		if !out.Cut || out.Until <= since || out.Until >= start {
			break
		}
		since = out.Until
	}
	if len(fresh) > 0 {
		r.Printf("%s: %d new errors", site.Name, len(fresh))
	}
	if first { // what was there before the overview is no news
		return nil
	}
	return alertSiteErrors(ctx, r.Deps, site, fresh)
}

// errorsSince goes on where the last look ended. A panel that was off for long doesn't read everything it missed.
func errorsSince(ctx context.Context, q *db.Queries, site db.Site) (since int64, first bool, err error) {
	earliest := max(site.CreatedAt, time.Now().Add(-errorsFirstLook).Unix())
	since, err = q.SiteErrorsRead(ctx, site.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return earliest, true, nil
	}
	if since > time.Now().Unix() { // the clock was set back
		return time.Now().Unix(), false, err
	}
	return max(since, earliest), false, err
}

// storeSiteErrors returns those that were never seen before.
func storeSiteErrors(ctx context.Context, st *store.Store, siteID int64, out ops.SiteErrorsOut) (fresh []db.SiteError, err error) {
	err = st.Tx(ctx, func(q *db.Queries) error {
		fresh = nil
		if !features.EnabledIn(ctx, q, errorsFeature) { // switched off meanwhile
			return nil
		}
		unknown, again, err := updateKnown(ctx, q, siteID, out.Errors)
		if err != nil {
			return err
		}
		fresh = again
		if err := makeRoom(ctx, q, siteID, len(unknown)); err != nil {
			return err
		}
		for _, e := range unknown {
			row, err := addSiteError(ctx, q, siteID, e)
			if err != nil {
				return err
			}
			fresh = append(fresh, row)
		}
		return q.SetSiteErrorsRead(ctx, db.SetSiteErrorsReadParams{SiteID: siteID, ReadUntil: out.Until})
	})
	if err != nil {
		return nil, fmt.Errorf("store the errors: %w", err)
	}
	return fresh, nil
}

// updateKnown returns the errors that are new, which come after the others: those are up to date then when room has to be made. And it
// returns collected ones that were done and are open again, because a new error can be among them.
func updateKnown(ctx context.Context, q *db.Queries, siteID int64, found []ops.SiteError) (unknown []ops.SiteError, again []db.SiteError, err error) {
	rows, err := q.ListSiteErrors(ctx, siteID)
	if err != nil {
		return nil, nil, err
	}
	known, places := map[string]string{}, map[string]int{} // the state by fingerprint, and the open ones by place and level
	for _, row := range rows {
		known[row.Fingerprint] = row.State
		if row.State == "open" && row.Message != manyMessages {
			places[row.Place+"\x00"+row.Level]++
		}
	}
	folded := map[string]int{} // where it is in unknown
	for _, e := range found {
		place := e.Place + "\x00" + e.Level
		if known[errorFingerprint(e)] == "" && places[place] >= messagesAt(e.Place) {
			e.Message = manyMessages
		}
		key := errorFingerprint(e)
		if at, twice := folded[key]; twice {
			unknown[at] = together(unknown[at], e)
			continue
		}
		if known[key] == "" {
			folded[key] = len(unknown)
			unknown = append(unknown, e)
			places[place]++
			continue
		}
		row, err := addSiteError(ctx, q, siteID, e)
		if err != nil {
			return nil, nil, err
		}
		if e.Message == manyMessages && known[key] == "done" {
			again = append(again, row)
			known[key] = "open"
		}
	}
	return unknown, again, nil
}

func messagesAt(place string) int {
	if place == "" {
		return messagesNowhere
	}
	return messagesPerPlace
}

func together(a, b ops.SiteError) ops.SiteError {
	a.Count, a.First, a.Last = a.Count+b.Count, min(a.First, b.First), max(a.Last, b.Last)
	return a
}

func addSiteError(ctx context.Context, q *db.Queries, siteID int64, e ops.SiteError) (db.SiteError, error) {
	return q.AddSiteError(ctx, db.AddSiteErrorParams{
		SiteID: siteID, Fingerprint: errorFingerprint(e), Kind: e.Kind, Level: e.Level, Message: e.Message, Place: e.Place, Count: e.Count, FirstAt: e.First, LastAt: e.Last,
	})
}

// makeRoom lets a new error always in.
func makeRoom(ctx context.Context, q *db.Queries, siteID int64, wanted int) error {
	known, err := q.ListSiteErrors(ctx, siteID)
	if err != nil || len(known)+wanted <= errorsPerSite {
		return err
	}
	return q.DropSiteErrors(ctx, db.DropSiteErrorsParams{SiteID: siteID, Limit: int64(len(known) + wanted - errorsPerSite)})
}

// errorFingerprint is the same for an error in every release: the agent has masked what differs.
func errorFingerprint(e ops.SiteError) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{e.Kind, e.Level, e.Message, e.Place}, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func serious(e db.SiteError) bool {
	return e.State == "open" && (e.Level == "fatal" || e.Level == "error")
}

func siteErrorsKey(siteID int64) string { return fmt.Sprintf("%s:%d", SiteErrorsTopic, siteID) }

// alertSiteErrors names no message: an alert is mailed in the name of the panel, and visitors can have words in it.
func alertSiteErrors(ctx context.Context, d *Deps, site db.Site, fresh map[int64]db.SiteError) error {
	count, newest := 0, int64(0)
	for id, e := range fresh {
		if serious(e) {
			count++
			newest = max(newest, id)
		}
	}
	if count == 0 {
		return ClearSiteErrorsAlert(ctx, d, site.ID)
	}
	if !features.Enabled(ctx, d.Store, errorsFeature) {
		return nil
	}
	if quiet, err := unreadAlert(ctx, d, siteErrorsKey(site.ID)); err != nil || quiet {
		return err
	}
	title := fmt.Sprintf("The site %s has %d new errors", site.Name, count)
	if count == 1 {
		title = "The site " + site.Name + " has a new error"
	}
	return RaiseAlert(ctx, d, Alert{
		Key: siteErrorsKey(site.ID), SiteID: &site.ID, Severity: "warning", Title: title, Cause: strconv.FormatInt(newest, 10),
		Detail: "They were not there before. The errors of the site show the file and the line. Mark them as done or ignored, and this alert closes.",
	})
}

// unreadAlert: one message is enough until somebody has looked, or a visitor could send one each hour.
func unreadAlert(ctx context.Context, d *Deps, key string) (bool, error) {
	open, err := d.Store.OpenAlert(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	read, err := d.Store.AlertWasRead(ctx, open.ID)
	return !read && err == nil, err
}

// ClearSiteErrorsAlert closes the alert when no error is open that is worth one.
func ClearSiteErrorsAlert(ctx context.Context, d *Deps, siteID int64) error {
	rows, err := d.Store.ListSiteErrors(ctx, siteID)
	if err != nil {
		return err
	}
	for _, e := range rows {
		if serious(e) {
			return nil
		}
	}
	return ClearAlert(ctx, d, siteErrorsKey(siteID))
}

// forgetSiteErrors runs when the feature is switched off. Nobody hears "solved" for an alert that was only dropped.
func forgetSiteErrors(ctx context.Context, st *store.Store) error {
	var dropped []db.Alert
	err := st.Tx(ctx, func(q *db.Queries) error {
		dropped = nil
		sites, err := q.ListSites(ctx)
		if err != nil {
			return err
		}
		for _, site := range sites {
			closed, err := q.ResolveAlert(ctx, db.ResolveAlertParams{ResolvedAt: time.Now().Unix(), Key: siteErrorsKey(site.ID)})
			if err != nil {
				return err
			}
			dropped = append(dropped, closed...)
		}
		return errors.Join(q.DeleteAllSiteErrors(ctx), q.DeleteAllSiteErrorReads(ctx))
	})
	if err != nil {
		return fmt.Errorf("forget the errors of the sites: %w", err)
	}
	for _, a := range dropped {
		err = errors.Join(err, publishAlert(ctx, &Deps{Store: st}, a.ID, a.SiteID, false))
	}
	return err
}

func init() {
	Handle(siteErrorsJob, readSiteErrors)
	Every("site errors", time.Hour, planSiteErrors)
}
