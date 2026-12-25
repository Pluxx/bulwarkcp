package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/render"
)

const nginxLockFile = configDir + "/nginx/.lock"

// lockNginx also excludes setup, which is another process.
func (a *Agent) lockNginx(ctx context.Context) (unlock func(), err error) {
	free, err := a.locks.lock(ctx, nginxLock)
	if err != nil {
		return nil, err
	}
	release, err := lockNginxFile(ctx)
	if err != nil {
		free()
		return nil, err
	}
	return func() { release(); free() }, nil
}

func lockNginxFile(ctx context.Context) (unlock func(), err error) {
	f, err := os.OpenFile(nginxLockFile, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock nginx's config: %w", err)
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return nil, errors.Join(fmt.Errorf("lock nginx's config: %w", err), f.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(fmt.Errorf("nginx's config is still being changed: %w", ctx.Err()), f.Close())
		case <-time.After(startPoll):
		}
	}
}

// refreshVhosts brings the guards of this version to all sites with a single reload. It also reaches a site whose snippet this
// version would refuse. The caller loads nginx. If nginx refuses the new vhosts, the sites keep their old ones.
func refreshVhosts(ctx context.Context, server render.Server) (*fsx.Txn, error) {
	tx := &fsx.Txn{}
	sites, err := otherSites("")
	if err != nil {
		return tx, err
	}
	for _, site := range sites {
		if !exists(render.VhostPath(site.Name)) {
			continue
		}
		f, err := render.Vhost(render.SiteInput{Site: site, Server: server})
		if err != nil {
			fmt.Printf("The site %s keeps its nginx config: %v\n", site.Name, err)
			continue
		}
		if _, err := tx.Write(f.Path, []byte(f.Content), f.Mode, 0); err != nil {
			return tx, errors.Join(err, tx.Rollback())
		}
	}
	if !tx.Dirty {
		return tx, nil
	}
	if err := testNginx(ctx, ""); err != nil {
		fmt.Println("The sites keep their nginx config:", err)
		return tx, tx.Rollback()
	}
	return tx, nil
}
