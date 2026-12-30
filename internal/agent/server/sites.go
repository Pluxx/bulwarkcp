package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

// nginxLock is held by everything that changes nginx's config, because "nginx -t" tests all sites at once.
// Lock order: "site:…", nginxLock, then localPortsLock. No work in a site's files while holding the last two: the site
// could make every other site wait.
const nginxLock = "nginx"

const undoTimeout = time.Minute

func (a *Agent) SiteApply(ctx context.Context, in ops.SiteApplyIn) (out ops.SiteApplyOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Site.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if _, _, err := siteFiles(ctx, in.Site); err != nil { // before anything is created
		return out, err
	}
	_, missing := lookupSite(in.Site.Name)
	account, created, err := a.ensureSiteFolder(ctx, in.Site.Name)
	if err == nil {
		err = a.applySite(ctx, in.Site, account)
	}
	if err != nil && created {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
		defer cancel()
		undone := a.discardNewSite(undo, in.Site.Name)
		if undone == nil && errors.As(missing, new(user.UnknownUserError)) { // not a user of before, who may have left files elsewhere
			undone = a.giveBackSiteNumber(undo, account.uid)
		}
		err = errors.Join(err, undone)
	}
	return out, err
}

func siteFiles(ctx context.Context, site ops.Site) (render.SiteInput, []render.File, error) {
	input, err := planSite(ctx, site)
	if err != nil {
		return input, nil, err
	}
	files, err := render.SiteFiles(input)
	if err != nil {
		return input, nil, proto.Errorf("invalid", "%v", err)
	}
	return input, files, nil
}

// applySite works in the site's files before it takes the locks that all sites share, because the site can slow that down.
func (a *Agent) applySite(ctx context.Context, site ops.Site, account siteAccount) error {
	saved, readErr := readSite(site.Name)
	noCode := false
	var server render.Server
	if !site.Suspended { // nothing in the site's files may delay or prevent its suspension
		var err error
		if server, err = nginxServer(ctx); err != nil {
			return err
		}
		prepared, err := prepareSiteFiles(ctx, render.SiteInput{Site: site, Server: server}, "")
		if err != nil {
			return err
		}
		noCode = prepared.Empty
	}
	input, err := a.applyLocked(ctx, site, account, noCode)
	now, before := site, saved
	if err != nil { // the site is as it was
		now, before, input = saved, site, render.SiteInput{Site: saved, Server: server}
	}
	settlePageCache(ctx, site.Name, now)
	unused := publicFolderOf(before)
	if unused == publicFolderOf(now) {
		unused = ""
	}
	if err != nil && (readErr != nil || site.Suspended) || unused == "" && !now.Suspended {
		return err
	}
	// Only now, also for a suspended site: by then nothing in its files can hold up the suspension.
	if _, failed := prepareSiteFiles(context.WithoutCancel(ctx), input, unused); failed != nil {
		progress(ctx, "The web server may still have access to files of the site that aren't public: %v", failed)
	}
	return err
}

// applyLocked is the part that holds up other sites.
func (a *Agent) applyLocked(ctx context.Context, site ops.Site, account siteAccount, noCode bool) (input render.SiteInput, err error) {
	unlockNginx, err := a.lockNginx(ctx)
	if err != nil {
		return input, err
	}
	defer unlockNginx()
	unlockPorts, err := a.lockLocalPorts(ctx)
	if err != nil {
		return input, err
	}
	defer unlockPorts()
	input, files, err := siteFiles(ctx, site) // again: another site may have taken a domain or port meanwhile
	if err != nil {
		return input, err
	}
	return input, bringUp(ctx, input, files, account, noCode)
}

// publicFolderOf is the document root that nginx reads, or "".
func publicFolderOf(site ops.Site) string {
	if site.Kind == "static" || site.Kind == "php" {
		return site.Docroot
	}
	return ""
}

// bringUp needs nginxLock and localPortsLock. noCode: an app has nothing to run yet.
func bringUp(ctx context.Context, input render.SiteInput, files []render.File, account siteAccount, noCode bool) (err error) {
	change, err := beginChange(ctx, input, account)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, change.undo(ctx))
		}
	}()
	if err := change.write(files); err != nil {
		return err
	}
	if change.changed[render.VhostPath(input.Name)] {
		if err := testNginx(ctx, render.VhostPath(input.Name)); err != nil {
			return err
		}
	}
	ports := sitePorts(input.Site)
	extra, err := change.claimPorts(ctx, ports)
	if err != nil {
		return err
	}
	if err := change.units(ctx, noCode); err != nil {
		return err
	}
	if change.changed[render.VhostPath(input.Name)] {
		change.reloaded = true
		if err := loadNginx(ctx, false); err != nil {
			return err
		}
	}
	if err := change.retire(ctx); err != nil {
		return err
	}
	if extra { // nothing uses the previous port any more
		if err := change.loadPorts(ctx, ports); err != nil {
			return err
		}
	}
	if err := change.startWorkers(ctx); err != nil {
		return err
	}
	state, err := json.MarshalIndent(input.Site, "", "  ")
	if err != nil {
		return err
	}
	if _, err := change.tx.Write(statePath(input.Name), append(state, '\n'), 0o600, 0); err != nil {
		return err
	}
	change.tx.Commit()
	return nil
}

func statePath(site string) string { return configDir + "/sites/" + site + ".json" }

func readSite(name string) (site ops.Site, err error) {
	data, err := os.ReadFile(statePath(name))
	if errors.Is(err, fs.ErrNotExist) {
		return site, proto.Errorf("not_found", "there is no active site %s", name)
	}
	if err != nil {
		return site, err
	}
	if err := json.Unmarshal(data, &site); err != nil {
		return site, fmt.Errorf("saved state of %s: %w", name, err)
	}
	return site, nil
}

type siteAccount struct{ uid, gid int }

func lookupSite(name string) (siteAccount, error) {
	u, err := user.Lookup("s_" + name)
	if err != nil {
		return siteAccount{}, err
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err := errors.Join(err1, err2); err != nil {
		return siteAccount{}, err
	}
	if uid == 0 || gid == 0 || u.HomeDir != render.SitesDir+name {
		return siteAccount{}, proto.Errorf("conflict", "the system user s_%s belongs to something else", name)
	}
	return siteAccount{uid, gid}, nil
}

func (a *Agent) addSiteUser(ctx context.Context, name string) error {
	unlock, err := a.locks.lock(ctx, "site-users")
	if err != nil {
		return err
	}
	defer unlock()
	return siteNumbers.addUser(ctx, siteUser(name), render.SitesDir+name, "BulwarkCP site")
}

// giveBackSiteNumber is for a site that never came to be. Its processes could write only to its own folders, which are gone.
func (a *Agent) giveBackSiteNumber(ctx context.Context, uid int) error {
	unlock, err := a.locks.lock(ctx, "site-users")
	if err != nil {
		return err
	}
	defer unlock()
	return siteNumbers.giveBack(uid)
}

// ensureSiteFolder creates the user and the folders. created is true if the site had no folder before.
func (a *Agent) ensureSiteFolder(ctx context.Context, name string) (account siteAccount, created bool, err error) {
	account, err = lookupSite(name)
	if errors.As(err, new(user.UnknownUserError)) {
		if err = a.addSiteUser(ctx, name); err == nil {
			account, err = lookupSite(name)
		}
	}
	if err != nil {
		return account, false, err
	}
	home := render.SitesDir + name
	if err := os.Mkdir(home, 0o755); err == nil {
		created = true
	} else if !errors.Is(err, fs.ErrExist) {
		return account, false, err
	}
	for _, dir := range []struct {
		name     string
		mode     fs.FileMode
		uid, gid int
	}{
		{"app", 0o750, account.uid, account.gid},
		{"logs", 0o750, 0, account.gid},
		{"tmp", 0o700, account.uid, account.gid},
		{"home", 0o700, account.uid, account.gid}, // see siteops.HomeDir
		{"backups", 0o700, account.uid, account.gid},
		{".bulwarkcp", 0o755, 0, 0},
	} {
		// The parent belongs to root, so nobody can swap these folders.
		if err := ensureFolder(home+"/"+dir.name, dir.mode, dir.uid, dir.gid); err != nil {
			return account, created, err
		}
	}
	return account, created, nil
}

// ensureFolder leaves the mode and owner of an existing folder as they are.
func ensureFolder(path string, mode fs.FileMode, uid, gid int) error {
	return inParent(path, func(parent *os.Root, name string) error {
		err := parent.Mkdir(name, 0o700)
		if errors.Is(err, fs.ErrExist) {
			st, err := parent.Lstat(name)
			if err == nil && !st.IsDir() {
				err = proto.Errorf("conflict", "%s is not a folder", path)
			}
			return err
		}
		if err != nil {
			return err
		}
		return own(parent, name, mode, uid, gid)
	})
}

// setOwner is for folders whose parent only root can change.
func setOwner(path string, mode fs.FileMode, uid, gid int) error {
	return inParent(path, func(parent *os.Root, name string) error { return own(parent, name, mode, uid, gid) })
}

// own changes the owner first, because that clears special mode bits.
func own(parent *os.Root, name string, mode fs.FileMode, uid, gid int) error {
	return errors.Join(parent.Lchown(name, uid, gid), parent.Chmod(name, mode))
}

func inParent(path string, do func(parent *os.Root, name string) error) error {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	return do(parent, filepath.Base(path))
}

// discardNewSite removes what a failed first site.apply created.
func (a *Agent) discardNewSite(ctx context.Context, name string) error {
	killSite(ctx, name)
	err := errors.Join(removeBelow(render.SitesDir, name), removeBelow(render.RunDir, name), removePageCache(name))
	if err != nil {
		return err
	}
	kept, err := siteFolders(name, "")
	if err != nil || kept { // a trashed site of the same name uses this user
		return err
	}
	return a.releaseTenant(ctx, siteUser(name), func() error { return deleteSiteUser(ctx, name) })
}

// siteChange applies files and unit states and can take both back.
type siteChange struct {
	site     render.SiteInput
	account  siteAccount
	webGID   int
	tx       fsx.Txn
	changed  map[string]bool
	obsolete []string
	before   map[string]unitState
	timers   []string // of the scheduled commands
	workers  []string // of before and of the new settings
	reloaded bool
	retiring bool // the other PHP runtime answers until nginx has moved on
	ports    bool // the table of local ports was loaded
}

func beginChange(ctx context.Context, site render.SiteInput, account siteAccount) (*siteChange, error) {
	webGID, err := groupID(site.Server.Group)
	if err != nil {
		return nil, err
	}
	timers, err := cronTimers(site.Name)
	if err != nil {
		return nil, err
	}
	workers, err := enabledWorkers(site.Name)
	if err != nil {
		return nil, err
	}
	workers = append(workers, workerUnits(site.Site)...)
	slices.Sort(workers)
	c := &siteChange{site: site, account: account, webGID: webGID, changed: map[string]bool{}, timers: timers, workers: slices.Compact(workers)}
	c.before, err = unitStates(ctx, slices.Concat(c.unitNames(), c.workers)...)
	return c, err
}

func (c *siteChange) write(files []render.File) error {
	if c.site.FrankenPHP() {
		if err := ensureFolder(render.FrankenDir, 0o711, 0, 0); err != nil {
			return err
		}
	}
	workers, err := workerFiles(c.site.Name)
	if err != nil {
		return err
	}
	c.obsolete = append(render.SitePaths(c.site.Name), workers...)
	for _, f := range files {
		gid := map[render.Group]int{render.GroupSite: c.account.gid, render.GroupWeb: c.webGID}[f.Group]
		changed, err := c.tx.Write(f.Path, []byte(f.Content), f.Mode, gid)
		if err != nil {
			return err
		}
		c.changed[f.Path] = changed
		c.obsolete = slices.DeleteFunc(c.obsolete, func(p string) bool { return p == f.Path })
	}
	return nil
}

// claimPorts closes the site's ports to all others before its processes start. extra: the port of the previous version is
// still among them, because it answers until nginx has moved on.
func (c *siteChange) claimPorts(ctx context.Context, ports []publishedPort) (extra bool, err error) {
	claims, err := savedClaims()
	if err != nil {
		return false, err
	}
	all := joinPortLists(ports, claims[siteUser(c.site.Name)])
	return len(all) > len(ports), c.loadPorts(ctx, all)
}

func (c *siteChange) loadPorts(ctx context.Context, ports []publishedPort) error {
	claims, err := savedClaims()
	if err != nil {
		return err
	}
	claims[siteUser(c.site.Name)] = ports
	c.ports = true
	return applyClaims(ctx, &c.tx, claims, "")
}

func (c *siteChange) undo(ctx context.Context) error {
	if !c.tx.Dirty {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	progress(ctx, "Going back to the previous state")
	var errs []error
	for _, unit := range c.unitNames() {
		if !c.before[unit].loaded {
			_ = systemctl(ctx, "disable", "--now", unit) // fails if it was never written
		}
	}
	c.dropNewWorkers(ctx)
	errs = append(errs, c.tx.Rollback(), systemctl(ctx, "daemon-reload"))
	name := c.site.Name
	for socket, main := range map[string]string{render.SocketUnit(name): render.MainUnit(name), render.FrankenSocketUnit(name): render.FrankenUnit(name)} {
		if c.before[socket].active { // also when only this change has started the service
			_ = systemctl(ctx, "stop", main) // systemd does not restart a socket while its service runs
		}
	}
	if c.before[render.PageCacheSocketUnit(name)].active {
		_ = systemctl(ctx, "stop", render.PageCacheUnit(name))
	}
	for _, unit := range c.unitNames() {
		was := c.before[unit]
		if was.enabled {
			errs = append(errs, systemctl(ctx, "enable", unit))
		} else if was.loaded {
			_ = systemctl(ctx, "disable", unit)
		}
		if was.active {
			_ = systemctl(ctx, "reset-failed", unit)
			errs = append(errs, systemctl(ctx, "restart", unit))
		} else if was.loaded {
			errs = append(errs, systemctl(ctx, "stop", unit))
		}
	}
	if socket := render.PageCacheSocketUnit(name); c.before[socket].active { // not while the service of the socket runs
		errs = append(errs, systemctl(ctx, "stop", render.PageCacheUnit(name)), systemctl(ctx, "restart", socket))
	}
	if last, err := readSite(name); err == nil && last.Kind == "app" && c.before[render.MainUnit(name)].active {
		errs = append(errs, waitForPort(ctx, render.MainUnit(name), last.Port, c.account.uid))
	}
	errs = append(errs, c.undoWorkers(ctx))
	if c.reloaded {
		errs = append(errs, loadNginx(ctx, false))
	}
	if c.ports {
		errs = append(errs, loadLocalPorts(ctx))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("going back to the previous state: %w", err)
	}
	return nil
}

func (a *Agent) SitePreview(ctx context.Context, in ops.SitePreviewIn) (out ops.SitePreviewOut, err error) {
	_, files, err := siteFiles(ctx, in.Site)
	if err != nil {
		return out, err
	}
	out.Files, out.Current = []ops.ConfigFile{}, []ops.ConfigFile{}
	for _, f := range files {
		out.Files = append(out.Files, ops.ConfigFile{Path: f.Path, Content: render.Redact(f)})
	}
	workers, err := workerFiles(in.Site.Name)
	if err != nil {
		return out, err
	}
	for _, path := range append(render.SitePaths(in.Site.Name), workers...) {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return out, err
		}
		secret := path == render.EnvPath(in.Site.Name) || path == render.AuthPath(in.Site.Name)
		out.Current = append(out.Current, ops.ConfigFile{Path: path, Content: render.Redact(render.File{Content: string(data), Secret: secret})})
	}
	return out, nil
}
