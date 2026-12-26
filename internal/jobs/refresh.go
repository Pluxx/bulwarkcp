package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"bulwarkcp/internal/panelupdate"
	"bulwarkcp/internal/store/db"
)

// After an update of the panel each site is applied once more, one after the other: only then does it get the sandbox and the rules
// of the new version. A site that fails goes on as it was, and an alert names it.

const (
	refreshKind    = "site.refresh"
	refreshSetting = "sites_refreshed"
)

// agentProgram renders everything that belongs to a site, so another one can mean other files.
var agentProgram = "/usr/lib/bulwarkcp/bulwarkcp-agent"

type refreshProgress struct {
	Agent    string `json:"agent"`
	LastSite int64  `json:"last_site"` // sites are taken in the order of their ID
	Complete bool   `json:"complete"`
}

func refreshAlertKey(siteID int64) string { return fmt.Sprintf("site:refresh:%d", siteID) }

func agentHash() (string, error) {
	f, err := os.Open(agentProgram)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// refreshNext queues the next site, or notes that all are done. agent is the hash of the program that runs now.
func refreshNext(ctx context.Context, d *Deps, agent string) error {
	if running, err := panelupdate.Current(); err != nil || running != nil { // it may go back to the old version
		return err
	}
	p, err := loadRefresh(ctx, d)
	if err != nil {
		return err
	}
	if p.Agent != agent {
		p = refreshProgress{Agent: agent}
	}
	if p.Complete {
		return nil
	}
	site, err := siteToRefresh(ctx, d, p.LastSite)
	if err != nil {
		return err
	}
	if site == nil {
		p.Complete = true
		return saveRefresh(ctx, d, p)
	}
	if err := saveRefresh(ctx, d, p); err != nil { // also when a job of the round before still waits, which then continues this one
		return err
	}
	if queued, err := refreshQueued(ctx, d, site.ID); err != nil || queued {
		return err
	}
	_, err = Enqueue(ctx, d.Store.Queries, d.Box, Spec{
		Kind: refreshKind, Title: "Bring to the new version of the panel: " + site.Name, Lock: SiteLock(site.ID), Actor: "system",
		SiteID: &site.ID, Args: SiteArgs{SiteID: site.ID},
	})
	if err == nil {
		Wake()
	}
	return err
}

func loadRefresh(ctx context.Context, d *Deps) (p refreshProgress, err error) {
	raw, err := d.Store.Setting(ctx, refreshSetting)
	if err != nil || raw == "" {
		return p, err
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return p, fmt.Errorf("setting %s: %w", refreshSetting, err)
	}
	return p, nil
}

func saveRefresh(ctx context.Context, d *Deps, p refreshProgress) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return d.Store.SetSetting(ctx, db.SetSettingParams{Key: refreshSetting, Value: string(raw)})
}

// siteToRefresh leaves out those in the trash, those that another job is about to apply, and failed ones, which need a person.
func siteToRefresh(ctx context.Context, d *Deps, after int64) (*db.Site, error) {
	sites, err := d.Store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(sites, func(a, b db.Site) int { return int(a.ID - b.ID) })
	for _, s := range sites {
		if s.ID > after && refreshable(s) {
			return &s, nil
		}
	}
	return nil, nil
}

func refreshable(s db.Site) bool {
	return s.TrashID == "" && (s.State == "active" || s.State == "suspended")
}

func refreshQueued(ctx context.Context, d *Deps, siteID int64) (bool, error) {
	for _, state := range []string{"queued", "running"} {
		found, err := d.Store.ListJobs(ctx, db.ListJobsParams{SiteID: siteID, State: state})
		if err != nil || slices.ContainsFunc(found, func(j db.Job) bool { return j.Kind == refreshKind }) {
			return true, err
		}
	}
	return false, nil
}

func refreshSite(ctx context.Context, r *Run, a SiteArgs) error {
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil {
		return err
	}
	if refreshable(site) {
		if err = refreshFiles(ctx, r, site); ctx.Err() != nil { // it gets another try
			return err
		}
	}
	clean := context.WithoutCancel(ctx)
	if err != nil {
		err = errors.Join(err, RaiseAlert(clean, r.Deps, Alert{
			Key: refreshAlertKey(site.ID), Severity: "warning", SiteID: &site.ID,
			Title:  "The site " + site.Name + " could not be brought to the new version of the panel",
			Detail: "It goes on as before, without the protection that the new version adds. Correct its settings and save them again. The reason: " + outsideReason(err),
		}))
	}
	return errors.Join(err, refreshDone(clean, r.Deps, site.ID))
}

func refreshFiles(ctx context.Context, r *Run, site db.Site) error {
	if err := ApplySite(ctx, r, site.ID); err != nil {
		return err
	}
	if site.State == "suspended" { // resuming it applies them
		return nil
	}
	if err := applyAllCron(ctx, r, site); err != nil {
		return fmt.Errorf("its scheduled commands: %w", err)
	}
	return nil
}

func refreshDone(ctx context.Context, d *Deps, siteID int64) error {
	p, err := loadRefresh(ctx, d)
	if err != nil || p.Agent == "" {
		return err
	}
	next, err := siteToRefresh(ctx, d, p.LastSite)
	if err != nil {
		return err
	}
	if next == nil || next.ID >= siteID { // else the job is from the round of an older version, and sites before it still wait
		p.LastSite = max(p.LastSite, siteID)
		if err := saveRefresh(ctx, d, p); err != nil {
			return err
		}
	}
	return refreshNext(ctx, d, p.Agent)
}

func init() {
	Handle(refreshKind, refreshSite)
	agent := "" // the worker restarts with each update, so once is enough
	Every("refresh sites", 10*time.Minute, func(ctx context.Context, d *Deps) (err error) {
		if agent == "" {
			if agent, err = agentHash(); err != nil {
				return fmt.Errorf("read the agent's program: %w", err)
			}
		}
		return refreshNext(ctx, d, agent)
	})
}
