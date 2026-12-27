package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/render"
)

const (
	backupFormat = "20060102150405"
	composerUndo = 15 * time.Minute // also after the request has ended
)

// composerServiceIn has the folders that the unit may write if it is confined to them.
type composerServiceIn struct {
	siteops.ComposerIn
	Confined []string `json:"confined"`
}

func init() {
	Helpers["composer"] = func([]string) error {
		return serviceJob(func(ctx context.Context, in composerServiceIn) error {
			root, err := os.OpenRoot(siteops.AppDir(in.Site))
			if err != nil {
				return answer(nil, err)
			}
			defer root.Close()
			if len(in.Confined) > 0 {
				if err := onlyWritable(in.Confined); err != nil {
					return answer(nil, err)
				}
			}
			return answer(siteops.Composer(ctx, root, in.ComposerIn, func(line string) { fmt.Fprintln(os.Stderr, line) }))
		})
	}
}

// composerJob needs the lock of the site. It names the writable folders only for a site whose other code is locked.
func composerJob(name, folder string) (job composerServiceIn, err error) {
	if err := notSuspended(name); err != nil { // Composer runs code of the site
		return job, err
	}
	site, err := readSite(name)
	if err != nil {
		return job, err
	}
	if site.Kind != "php" {
		return job, proto.Errorf("invalid", "the packages of Composer belong to a PHP site")
	}
	job.ComposerIn = siteops.ComposerIn{Site: name, Folder: folder, Docroot: docrootFrom(site.Docroot, folder), PHP: phpProgram(site)}
	if in := (render.SiteInput{Site: site}); in.Guarded() {
		job.Writable, job.Confined = site.WritablePaths, in.Writable()
	}
	return job, nil
}

// docrootFrom returns the public folder as the project sees it. "." is also for one that isn't below the project and needs no care there.
func docrootFrom(docroot, folder string) string {
	if folder = path.Clean(folder); folder == "." {
		return path.Clean(docroot)
	}
	below, _ := strings.CutPrefix(path.Clean(docroot), folder+"/")
	if below == path.Clean(docroot) {
		return "."
	}
	return below
}

// runComposer confines only the step "caches". The others have to write packages, or let scripts of the project write where they want.
func runComposer(ctx context.Context, job composerServiceIn, step string) (reply siteops.ComposerReply, err error) {
	if err := ensureJobHome(job.Site); err != nil {
		return reply, err
	}
	props := siteops.ComposerSandbox(job.Site, step != "outdated")
	if step == "caches" && len(job.Confined) > 0 {
		props = siteops.ConfinedSandbox(job.Site, job.Confined)
	} else {
		job.Confined = nil
	}
	job.Step = step
	err = askService(ctx, "composer", job, &reply, logLines(ctx), props)
	reply.Packages = reply.Clean()
	return reply, err
}

func (a *Agent) SiteComposerOutdated(ctx context.Context, in ops.SiteComposerOutdatedIn) (out ops.SiteComposerOutdatedOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	job, err := composerJob(in.Name, in.Folder)
	if err != nil {
		return out, err
	}
	reply, err := runComposer(ctx, job, "outdated")
	out.Packages = reply.Packages
	return out, err
}

// SiteComposerUpdate undoes every update that didn't get through, also when its service was killed. Locked code is only locked for the
// unit of the website, so this works there as well.
func (a *Agent) SiteComposerUpdate(ctx context.Context, in ops.SiteComposerUpdateIn) (out ops.SiteComposerUpdateOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	job, err := composerJob(in.Name, in.Folder)
	if err != nil {
		return out, err
	}
	before, err := runComposer(ctx, job, "recover")
	if before.Swapped {
		cachesAfterUndo(ctx, job)
	}
	if err != nil {
		return out, err
	}
	job.Backup = time.Now().UTC().Format(backupFormat)
	reply, err := runComposer(ctx, job, "update")
	changed := reply.Packages
	if err == nil && len(changed) > 0 {
		if _, err = runComposer(ctx, job, "caches"); err == nil {
			err = errors.Join(filesChanged(ctx, in.Name), ctx.Err()) // nobody would check and finish it
		}
	}
	if err != nil {
		return out, errors.Join(err, undoComposer(ctx, job))
	}
	if out.Changed = changed; len(changed) > 0 {
		out.Backup = job.Backup
	}
	return out, nil
}

// cachesAfterUndo: the packages worked like this before, so a problem here is only worth a line.
func cachesAfterUndo(ctx context.Context, job composerServiceIn) {
	if _, err := runComposer(ctx, job, "caches"); err != nil {
		progress(ctx, "After going back: %v", err)
	}
}

func undoComposer(ctx context.Context, job composerServiceIn) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), composerUndo)
	defer cancel()
	reply, err := runComposer(ctx, job, "undo")
	if err != nil {
		return fmt.Errorf("go back to the packages from before: %w", err)
	}
	if reply.Swapped {
		cachesAfterUndo(ctx, job)
	}
	return filesChanged(ctx, job.Site)
}

func (a *Agent) SiteComposerFinish(ctx context.Context, in ops.SiteComposerFinishIn) (out ops.SiteComposerFinishOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	job, err := composerJob(in.Name, in.Folder)
	if err != nil {
		return out, err
	}
	if job.Backup = in.Backup; in.Undo {
		return out, undoComposer(ctx, job)
	}
	_, err = runComposer(ctx, job, "drop")
	return out, err
}
