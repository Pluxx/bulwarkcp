package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/pagecache"
	"bulwarkcp/internal/render"
)

const (
	// lateAfter: a page that the site began before a change can still arrive after the cache was cleared, and PHP looks for changed
	// files only every 2 seconds.
	lateAfter = 3 * time.Second
	// clearsPerRun and lateAfter limit how often a site can start the helper.
	clearsPerRun = 10
)

func init() {
	Helpers["page-cache-clear"] = pageCacheHelper
}

func (a *Agent) SitePageCacheClear(ctx context.Context, in ops.SitePageCacheClearIn) (out ops.SitePageCacheClearOut, err error) {
	site, err := readSite(in.Name)
	if err != nil {
		return out, err
	}
	if !pagecache.Active(site) {
		return out, proto.Errorf("conflict", "the page cache of this site is not in use")
	}
	return out, clearPages(site.Name)
}

// pagesChanged clears the cache after a change to the site. The change itself is done, so a failure is only reported.
func pagesChanged(ctx context.Context, site ops.Site) {
	if !pagecache.Active(site) {
		return
	}
	if err := clearPages(site.Name); err != nil {
		progress(ctx, "The page cache could not be cleared: %v", err)
	}
}

// settlePageCache fits the folder to the config that nginx has loaded.
func settlePageCache(ctx context.Context, name string, site ops.Site) {
	if pagecache.Active(site) {
		pagesChanged(ctx, site)
		return
	}
	if err := removePageCache(name); err != nil {
		progress(ctx, "The folder of the page cache could not be deleted: %v", err)
	}
}

func removePageCache(site string) error {
	return removeBelow(render.PageCacheParent, render.PageCacheFolder(site))
}

func clearPages(site string) error {
	err := deletePages(render.PageCacheDir(site))
	later.do("pages:"+site, lateAfter, func() {
		if err := deletePages(render.PageCacheDir(site)); err != nil {
			fmt.Fprintln(os.Stderr, "clear the page cache of "+site+":", err)
		}
	})
	return err
}

// deletePages leaves the folders: nginx creates the lower ones only when it starts. Its user can change everything below dir,
// so all of this goes through os.Root.
func deletePages(dir string) error {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			err = root.Remove(path)
		}
		return ignoreMissing(err) // nginx was faster
	})
}

// fileChanged follows a change through the file manager.
func (a *Agent) fileChanged(ctx context.Context, name string) {
	if validate.SiteName(name) != nil {
		return // a workspace has no pages
	}
	if site, err := readSite(name); err == nil { // else it was never applied, and nothing serves it
		pagesChanged(ctx, site)
	}
}

// pageCacheHelper runs as nginx's user when a site has connected to its socket. What the site sends is never read.
func pageCacheHelper(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: page-cache-clear <site>")
	}
	if err := validate.SiteName(args[0]); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		return errors.New("refusing to run as root")
	}
	l, err := net.FileListener(os.NewFile(3, "page-cache.sock")) // from systemd
	if err != nil {
		return fmt.Errorf("socket of the site: %w", err)
	}
	defer l.Close()
	socket, ok := l.(*net.UnixListener)
	if !ok {
		return errors.New("not a unix socket")
	}
	return clearWhileAsked(socket, render.PageCacheDir(args[0]), lateAfter)
}

// clearWhileAsked stays for one pause after each request, which also catches pages that were begun before it.
func clearWhileAsked(l *net.UnixListener, dir string, pause time.Duration) error {
	for range clearsPerRun {
		if _, err := takeRequests(l); err != nil {
			return err
		}
		if err := deletePages(dir); err != nil {
			return err
		}
		time.Sleep(pause)
		asked, err := takeRequests(l)
		if err = errors.Join(err, deletePages(dir)); err != nil || !asked {
			return err
		}
	}
	time.Sleep(pause) // for the last request; the next one starts the helper again
	return deletePages(dir)
}

// takeRequests empties the queue of the socket.
func takeRequests(l *net.UnixListener) (any bool, err error) {
	if err := l.SetDeadline(time.Now().Add(10 * time.Millisecond)); err != nil {
		return false, err
	}
	for range 1000 {
		conn, err := l.Accept()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return any, nil
		}
		if err != nil {
			return any, err
		}
		any = true
		conn.Close()
	}
	return any, nil
}
