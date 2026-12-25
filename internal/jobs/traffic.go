package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/traffic"
)

// One run reads at most trafficReads parts of a site's log, about 60 MB, so that a busy site can't hold up the others. The
// next run goes on from there.
const (
	trafficReads = 100
	trafficPart  = 256 << 10 // a smaller part is the end of the log
)

func trafficKey(siteID int64) string { return fmt.Sprintf("traffic.cursor:%d", siteID) }

// trafficReader follows the access logs of all sites.
type trafficReader struct {
	sites map[int64]*traffic.Counter
	log   func(ctx context.Context, d *Deps, site string, from traffic.Cursor) ([]byte, traffic.Cursor, error)
}

func accessLog(ctx context.Context, d *Deps, site string, from traffic.Cursor) ([]byte, traffic.Cursor, error) {
	res, err := d.Agent.SiteAccessLog(ctx, ops.SiteAccessLogIn{Name: site, Inode: from.Inode, Offset: from.Offset})
	return res.Data, traffic.Cursor{Inode: res.Inode, Offset: res.Offset}, err
}

func (t *trafficReader) read(ctx context.Context, d *Deps, now time.Time) error {
	sites, err := d.Store.TrafficSites(ctx)
	if err != nil {
		return err
	}
	known := make(map[int64]*traffic.Counter, len(sites))
	var problems []error
	for _, site := range sites {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c := t.sites[site.ID]
		if c == nil {
			c = &traffic.Counter{}
			raw, err := d.Store.Setting(ctx, trafficKey(site.ID))
			if err != nil {
				return err
			}
			if raw != "" {
				if err := json.Unmarshal([]byte(raw), &c.Cursor); err != nil {
					return err
				}
			}
		}
		if c.Domains, err = siteDomains(site.Config); err != nil {
			return err
		}
		known[site.ID] = c
		if err := t.follow(ctx, d, site.ID, site.Name, c, now); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", site.Name, err))
		}
	}
	t.sites = known
	return errors.Join(problems...)
}

func siteDomains(config string) ([]string, error) {
	c, err := siteconf.Parse(db.Site{Config: config})
	return slices.Concat(c.Domains, c.RedirectDomains), err
}

// follow counts the new requests of one site, part by part, so that memory stays small.
func (t *trafficReader) follow(ctx context.Context, d *Deps, siteID int64, name string, c *traffic.Counter, now time.Time) error {
	for range trafficReads {
		data, next, err := t.log(ctx, d, name, c.Cursor)
		if err != nil {
			return err
		}
		if err := saveTraffic(ctx, d, siteID, c.Add(data, now), next); err != nil {
			return err
		}
		c.Cursor = next
		if len(data) < trafficPart {
			return nil
		}
	}
	d.Log.Warn("traffic: more requests than one run counts, the statistics lag behind", "site", name)
	return nil
}

// Paths per site and day, while the day runs and after it.
const (
	pathsToday = 2000
	pathsKept  = 200
)

func saveTraffic(ctx context.Context, d *Deps, siteID int64, b traffic.Batch, cursor traffic.Cursor) error {
	if len(b.Hours) == 0 {
		return nil
	}
	raw, err := json.Marshal(cursor)
	if err != nil {
		return err
	}
	return d.Store.Tx(ctx, func(q *db.Queries) error {
		for hour, h := range b.Hours {
			if err := q.AddTraffic(ctx, db.AddTrafficParams{
				SiteID: siteID, Hour: hour, Requests: h.Requests, Visitors: h.Visitors, Bytes: h.Bytes,
				S2xx: h.Status[1] + h.Status[2], S3xx: h.Status[3], S4xx: h.Status[4], S5xx: h.Status[5], MsTotal: h.Millis,
			}); err != nil {
				return err
			}
		}
		for slot, h := range b.Slots {
			if err := q.AddRequests(ctx, db.AddRequestsParams{
				SiteID: siteID, Step: slot.Step, At: slot.At, Domain: slot.Domain, Requests: h.Requests, Bytes: h.Bytes, MsTotal: h.Millis,
				S2xx: h.Status[1] + h.Status[2], S3xx: h.Status[3], S4xx: h.Status[4], S5xx: h.Status[5],
			}); err != nil {
				return err
			}
		}
		days := map[int64]bool{}
		for p := range b.Paths() {
			days[p.Day] = true
			if err := q.AddTopPath(ctx, db.AddTopPathParams{SiteID: siteID, Day: p.Day, Path: p.Path, Requests: p.Count, Errors: p.Errors}); err != nil {
				return err
			}
		}
		for day := range days {
			if err := q.TrimTopPaths(ctx, db.TrimTopPathsParams{SiteID: siteID, Day: day, Keep: pathsToday / 2, Above: pathsToday}); err != nil {
				return err
			}
			if days[day-86400] {
				continue
			}
			if err := q.TrimTopPaths(ctx, db.TrimTopPathsParams{SiteID: siteID, Day: day - 86400, Keep: pathsKept, Above: pathsKept}); err != nil {
				return err
			}
		}
		return q.SetSetting(ctx, db.SetSettingParams{Key: trafficKey(siteID), Value: string(raw)})
	})
}

func init() {
	t := &trafficReader{log: accessLog}
	Every("traffic", time.Minute, func(ctx context.Context, d *Deps) error {
		if !features.Enabled(ctx, d.Store, "traffic") {
			t.sites = nil
			return nil
		}
		return t.read(ctx, d, time.Now())
	})
	duringPurge = append(duringPurge, func(ctx context.Context, r *Run, site db.Site) error {
		return r.Store.DeleteTrafficCursor(ctx, trafficKey(site.ID))
	})
}
