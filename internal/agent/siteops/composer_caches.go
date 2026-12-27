package siteops

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/proto"
)

// compiledCaches hold PHP that Symfony, TYPO3 and Laravel run when they start. They make it again when it is missing.
var compiledCaches = []string{"var/cache", "bootstrap/cache"}

// emptyCaches deletes compiled code that the website of a site with locked code may have written, without starting the app. A writable
// folder itself stays, because the website doesn't start without it.
func (p *composerProject) emptyCaches() error {
	for _, name := range compiledCaches {
		cache := path.Join(p.dir, name)
		within := func(inner, outer string) bool {
			return outer == "." || inner == outer || strings.HasPrefix(inner, outer+"/")
		}
		if slices.ContainsFunc(p.writable, func(w string) bool { return within(cache, path.Clean(w)) }) {
			if err := p.emptyCache(cache); err != nil {
				return err
			}
			continue
		}
		for _, w := range p.writable {
			if within(path.Clean(w), cache) {
				if err := p.emptyCache(path.Clean(w)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// emptyCache first moves everything away, because the website may be writing there.
func (p *composerProject) emptyCache(name string) error {
	parent, err := resolve(p.root, path.Dir(name))
	if err != nil {
		return err
	}
	cache := path.Join(parent, path.Base(name))
	st, err := p.root.Lstat(cache)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() { // a link to code somewhere else
		if slices.ContainsFunc(p.writable, func(w string) bool { return path.Clean(w) == name }) {
			return proto.Errorf("conflict", "the writable folder %s is a link or a file. Restore it first", printable(name))
		}
		return p.root.Remove(cache)
	}
	away := path.Join(p.dir, composerFolder, "caches")
	if err := errors.Join(removeTree(p.root, away), p.root.MkdirAll(away, dirMode)); err != nil {
		return err
	}
	entries, err := readDir(p.root, cache)
	if err != nil {
		return err
	}
	for i, e := range entries {
		if err := p.root.Rename(path.Join(cache, e.Name()), path.Join(away, strconv.Itoa(i))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return removeTree(p.root, away)
}
