package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
)

// trashFileDays is how long a deleted file stays in the trash of its site or workspace.
const trashFileDays = 7

const (
	EmptyFileTrash  = "file.trash_empty"
	expireFileTrash = "file.trash_expire"
)

func emptyTrash(ctx context.Context, r *Run, a FileArgs) error {
	place, err := a.place(ctx, r)
	if err != nil {
		return err
	}
	out, err := r.Agent.FileTrashDrop(ctx, ops.FileTrashDropIn{Site: place, All: true})
	if err != nil {
		return err
	}
	r.Result = fmt.Sprintf("%d entries deleted for good", out.Removed)
	return nil
}

// trashPlaces are all sites and workspaces whose files can be reached.
func trashPlaces(ctx context.Context, d *Deps) (places []string, err error) {
	sites, err1 := d.Store.ListSites(ctx)
	workspaces, err2 := d.Store.ListWorkspaces(ctx)
	for _, site := range sites {
		if site.State != "trashed" {
			places = append(places, site.Name)
		}
	}
	for _, w := range workspaces {
		if w.State == WorkspaceReady {
			places = append(places, validate.WorkspaceMark+w.Name)
		}
	}
	return places, errors.Join(err1, err2)
}

// expireTrash goes through all of them. One that fails does not hold up the others.
func expireTrash(ctx context.Context, r *Run, _ struct{}) error {
	places, err := trashPlaces(ctx, r.Deps)
	if err != nil {
		return err
	}
	before := time.Now().AddDate(0, 0, -trashFileDays).Unix()
	var failures []error
	removed := 0
	for _, place := range places {
		out, err := r.Agent.FileTrashDrop(ctx, ops.FileTrashDropIn{Site: place, Before: before})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && ops.ErrorCode(err) != "not_found" {
			failures = append(failures, fmt.Errorf("%s: %w", strings.TrimPrefix(place, validate.WorkspaceMark), err))
		}
		removed += out.Removed
	}
	r.Result = fmt.Sprintf("%d old entries deleted", removed)
	return errors.Join(failures...)
}

func init() {
	Handle(EmptyFileTrash, emptyTrash)
	Handle(expireFileTrash, expireTrash)
	Every("file trash", 12*time.Hour, func(ctx context.Context, d *Deps) error {
		places, err := trashPlaces(ctx, d)
		if err != nil || len(places) == 0 {
			return err
		}
		return enqueueAndWake(ctx, d, Spec{Kind: expireFileTrash, Title: "Empty old files from the trash of all sites", Lock: "file-trash", Actor: "system", Args: struct{}{}})
	})
}
