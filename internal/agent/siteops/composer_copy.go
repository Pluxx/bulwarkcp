package siteops

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/proto"
)

// composerFolder is in the folder of the project, so that a rename is enough to swap. nginx serves no hidden folders.
const composerFolder = ".bcp-composer"

// composerFiles are copied if they are there: Composer itself, Symfony Flex and composer-patches read them.
var composerFiles = []string{"composer.lock", "auth.json", "symfony.lock", "patches.json", "patches.lock.json"}

// copyProject copies what Composer needs. Scripts of the project stay out, because they would work on a copy that lacks most files.
func (p *composerProject) copyProject(ctx context.Context, docroot string) (*composerProject, error) {
	manifest, err := p.manifest()
	if err != nil {
		return nil, err
	}
	inputs := append([]string{p.vendor}, p.composerInputs(manifest, docroot)...)
	for _, name := range composerFiles {
		if st, err := p.root.Stat(path.Join(p.dir, name)); err == nil && st.Mode().IsRegular() && !slices.Contains(inputs, name) {
			inputs = append(inputs, name)
		}
	}
	if err := p.roomFor(ctx, inputs); err != nil {
		return nil, err
	}
	work := *p
	work.dir = path.Join(p.dir, composerFolder, "work")
	if err := removeTree(p.root, work.dir); err != nil {
		return nil, err
	}
	if err := p.root.MkdirAll(work.dir, dirMode); err != nil {
		return nil, err
	}
	if err := p.fillCopy(ctx, &work, inputs, manifest); err != nil {
		return nil, errors.Join(err, removeTree(p.root, work.dir))
	}
	return &work, nil
}

func (p *composerProject) fillCopy(ctx context.Context, work *composerProject, inputs []string, manifest map[string]json.RawMessage) error {
	for _, name := range inputs {
		if err := p.copyInput(ctx, name, path.Join(work.dir, name)); err != nil {
			return err
		}
	}
	// The checksum in composer.lock covers neither part. Plugins still run, and bump-after-update would write into composer.json.
	delete(manifest, "scripts")
	var config map[string]json.RawMessage
	if json.Unmarshal(manifest["config"], &config) == nil && config["bump-after-update"] != nil {
		delete(config, "bump-after-update")
		raw, err := json.Marshal(config)
		if err != nil {
			return err
		}
		manifest["config"] = raw
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return writeNew(p.root, path.Join(work.dir, "composer.json"), string(raw), 0o600)
}

// composerInputs finds the files and folders that composer.json names, such as packages in the project and patches.
func (p *composerProject) composerInputs(manifest map[string]json.RawMessage, docroot string) (out []string) {
	var named []string
	for _, part := range []string{"autoload", "autoload-dev"} {
		var loader struct {
			Classmap any `json:"classmap"`
		}
		if json.Unmarshal(manifest[part], &loader) == nil {
			named = textsIn(loader.Classmap, named)
		}
	}
	for _, part := range []string{"repositories", "extra"} {
		var value any
		if json.Unmarshal(manifest[part], &value) == nil {
			named = textsIn(value, named)
		}
	}
	project, err := p.root.OpenRoot(p.dir)
	if err != nil {
		return nil
	}
	defer project.Close()
	for _, name := range named {
		if !p.mayCopy(name, docroot) {
			continue
		}
		matches, _ := fs.Glob(project.FS(), path.Clean(name)) // a wrong pattern matches nothing
		for _, match := range matches {
			if p.mayCopy(match, docroot) {
				out = append(out, match)
			}
		}
	}
	return topMost(out)
}

// topMost leaves out what is in a folder of the list anyway.
func topMost(names []string) (out []string) {
	slices.SortFunc(names, func(a, b string) int { return strings.Compare(a+"/", b+"/") })
	for _, name := range names {
		if len(out) == 0 || !strings.HasPrefix(name+"/", out[len(out)-1]+"/") {
			out = append(out, name)
		}
	}
	return out
}

func textsIn(value any, found []string) []string {
	switch v := value.(type) {
	case string:
		found = append(found, v)
	case []any:
		for _, one := range v {
			found = textsIn(one, found)
		}
	case map[string]any:
		for _, one := range v {
			found = textsIn(one, found)
		}
	}
	return found
}

// mayCopy leaves out the public folder, which holds the uploads, and what the site makes by itself.
func (p *composerProject) mayCopy(name, docroot string) bool {
	name = path.Clean(name)
	if !filepath.IsLocal(name) || name == "." || name == "composer.json" || len(name) > 500 {
		return false
	}
	first, _, _ := strings.Cut(name, "/")
	if strings.ContainsAny(first, `*?[\`) { // version numbers look like this, too
		return false
	}
	if slices.Contains([]string{"var", "node_modules", ".git", composerFolder}, first) {
		return false
	}
	contains := func(a, b string) bool { return strings.HasPrefix(b+"/", a+"/") }
	return !contains(p.vendor, name) && !contains(name, p.vendor) && !contains(name, docroot)
}

// roomFor counts the copy, and the same again for what Composer unpacks.
func (p *composerProject) roomFor(ctx context.Context, inputs []string) error {
	var size int64
	count := func(st fs.FileInfo) {
		if st.Mode().IsRegular() {
			size += st.Size() + 4<<10 // files take whole blocks
		}
	}
	for _, name := range inputs {
		st, err := p.lstat(name)
		if err != nil {
			return err
		}
		if count(st); !st.IsDir() {
			continue
		}
		err = walk(ctx, p.root, path.Join(p.dir, name), func(_ string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if st, err := e.Info(); err == nil {
				count(st)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	room, err := freeSpace(p.root)
	if err != nil {
		return err
	}
	if room < copyReserve+2*size {
		return proto.Errorf("conflict", "there is not enough free disk space: the update needs %d MB, and 1 GB has to stay free", 2*size>>20)
	}
	return nil
}

func (p *composerProject) copyInput(ctx context.Context, name, to string) error {
	from, err := resolve(p.root, path.Join(p.dir, name)) // a package in the project may be a link inside the site
	if err != nil {
		return err
	}
	st, err := p.root.Lstat(from)
	if err != nil {
		return err
	}
	if st.IsDir() && (from == "." || strings.HasPrefix(to+"/", from+"/")) {
		return proto.Errorf("invalid", "%s contains the project itself", printable(name))
	}
	if err := p.root.MkdirAll(path.Dir(to), dirMode); err != nil {
		return err
	}
	if err := p.copyEntry(ctx, from, to, st); err != nil || !st.IsDir() {
		return err
	}
	return walk(ctx, p.root, from, func(entry string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := e.Info()
		if err != nil {
			return err
		}
		return p.copyEntry(ctx, entry, path.Join(to, strings.TrimPrefix(entry, from+"/")), st)
	})
}

// copyEntry makes folders writable, because Composer replaces what is in them.
func (p *composerProject) copyEntry(ctx context.Context, from, to string, st fs.FileInfo) error {
	switch {
	case st.IsDir():
		return p.root.Mkdir(to, st.Mode().Perm()|0o700)
	case st.Mode()&fs.ModeSymlink != 0:
		target, err := p.root.Readlink(from)
		if err != nil {
			return err
		}
		return p.root.Symlink(target, to)
	case !st.Mode().IsRegular():
		return nil
	}
	f, st, err := openFile(p.root, from)
	if err != nil {
		return err
	}
	defer f.Close()
	return receiveFile(p.root, to, st.Mode().Perm(), st.ModTime(), io.LimitReader(ctxReader{ctx, f}, st.Size()))
}
