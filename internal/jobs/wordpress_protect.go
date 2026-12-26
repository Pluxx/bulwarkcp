package jobs

import (
	"context"
	"encoding/json"
	"fmt"

	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const protectWordPress = "wordpress.protect"

type protectWordPressArgs struct {
	SiteIDs []int64 `json:"site_ids"`
}

// ProtectWordPressSpec is for sites from before the panel knew these rules. Each one is applied by a job of its own, which goes back to
// the old settings when the server refuses the new ones.
func ProtectWordPressSpec(sites []int64) Spec {
	return Spec{Kind: protectWordPress, Title: "Protect the WordPress sites", Lock: "wordpress", Args: protectWordPressArgs{SiteIDs: sites}}
}

func protectWordPressSites(ctx context.Context, r *Run, a protectWordPressArgs) error {
	changed := 0
	for _, id := range a.SiteIDs {
		done, err := protectOneWordPress(ctx, r, id)
		if err != nil {
			return err
		}
		if done {
			changed++
		}
	}
	Wake()
	r.Result = fmt.Sprintf("Sites: %d", changed)
	return nil
}

func protectOneWordPress(ctx context.Context, r *Run, id int64) (changed bool, err error) {
	site, err := r.Store.GetSite(ctx, id)
	if err != nil || site.App != "wordpress" || site.State == "trashed" {
		return false, nil //nolint:nilerr // deleted in the meantime
	}
	err = r.Store.Tx(ctx, func(q *db.Queries) error {
		if site, err = q.GetSite(ctx, id); err != nil {
			return err
		}
		c, err := siteconf.Parse(site)
		if err != nil {
			return err
		}
		if changed = siteconf.ProtectWordPress(&c); !changed {
			return nil
		}
		if _, err := siteconf.BuildWith(ctx, q, r.Box, site, c); err != nil {
			r.Printf("%s: %v", site.Name, err)
			changed = false
			return nil
		}
		next, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if _, err := Enqueue(ctx, q, r.Box, Spec{
			Kind: "site.apply", Title: "Protect " + site.Name, Lock: SiteLock(id), SiteID: &id, Actor: r.Job.Actor, UserID: r.Job.UserID,
			Args: SiteArgs{SiteID: id, Previous: site.Config, Applied: string(next)},
		}); err != nil {
			return err
		}
		return StoreSiteConfig(ctx, q, r.Box, id, string(next))
	})
	return changed && err == nil, err
}

func init() { Handle(protectWordPress, protectWordPressSites) }
