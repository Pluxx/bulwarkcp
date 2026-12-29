package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
)

// trashFileDays is how long a deleted file stays in the trash of its site.
const trashFileDays = 7

const (
	EmptyFileTrash  = "file.trash_empty"
	expireFileTrash = "file.trash_expire"
)

func emptySiteTrash(ctx context.Context, r *Run, a SiteArgs) error {
	site, err := liveSite(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	out, err := r.Agent.FileTrashDrop(ctx, ops.FileTrashDropIn{Site: site.Name, All: true})
	if err != nil {
		return err
	}
	r.Result = fmt.Sprintf("%d entries deleted for good", out.Removed)
	return nil
}

// expireTrash goes through all sites. One that fails does not hold up the others.
func expireTrash(ctx context.Context, r *Run, _ struct{}) error {
	sites, err := r.Store.ListSites(ctx)
	if err != nil {
		return err
	}
	before := time.Now().AddDate(0, 0, -trashFileDays).Unix()
	var failures []error
	removed := 0
	for _, site := range sites {
		if site.State == "trashed" {
			continue
		}
		out, err := r.Agent.FileTrashDrop(ctx, ops.FileTrashDropIn{Site: site.Name, Before: before})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && ops.ErrorCode(err) != "not_found" {
			failures = append(failures, fmt.Errorf("%s: %w", site.Name, err))
		}
		removed += out.Removed
	}
	r.Result = fmt.Sprintf("%d old entries deleted", removed)
	return errors.Join(failures...)
}

func init() {
	Handle(EmptyFileTrash, emptySiteTrash)
	Handle(expireFileTrash, expireTrash)
	Every("file trash", 12*time.Hour, func(ctx context.Context, d *Deps) error {
		sites, err := d.Store.ListSites(ctx)
		if err != nil || len(sites) == 0 {
			return err
		}
		return enqueueAndWake(ctx, d, Spec{Kind: expireFileTrash, Title: "Empty old files from the trash of all sites", Lock: "file-trash", Actor: "system", Args: struct{}{}})
	})
}
