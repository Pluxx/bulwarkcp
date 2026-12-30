package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

const trashDir = render.SitesDir + ".trash/"

func init() {
	Helpers["site-kill"] = func([]string) error {
		if os.Geteuid() == 0 {
			return errors.New("refusing to run as root")
		}
		err := syscall.Kill(-1, syscall.SIGKILL) // every process of this user except this one
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
}

// trashFolder contains the site's name, so an id never leads to the files of another site.
func trashFolder(id, site string) string { return trashDir + id + "-" + site }

func (a *Agent) SiteTrash(ctx context.Context, in ops.SiteTrashIn) (out ops.SiteTrashOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	home, target := render.SitesDir+in.Name, trashFolder(in.TrashID, in.Name)
	if _, err := os.Lstat(home); errors.Is(err, fs.ErrNotExist) {
		return out, proto.Errorf("not_found", "there is no site %s", in.Name)
	} else if err != nil {
		return out, err
	}
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		return out, proto.Errorf("conflict", "this trash id is in use")
	}
	if err := a.removeVhost(ctx, in.Name); err != nil {
		return out, err
	}
	timers, err := cronTimers(in.Name)
	if err != nil {
		return out, err
	}
	before, err := unitStates(ctx, timers...)
	if err != nil {
		return out, errors.Join(err, a.bringBack(ctx, in.Name, nil))
	}
	var tx fsx.Txn
	err = takeOffline(ctx, in.Name, &tx)
	if err == nil {
		err = moveDeployFiles(&tx, liveDeployFiles(in.Name), trashedDeployFiles(in.TrashID, in.Name))
	}
	if err == nil {
		err = a.freePorts(ctx)
	}
	if err == nil {
		err = moveSite(home, target)
	}
	if err != nil {
		return out, errors.Join(err, tx.Rollback(), a.bringBack(ctx, in.Name, before))
	}
	tx.Commit()
	return out, errors.Join(removeBelow(render.RunDir, in.Name), removePageCache(in.Name))
}

func liveDeployFiles(site string) []string { return []string{deployKeyFile(site), siteHostsFile(site)} }

// trashedDeployFiles: a new site of the same name must not get the key of the one in the trash.
func trashedDeployFiles(id, site string) []string {
	at := sshDir + "/trash/" + id + "-" + site
	return []string{at + ".key", at + ".hosts"}
}

// moveDeployFiles leaves out what isn't there.
func moveDeployFiles(tx *fsx.Txn, from, to []string) error {
	for i := range from {
		data, err := os.ReadFile(from[i])
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := ensureConfigDir(filepath.Dir(to[i])); err != nil {
			return err
		}
		if _, err := tx.Write(to[i], data, 0o600, 0); err != nil {
			return err
		}
		if _, err := tx.Remove(from[i]); err != nil {
			return err
		}
	}
	return nil
}

func (a *Agent) freePorts(ctx context.Context) error {
	unlock, err := a.lockLocalPorts(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return syncLocalPorts(ctx)
}

// bringBack puts a site online again that could not move to the trash. The caller has restored its files, except the vhost.
func (a *Agent) bringBack(ctx context.Context, name string, timers map[string]unitState) error {
	site, err := readSite(name)
	if err != nil {
		return nil //nolint:nilerr // nothing was online
	}
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), bringBackTimeout)
	defer cancel()
	account, err := lookupSite(name)
	if err == nil {
		err = errors.Join(systemctl(undo, "daemon-reload"), a.applySite(undo, site, account))
	}
	for timer, was := range timers {
		if was.enabled {
			err = errors.Join(err, systemctl(undo, "enable", "--now", timer))
		}
	}
	if err != nil {
		return fmt.Errorf("bring the site back online: %w", err)
	}
	return nil
}

// moveSite renames a folder within /srv/sites.
func moveSite(from, to string) error {
	root, err := os.OpenRoot(render.SitesDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Rename(strings.TrimPrefix(from, render.SitesDir), strings.TrimPrefix(to, render.SitesDir))
}

// takeOffline removes everything root owns for a site besides its vhost. It also works when parts are missing. The caller ends tx.
func takeOffline(ctx context.Context, name string, tx *fsx.Txn) error {
	if err := removeSFTPKeys(name, tx); err != nil { // first, so that nobody signs in while the processes end
		return err
	}
	units := siteUnits(name)
	crons, err := filepath.Glob(unitDir + "bulwarkcp-cron-" + name + "-*")
	if err != nil {
		return err
	}
	for _, file := range crons {
		units = append(units, filepath.Base(file))
	}
	if err := endWorkers(ctx, name); err != nil {
		return err
	}
	states, err := unitStates(ctx, units...)
	if err != nil {
		return err
	}
	for _, unit := range units {
		if states[unit].loaded {
			if err := systemctl(ctx, "disable", "--now", unit); err != nil {
				return err
			}
		}
	}
	if err := systemctl(ctx, "stop", render.SliceUnit(name)); err != nil {
		return err
	}
	if account, err := lookupSite(name); err == nil {
		if err := endProcesses(ctx, name, account.uid); err != nil {
			return err
		}
	}

	workers, err := workerFiles(name)
	if err != nil {
		return err
	}
	files := slices.Concat(render.SitePaths(name), workers, []string{statePath(name)})
	for _, file := range crons {
		files = append(files, stampPath(filepath.Base(file)))
	}
	for _, file := range append(files, crons...) {
		if _, err := tx.Remove(file); err != nil {
			return err
		}
	}
	return systemctl(ctx, "daemon-reload")
}

func removeSFTPKeys(name string, tx *fsx.Txn) error {
	for _, folder := range []string{activeKeys, parkedKeys} {
		if _, err := tx.Remove(folder + siteUser(name)); err != nil {
			return err
		}
	}
	return nil
}

func (a *Agent) removeVhost(ctx context.Context, name string) error {
	unlock, err := a.lockNginx(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	var tx fsx.Txn
	removed, err := tx.Remove(render.VhostPath(name))
	if err != nil || !removed {
		return err
	}
	if err := testNginx(ctx, render.VhostPath(name)); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if err := loadNginx(ctx, false); err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
		defer cancel()
		return errors.Join(err, tx.Rollback(), loadNginx(undo, false))
	}
	tx.Commit()
	return nil
}

const bringBackTimeout = 2 * time.Minute

const killTimeout = 5 * time.Second

// killSite ends what systemd doesn't know, such as SFTP sessions.
func killSite(ctx context.Context, name string) {
	ctx, cancel := context.WithTimeout(ctx, killTimeout)
	defer cancel()
	_, _ = exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"site-kill"}, User: "s_" + name})
}

// removeBelow deletes a tree inside a folder only root can change. os.Root never follows links, also not when the
// site swaps folders meanwhile.
func removeBelow(dir, name string) error {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(name)
}

func (a *Agent) SiteRestore(ctx context.Context, in ops.SiteRestoreIn) (out ops.SiteRestoreOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	home, source := render.SitesDir+in.Name, trashFolder(in.TrashID, in.Name)
	if st, err := os.Lstat(source); err != nil || !st.IsDir() {
		return out, proto.Errorf("not_found", "the trash has no such site")
	}
	if _, err := lookupSite(in.Name); err != nil {
		return out, err
	}
	if _, err := os.Lstat(home); !errors.Is(err, fs.ErrNotExist) {
		return out, proto.Errorf("conflict", "there is a new site %s", in.Name)
	}
	var tx fsx.Txn
	err = moveDeployFiles(&tx, trashedDeployFiles(in.TrashID, in.Name), liveDeployFiles(in.Name))
	if err == nil {
		err = moveSite(source, home)
	}
	if err != nil {
		return out, errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	return out, nil
}

func (a *Agent) SitePurge(ctx context.Context, in ops.SitePurgeIn) (out ops.SitePurgeOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	folder := trashFolder(in.TrashID, in.Name)
	_, inTrash := os.Lstat(folder)
	_, noUser := lookupSite(in.Name)
	kept, err := siteFolders(in.Name, folder)
	if err != nil {
		return out, err
	}
	// Without a folder, only the user of an interrupted purge can be left.
	if inTrash != nil && (noUser != nil || kept) {
		return out, proto.Errorf("not_found", "the trash has no such site")
	}
	if !kept {
		killSite(ctx, in.Name)
	}
	if err := removeBelow(trashDir, filepath.Base(folder)); err != nil {
		return out, err
	}
	var tx fsx.Txn
	for _, file := range trashedDeployFiles(in.TrashID, in.Name) {
		if _, err := tx.Remove(file); err != nil {
			return out, err
		}
	}
	if kept {
		return out, nil // a newer site or another trashed copy uses the same user
	}
	if err := forgetMailCounts(in.Name); err != nil {
		return out, err
	}
	if err := forgetQuota(ctx, in.Name); err != nil {
		return out, err
	}
	for _, file := range liveDeployFiles(in.Name) {
		if _, err := tx.Remove(file); err != nil {
			return out, err
		}
	}
	return out, a.releaseTenant(ctx, siteUser(in.Name), func() error { return deleteSiteUser(ctx, in.Name) })
}

// siteFolders reports whether a site has files besides the given folder.
func siteFolders(name, except string) (bool, error) {
	if exists(render.SitesDir + name) {
		return true, nil
	}
	copies, err := filepath.Glob(trashDir + "????????-????????-" + name)
	return slices.ContainsFunc(copies, func(c string) bool { return c != except }), err
}

func deleteSiteUser(ctx context.Context, name string) error {
	_, err := lookupSite(name)
	if errors.As(err, new(user.UnknownUserError)) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Userdel, Args: []string{"s_" + name}})
	return err
}
