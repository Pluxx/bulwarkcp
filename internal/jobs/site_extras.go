package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// CloneArgs copies the files of FromID into SiteID.
type CloneArgs struct {
	SiteID int64 `json:"site_id"`
	FromID int64 `json:"from_id"`
	// Databases pairs each database of the original with the one prepared for the copy.
	Databases []DatabaseCopy `json:"databases,omitempty"`
	// WithoutDatabases is set when the original has databases that the copy doesn't get.
	WithoutDatabases bool `json:"without_databases,omitempty"`
}

type DatabaseCopy struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

type FileArgs struct {
	SiteID      int64    `json:"site_id"`
	WorkspaceID int64    `json:"workspace_id,omitempty"` // in place of a site
	Path        string   `json:"path"`
	Names       []string `json:"names,omitempty"` // entries of the folder Path, to pack together
}

// place is what the agent calls the site or workspace, see validate.FilePlace.
func (a FileArgs) place(ctx context.Context, r *Run) (string, error) {
	if a.WorkspaceID == 0 {
		site, err := liveSite(ctx, r, a.SiteID)
		return site.Name, err
	}
	w, err := r.Store.GetWorkspace(ctx, a.WorkspaceID)
	if err == nil && w.State != WorkspaceReady {
		err = fmt.Errorf("the workspace %s is not ready", w.Name)
	}
	return validate.WorkspaceMark + w.Name, err
}

// liveSite loads a site that jobs may work on.
func liveSite(ctx context.Context, r *Run, id int64) (db.Site, error) {
	site, err := r.Store.GetSite(ctx, id)
	if err == nil && site.State == "trashed" {
		err = fmt.Errorf("the site %s is in the trash", site.Name)
	}
	if err != nil {
		return site, err
	}
	if site.TrashID == "" {
		return site, nil
	}
	// The way to the trash was interrupted, perhaps after the server had taken the site offline.
	err = ApplySite(ctx, r, id)
	if err == nil {
		err = bringBack(ctx, r, site)
	}
	if err != nil {
		failSite(context.WithoutCancel(ctx), r.Deps, id, err)
		return site, err
	}
	return r.Store.GetSite(ctx, id)
}

// onlineSite loads a site whose own code may run.
func onlineSite(ctx context.Context, r *Run, id int64) (db.Site, error) {
	site, err := liveSite(ctx, r, id)
	if err == nil && site.State == "suspended" {
		err = fmt.Errorf("the site %s is suspended", site.Name)
	}
	return site, err
}

func copyFiles(ctx context.Context, r *Run, from, to db.Site) error {
	r.Printf("Copying files from %s to %s", from.Name, to.Name)
	_, err := r.Agent.SiteCloneFiles(ctx, ops.SiteCloneFilesIn{From: from.Name, To: to.Name})
	return err
}

// warnOldPort points out a start command that still names the original's port instead of reading PORT.
func warnOldPort(r *Run, from, to db.Site) error {
	before, err := siteconf.Parse(from)
	if err != nil {
		return err
	}
	after, err := siteconf.Parse(to)
	if err != nil {
		return err
	}
	old := strconv.Itoa(before.Port)
	if after.Kind == "app" && after.Port != before.Port && slices.ContainsFunc(after.Command, func(arg string) bool { return strings.Contains(arg, old) }) {
		r.Printf("The start command still names port %s, but the copy has to listen on %d. Use the PORT variable.", old, after.Port)
	}
	return nil
}

func syncSSHKeys(ctx context.Context, r *Run, site db.Site) error {
	rows, err := r.Store.ListSshKeys(ctx, site.ID)
	if err != nil {
		return err
	}
	keys := []string{}
	for _, k := range rows {
		keys = append(keys, k.PublicKey)
	}
	_, err = r.Agent.SiteSSHKeys(ctx, ops.SiteSSHKeysIn{Name: site.Name, Keys: keys})
	return err
}

// shellKeys makes reading the list and handing it to the agent one step, so that an older list never comes last.
var shellKeys sync.Mutex

// syncShellKeys hands over the keys of all sites that open a shell: they share one account.
func syncShellKeys(ctx context.Context, r *Run) error {
	shellKeys.Lock()
	defer shellKeys.Unlock()
	keys, err := r.Store.ListShellKeys(ctx)
	if err != nil {
		return err
	}
	_, err = r.Agent.SiteShellKeys(ctx, ops.SiteShellKeysIn{Keys: keys})
	return err
}

// shellKeysChanged does nothing while nobody can use the keys; switching the feature on brings the list up to date.
func shellKeysChanged(ctx context.Context, r *Run) error {
	if !features.Enabled(ctx, r.Store, "ssh") {
		return nil
	}
	return syncShellKeys(ctx, r)
}

func init() {
	// The trash removes keys and timers from the server, so a restored site needs them again.
	afterRestore = append(afterRestore, func(ctx context.Context, r *Run, site db.Site) error {
		if site.State == "suspended" { // resuming it starts the timers
			return syncSSHKeys(ctx, r, site)
		}
		return errors.Join(syncSSHKeys(ctx, r, site), applyAllCron(ctx, r, site))
	})
	Handle("site.ssh_keys", func(ctx context.Context, r *Run, a SiteArgs) error {
		site, err := liveSite(ctx, r, a.SiteID)
		if err != nil {
			return err
		}
		return errors.Join(syncSSHKeys(ctx, r, site), shellKeysChanged(ctx, r))
	})
	Handle("site.clone", cloneSite)
	Handle("site.push", pushStaging)
	Handle("file.archive", func(ctx context.Context, r *Run, a FileArgs) error {
		place, err := a.place(ctx, r)
		if err != nil {
			return err
		}
		_, err = r.Agent.FileArchive(ctx, ops.FileArchiveIn{Site: place, Path: a.Path, Names: a.Names})
		return err
	})
	Handle("file.extract", func(ctx context.Context, r *Run, a FileArgs) error {
		place, err := a.place(ctx, r)
		if err != nil {
			return err
		}
		_, err = r.Agent.FileExtract(ctx, ops.FileExtractIn{Site: place, Path: a.Path})
		return err
	})
}
