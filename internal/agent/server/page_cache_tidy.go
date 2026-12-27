package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/pagecache"
	"bulwarkcp/internal/render"
)

const (
	// staleFor: nginx shows a page that is over while the site makes the next one. If the site doesn't allow it to be kept anymore,
	// nothing replaces it, and busy visitors would get it for ever.
	staleFor = 2 * time.Minute
	// runaway is the space over twice the limit that only an answer without an end can fill. nginx counts an answer when it is complete.
	runaway = 1 << 30
)

// tidyPageCaches does what nginx doesn't. The zone of a cache holds about 8,000 pages, so there is never much to look at.
func tidyPageCaches(ctx context.Context, now time.Time) error {
	folders, err := filepath.Glob(render.PageCacheDir("*"))
	if err != nil {
		return err
	}
	var errs []error
	for _, dir := range folders {
		site, err := readSite(strings.TrimPrefix(dir, render.PageCacheDir("")))
		if err != nil || !pagecache.Active(site) {
			continue // a change to the site is going on
		}
		size, err := dropStalePages(dir, now, time.Duration(site.PageCacheSeconds)*time.Second)
		if err == nil && size > 2*int64(site.PageCacheMB)<<20+runaway {
			err = endAnswers(ctx, site)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("page cache of %s: %w", site.Name, err))
		}
	}
	return errors.Join(errs...)
}

// endAnswers restarts what sends an answer without an end, because nginx writes on into a file that is deleted. A proxy's target
// isn't a program of the site, so there only the message is left.
func endAnswers(ctx context.Context, site ops.Site) error {
	fmt.Println("an answer of", site.Name, "fills the disk through its page cache")
	if site.Kind == "proxy" {
		return nil
	}
	return errors.Join(systemctl(ctx, "try-restart", render.ProcessUnit(site)), deletePages(render.PageCacheDir(site.Name)))
}

// dropStalePages returns the size of what is left. nginx deletes files at the same time.
func dropStalePages(dir string, now time.Time, keep time.Duration) (size int64, err error) {
	root, err := os.OpenRoot(dir) // nginx's user can change everything below it
	if err != nil {
		return 0, err
	}
	defer root.Close()
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return ignoreMissing(err)
		}
		info, err := entry.Info()
		if err != nil {
			return ignoreMissing(err)
		}
		if age := now.Sub(info.ModTime()); age > staleFor { // younger ones can't be over that long
			until := pageValidUntil(root, path)
			if until.IsZero() {
				until = info.ModTime().Add(keep)
			}
			if now.Sub(until) > staleFor {
				return ignoreMissing(root.Remove(path))
			}
		}
		size += info.Size()
		return nil
	})
	return size, err
}

func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// pageValidUntil reads the start of nginx's file: its version and the end of the time in seconds, because the site may have asked
// for another time than the setting. The zero time stands for anything else.
func pageValidUntil(root *os.Root, path string) (until time.Time) {
	const version = 5 // NGX_HTTP_CACHE_VERSION, the same since nginx 1.11.10
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return until
	}
	defer file.Close()
	var header struct{ Version, ValidUntil int64 }
	start, err := io.ReadAll(io.LimitReader(file, 16))
	if err != nil || binary.Read(bytes.NewReader(start), binary.NativeEndian, &header) != nil || header.Version != version {
		return until
	}
	return time.Unix(header.ValidUntil, 0)
}
