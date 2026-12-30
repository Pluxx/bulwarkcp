package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

// grows lists the jobs that write many files, after which the size of the site is measured again.
var grows = map[string]bool{
	"site.create": true, "site.clone": true, "site.push": true, "site.wordpress": true, wordPressUpdates: true, "site.app": true, "site.deploy": true, "site.restore": true,
	"backup.restore": true, EmptyFileTrash: true, "file.extract": true, "file.archive": true, FetchKind: true, DriveCopyKind: true, "database.dump": true,
}

// measureSites counts the files of sites, and with storage limits also what they have elsewhere, such as in /tmp.
func measureSites(ctx context.Context, d *Deps, sites ...db.Site) error {
	charged := func(context.Context, *Deps) (map[string]int64, error) { return nil, nil }
	if features.Enabled(ctx, d.Store, quotaFeature) {
		charged = chargedSites
	}
	uncounted, err := measureWith(ctx, d, sites, charged)
	return errors.Join(append(uncounted, err)...)
}

// measureWith asks for charged after the count: the sum of all sites is then never less than what their limits start from. uncounted are
// the sites whose files could not be counted. For them the kernel's number counts, but not less than what was known before.
func measureWith(ctx context.Context, d *Deps, sites []db.Site, charged func(context.Context, *Deps) (map[string]int64, error)) (uncounted []error, err error) {
	sizes := map[int64]int64{}
	for _, site := range sites {
		if site.State == "trashed" {
			continue
		}
		size, err := d.Agent.SiteDisk(ctx, ops.SiteDiskIn{Name: site.Name})
		if ctx.Err() != nil {
			return uncounted, ctx.Err()
		}
		if err != nil {
			uncounted = append(uncounted, uncountedError(site.Name, err))
			continue
		}
		sizes[site.ID] = size.Bytes
	}
	used, err := charged(ctx, d)
	if err != nil {
		return uncounted, err
	}
	quotaNotes.Lock()
	defer quotaNotes.Unlock()
	var errs []error
	for _, site := range sites {
		size, counted := sizes[site.ID]
		charge, known := used[site.Name]
		if site.State == "trashed" || !counted && !known {
			continue
		}
		var kernel *int64
		if known {
			kernel = &charge
		}
		if !counted {
			size = site.DiskBytes
		}
		if err := storeMeasure(ctx, d, site, size, kernel); err != nil {
			errs = append(errs, err)
		}
	}
	return uncounted, errors.Join(errs...)
}

// uncountedError tells a site with too many files from a server that can't count.
func uncountedError(site string, err error) error {
	if ops.ErrorCode(err) == "canceled" { // the agent's time was up
		return fmt.Errorf("%s has too many files to count them in time", site)
	}
	return fmt.Errorf("the files of %s could not be counted because of a problem of the server: %w", site, err)
}

// storeMeasure needs quotaNotes.
func storeMeasure(ctx context.Context, d *Deps, site db.Site, size int64, kernel *int64) error {
	if kernel != nil {
		size = max(size, *kernel)
	}
	err := d.Store.Tx(ctx, func(q *db.Queries) error {
		if kernel != nil {
			note, err := readQuotaNote(ctx, q, site.ID)
			if err != nil {
				return err
			}
			if !note.Measured || note.Used != *kernel {
				note.Measured, note.Used = true, *kernel
				if err := writeQuotaNote(ctx, q, site.ID, note); err != nil {
					return err
				}
			}
		}
		if size == site.DiskBytes {
			return nil
		}
		return q.SetSiteDisk(ctx, db.SetSiteDiskParams{DiskBytes: size, ID: site.ID})
	})
	if err != nil || size == site.DiskBytes {
		return err
	}
	return events.Publish(ctx, d.Store, events.Event{Type: "site", SiteID: &site.ID, Data: map[string]any{"id": site.ID}})
}

const measureLimit = 15 * time.Minute

// measureAfter runs once the job is over, so nobody waits for it. If it fails, the daily measurement makes up for it.
func measureAfter(ctx context.Context, d *Deps, job db.Job) {
	// A copy from a drive keeps what it has copied, also when it fails later or is canceled.
	if job.State != "done" && job.Kind != DriveCopyKind || job.SiteID == nil || !grows[job.Kind] {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, measureLimit)
	defer cancel()
	site, err := d.Store.GetSite(ctx, *job.SiteID)
	if err == nil {
		err = errors.Join(measureSites(ctx, d, site), syncQuotas(ctx, d))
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
		if err := measureSites(ctx, r.Deps, site); err != nil {
			if ctx.Err() != nil {
				return err
			}
			r.Printf("%v", err)
		}
	}
	return syncQuotas(ctx, r.Deps)
}

func init() {
	Handle("site.sizes", measureAll)
	// A job, because counting the files of large sites takes a while.
	Every("site sizes", 24*time.Hour, func(ctx context.Context, d *Deps) error {
		sites, err := d.Store.ListSites(ctx)
		if err != nil || len(sites) == 0 {
			return err
		}
		return enqueueAndWake(ctx, d, Spec{Kind: "site.sizes", Title: "Measure the disk space of all sites", Lock: "site-sizes", Actor: "system", Args: struct{}{}})
	})
}
