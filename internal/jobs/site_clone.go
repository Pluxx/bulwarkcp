package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// The agent's names for the files that a copy replaced, and for the new ones until they are in place.
const keptPrefix, receivedPrefix = ".before-clone-", ".bcp-clone-"

// keptName is what the agent calls the folder with the replaced files. The site controls the listing, so nothing else gets through.
var keptName = regexp.MustCompile(`^\.before-clone-\d{14}$`)

// applyOffline puts up the holding page and stops the app, without changing the stored state.
func applyOffline(ctx context.Context, r *Run, site db.Site) error {
	want, err := siteconf.Build(ctx, r.Store.Queries, r.Box, site)
	if err != nil {
		return err
	}
	want.Suspended = true
	_, err = r.Agent.SiteApply(ctx, ops.SiteApplyIn{Site: want})
	return err
}

type databasePair struct{ from, to db.Database }

func clonePairs(ctx context.Context, r *Run, copies []DatabaseCopy) (pairs []databasePair, swaps []DatabaseSwap, err error) {
	access := func(id int64) (db.Database, DatabaseAccess, error) {
		d, err := r.Store.GetDatabase(ctx, id)
		if err != nil {
			return d, DatabaseAccess{}, err
		}
		password, err := DatabasePassword(r.Box, d)
		return d, DatabaseAccess{Name: d.Name, User: d.Username, Password: password}, err
	}
	for _, c := range copies {
		from, old, err := access(c.From)
		if err != nil {
			return nil, nil, err
		}
		to, next, err := access(c.To)
		if err != nil {
			return nil, nil, err
		}
		pairs, swaps = append(pairs, databasePair{from, to}), append(swaps, DatabaseSwap{From: old, To: next})
	}
	return pairs, swaps, nil
}

// copyDatabase fills the copy's database. The dump goes into the copy's own backups folder.
func copyDatabase(ctx context.Context, r *Run, p databasePair, site string, left *CleanupArgs) error {
	if err := createDatabase(ctx, r, p.to); err != nil {
		return err
	}
	p.to.State = DatabaseActive
	file, err := dumpDatabase(ctx, r, p.from, site)
	if err != nil {
		return err
	}
	left.Dumps = append(left.Dumps, file)
	return loadDump(ctx, r, p.to, site, file)
}

// fillCopy does everything while the copy shows the holding page: files, their database access, then the data.
func fillCopy(ctx context.Context, r *Run, from, to db.Site, a CloneArgs, left *CleanupArgs) error {
	pairs, swaps, err := clonePairs(ctx, r, a.Databases)
	if err != nil {
		return err
	}
	if err := applyOffline(ctx, r, to); err != nil {
		return err
	}
	before, listed := keptFolders(ctx, r, to.Name)
	if err := copyFiles(ctx, r, from, to); err != nil {
		return err
	}
	if after, err := keptFolders(ctx, r, to.Name); listed == nil && err == nil {
		left.Folders = added(before, after)
	}
	if len(pairs) == 0 {
		return nil
	}
	changed, err := repointFiles(ctx, r, to, swaps)
	if err != nil {
		return err
	}
	if changed == 0 {
		r.Printf("No config file with the original's database was found. Check where the application keeps its database settings.")
	}
	for _, p := range pairs {
		if err := copyDatabase(ctx, r, p, to.Name, left); err != nil {
			return err
		}
	}
	return nil
}

// withoutWorkers: a copy starts without them, as without scheduled commands. They would take work from the queue of the original.
func withoutWorkers(ctx context.Context, r *Run, to db.Site) (db.Site, error) {
	c, err := siteconf.Parse(to)
	if err != nil || c.Workers == nil || len(*c.Workers) == 0 {
		return to, err
	}
	c.Workers = nil
	raw, err := json.Marshal(c)
	if err != nil {
		return to, err
	}
	err = r.Store.Tx(ctx, func(q *db.Queries) error { return StoreSiteConfig(ctx, q, r.Box, to.ID, string(raw)) })
	if err != nil {
		return to, fmt.Errorf("leave out the workers: %w", err)
	}
	to.Config = string(raw)
	r.Printf("The copy starts without the workers of the original. Add them in its settings once it has a queue of its own.")
	return to, nil
}

func cloneSite(ctx context.Context, r *Run, a CloneArgs) error {
	from, err := liveSite(ctx, r, a.FromID)
	if err != nil {
		return err
	}
	to, err := liveSite(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	if to, err = withoutWorkers(ctx, r, to); err != nil {
		return err
	}
	var left CleanupArgs
	err = fillCopy(ctx, r, from, to, a, &left)
	scheduleCleanup(context.WithoutCancel(ctx), r, to, left)
	if err == nil {
		err = ApplySite(ctx, r, to.ID)
	}
	if err != nil {
		failSite(context.WithoutCancel(ctx), r.Deps, to.ID, err)
		return err
	}
	if err := warnOldPort(r, from, to); err != nil {
		return err
	}
	r.Result = "The copy is ready."
	switch {
	case a.WithoutDatabases:
		r.Result += " Databases were not copied, and config files may still point at the database of " + from.Name + ". Change them before using the copy."
	case len(a.Databases) > 0:
		r.Result += " It has its own databases. WordPress and TYPO3 may store the old domain inside the database; change it there."
	}
	return nil
}

func setCron(ctx context.Context, r *Run, site db.Site, enabled bool) error {
	rows, err := r.Store.ListCronJobs(ctx, site.ID)
	if err != nil {
		return err
	}
	for _, c := range rows {
		if !enabled {
			c.Enabled = 0
		}
		if err := applyCron(ctx, r, site, c); err != nil {
			return err
		}
	}
	return nil
}

// keptFolders lists the folders in the app folder that hold files a clone or push replaced, oldest first.
func keptFolders(ctx context.Context, r *Run, site string) ([]string, error) {
	list, err := r.Agent.FileList(ctx, ops.FileListIn{Site: site, Path: "."})
	if err != nil {
		return nil, err
	}
	if list.Truncated {
		return nil, fmt.Errorf("the app folder of %s holds too many files and folders to look through. Move some into a folder of their own", site)
	}
	var names []string
	for _, e := range list.Entries {
		if e.Dir && keptName.MatchString(e.Name) {
			names = append(names, e.Name)
		}
	}
	slices.Sort(names)
	return names, nil
}

// added returns what only the second listing has: what our copy created, never what was there before.
func added(before, after []string) []string {
	return slices.DeleteFunc(slices.Clone(after), func(name string) bool { return slices.Contains(before, name) })
}

// replaced reports whether a copy that ended with an error had put the new files in place already. A canceled job hears nothing
// from the agent any more. An error means that the files are neither the old nor the new ones, or that nobody can tell.
func replaced(ctx context.Context, r *Run, live db.Site, before []string, cause error) (bool, error) {
	if ops.ErrorCode(cause) == ops.FilesReplaced {
		return true, nil
	}
	if err := applyOffline(ctx, r, live); err != nil { // waits for the copy, which holds the lock of the site
		return false, err
	}
	after, err := keptFolders(ctx, r, live.Name)
	created := added(before, after)
	if err != nil || len(created) == 0 {
		return false, err
	}
	kept := created[len(created)-1]
	list, err := r.Agent.FileList(ctx, ops.FileListIn{Site: live.Name, Path: "."})
	if err != nil {
		return false, err
	}
	half := receivedPrefix + strings.TrimPrefix(kept, keptPrefix)
	if slices.ContainsFunc(list.Entries, func(e ops.FileEntry) bool { return strings.HasPrefix(e.Name, half) }) {
		return false, fmt.Errorf("the copy stopped halfway. The files from before are in %s; move them back, then apply the site's settings again", kept)
	}
	return true, nil
}

// pushStaging replaces the live files while the live site is offline and its scheduled commands are stopped, so
// that nothing runs with the staging configuration.
func pushStaging(ctx context.Context, r *Run, a CloneArgs) error {
	staging, err := liveSite(ctx, r, a.FromID)
	if err != nil {
		return err
	}
	live, err := liveSite(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	if err := backUpIfWanted(ctx, r, live); err != nil {
		return err
	}
	saved, err := saveConfig(ctx, r, live)
	if err != nil {
		return err
	}
	online := func() error {
		clean := context.WithoutCancel(ctx)
		err := ApplySite(clean, r, live.ID)
		if err == nil {
			err = setCron(clean, r, live, true)
		}
		if err != nil {
			failSite(clean, r.Deps, live.ID, err)
		}
		return err
	}
	err = applyOffline(ctx, r, live)
	if err == nil {
		err = setCron(ctx, r, live, false)
	}
	var before []string
	if err == nil {
		before, err = keptFolders(ctx, r, live.Name)
	}
	if err == nil {
		err = copyFiles(ctx, r, staging, live)
		if err != nil {
			clean := context.WithoutCancel(ctx)
			done, unclear := replaced(clean, r, live, before, err)
			if unclear != nil {
				err = fmt.Errorf("%w; the live site stays offline: %w", err, unclear)
				failSite(clean, r.Deps, live.ID, err)
				return err
			}
			if done { // the staging config is live too: go on, and let online decide
				r.Printf("%v", err)
				err = nil
			}
		}
	}
	if err != nil {
		if back := online(); back != nil {
			return fmt.Errorf("%w; the live site could not be brought back: %w", err, back)
		}
		return err
	}
	after, unlisted := keptFolders(context.WithoutCancel(ctx), r, live.Name)
	created := added(before, after)
	if unlisted != nil {
		created = nil // what was there before is unknown, so nothing may be deleted
	}
	kept := ""
	if len(created) > 0 {
		kept = created[len(created)-1]
	}
	if err := saved.restore(context.WithoutCancel(ctx), r, live); err != nil {
		err = fmt.Errorf("the live site stays offline, because its own config files could not be put back. Copy them from %s, then apply its settings again: %w", kept, err)
		failSite(context.WithoutCancel(ctx), r.Deps, live.ID, err)
		return err
	}
	if err := online(); err != nil {
		return err
	}
	r.Result = "The staging files are live, with the live site's own config files. Databases were not pushed."
	if kept != "" {
		r.Result += " The previous files are in " + kept + "."
	}
	// Only now: after a failure above, that folder is the only copy of the live site's config.
	if len(created) > 0 {
		r.Result += fmt.Sprintf(" The panel deletes them after %d days.", leftoverDays)
		scheduleCleanup(context.WithoutCancel(ctx), r, live, CleanupArgs{Folders: created})
	}
	return nil
}
