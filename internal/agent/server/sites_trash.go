package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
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
	if err := takeOffline(ctx, in.Name); err != nil {
		return out, err
	}
	unlockPorts, err := a.lockLocalPorts(ctx)
	if err != nil {
		return out, err
	}
	defer unlockPorts()
	if err := syncLocalPorts(ctx, ""); err != nil { // its port is free again
		return out, err
	}
	return out, moveSite(home, target)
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

// takeOffline removes everything root owns for a site besides its vhost. It also works when parts are missing.
func takeOffline(ctx context.Context, name string) error {
	if err := removeSFTPKeys(name); err != nil { // first, so that nobody signs in while the processes end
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

	files := append(render.SitePaths(name), statePath(name))
	var tx fsx.Txn
	for _, file := range append(files, crons...) {
		if _, err := tx.Remove(file); err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}
	tx.Commit()
	return errors.Join(systemctl(ctx, "daemon-reload"), removeBelow(render.RunDir, name), removePageCache(name))
}

func removeSFTPKeys(name string) error {
	var tx fsx.Txn
	for _, folder := range []string{activeKeys, parkedKeys} {
		if _, err := tx.Remove(folder + siteUser(name)); err != nil {
			return errors.Join(err, tx.Rollback())
		}
	}
	tx.Commit()
	return nil
}

func (a *Agent) removeVhost(ctx context.Context, name string) error {
	unlock, err := a.locks.lock(ctx, nginxLock)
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
	return out, moveSite(source, home)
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
	if kept {
		return out, nil // a newer site or another trashed copy uses the same user
	}
	var tx fsx.Txn
	for _, file := range []string{deployKeyFile(in.Name), siteHostsFile(in.Name)} {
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
	if err != nil {
		return false, err
	}
	for _, c := range copies {
		if c != except {
			return true, nil
		}
	}
	return false, nil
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
