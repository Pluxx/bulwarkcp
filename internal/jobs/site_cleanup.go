package jobs

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

const leftoverDays = 7

// CleanupArgs names exactly what a clone, push or restore created. Nothing else is ever deleted.
type CleanupArgs struct {
	SiteID  int64    `json:"site_id"`
	Folders []string `json:"folders,omitempty"` // in the app folder
	Dumps   []string `json:"dumps,omitempty"`   // below the site's folder
}

// scheduleCleanup queues a delayed job; canceling it keeps the files. It has no lock, because a waiting job would
// hold back every later job of the site.
func scheduleCleanup(ctx context.Context, r *Run, site db.Site, a CleanupArgs) {
	if len(a.Folders)+len(a.Dumps) == 0 {
		return
	}
	a.SiteID = site.ID
	due := time.Now().AddDate(0, 0, leftoverDays)
	_, err := Enqueue(ctx, r.Store.Queries, r.Box, Spec{
		Kind: "site.cleanup", Title: "Remove copied files left in " + site.Name + ", on " + due.Format(time.DateOnly),
		Actor: r.Job.Actor, UserID: r.Job.UserID, SiteID: &site.ID, Args: a, After: due,
	})
	if err != nil {
		r.Printf("The leftovers of the copy will not be deleted by themselves: %v", err)
		return
	}
	Wake()
}

func cleanupSite(ctx context.Context, r *Run, a CleanupArgs) error {
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // deleted with all its files
	}
	if err != nil {
		return err
	}
	if site.State == "trashed" { // it may come back
		scheduleCleanup(ctx, r, site, a)
		return nil
	}
	var problems []error
	for _, folder := range a.Folders {
		problems = append(problems, cleanupFolder(ctx, r, site, folder))
	}
	for _, file := range a.Dumps {
		cleanBackups(ctx, r, site.Name, file)
	}
	return errors.Join(problems...)
}

// cleanupFolder leaves a restored copy that somebody unpacked again since: that has a job of its own.
func cleanupFolder(ctx context.Context, r *Run, site db.Site, folder string) error {
	notes, err := readNotes(ctx, r.Store, site.ID)
	if err != nil {
		return err
	}
	for id := range notes.Copies {
		if copyFolder(id) == folder && notes.keeps(id) {
			r.Printf("%s was unpacked again and stays for now", folder)
			return nil
		}
	}
	return deleteFolder(ctx, r, site.Name, folder)
}

// deleteFolder is satisfied when the folder is already gone.
func deleteFolder(ctx context.Context, r *Run, site, folder string) error {
	_, err := r.Agent.FileDelete(ctx, ops.FileDeleteIn{Site: site, Path: folder})
	if ops.ErrorCode(err) == "not_found" {
		return nil
	}
	return err
}

func dropCopy(ctx context.Context, r *Run, site, folder string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	if err := deleteFolder(ctx, r, site, folder); err != nil {
		r.Printf("%s could not be deleted: %v", folder, err)
	}
}

func init() { Handle("site.cleanup", cleanupSite) }
