package jobs

import (
	"context"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/store/db"
)

// grows lists the jobs that write many files, after which the size of the site is measured again.
var grows = map[string]bool{
	"site.create": true, "site.clone": true, "site.push": true, "site.wordpress": true, wordPressUpdates: true, "site.app": true, "site.deploy": true, "site.restore": true,
	"backup.restore": true, "file.extract": true, "file.archive": true, "database.dump": true,
}

func measureSite(ctx context.Context, d *Deps, site db.Site) error {
	if site.State == "trashed" {
		return nil
	}
	size, err := d.Agent.SiteDisk(ctx, ops.SiteDiskIn{Name: site.Name})
	if err != nil || size.Bytes == site.DiskBytes {
		return err
	}
	if err := d.Store.SetSiteDisk(ctx, db.SetSiteDiskParams{DiskBytes: size.Bytes, ID: site.ID}); err != nil {
		return err
	}
	return events.Publish(ctx, d.Store, events.Event{Type: "site", SiteID: &site.ID, Data: map[string]any{"id": site.ID}})
}

// measureAfter runs once the job is over, so nobody waits for it. If it fails, the daily measurement makes up for it.
func measureAfter(ctx context.Context, d *Deps, job db.Job) {
	if job.State != "done" || job.SiteID == nil || !grows[job.Kind] {
		return
	}
	site, err := d.Store.GetSite(ctx, *job.SiteID)
	if err == nil {
		err = measureSite(ctx, d, site)
	}
	if err != nil && ctx.Err() == nil {
		d.Log.Warn("measure site", "site", *job.SiteID, "error", err)
	}
}

func measureAll(ctx context.Context, r *Run, _ struct{}) error {
	sites, err := r.Store.ListSites(ctx)
	if err != nil {
		return err
	}
	for _, site := range sites {
		if err := measureSite(ctx, r.Deps, site); err != nil {
			if ctx.Err() != nil {
				return err
			}
			r.Printf("%s could not be measured: %v", site.Name, err)
		}
	}
	return nil
}

func init() {
	Handle("site.sizes", measureAll)
	// A job, because counting the files of large sites takes a while.
	Every("site sizes", 24*time.Hour, func(ctx context.Context, d *Deps) error {
		sites, err := d.Store.ListSites(ctx)
		if err != nil || len(sites) == 0 {
			return err
		}
		_, err = Enqueue(ctx, d.Store.Queries, d.Box, Spec{Kind: "site.sizes", Title: "Measure the disk space of all sites", Lock: "site-sizes", Actor: "system", Args: struct{}{}})
		if err == nil {
			Wake()
		}
		return err
	})
}
