package siteops

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

const (
	releasesDir = "releases"
	sharedDir   = "shared"
	currentLink = "current"
	// revisionFile holds the commit and marks a release as complete. It is for people: the site can change it, so
	// nothing outside the site may rely on it.
	revisionFile = ".revision"
)

func ReleaseDir(id string) string { return releasesDir + "/" + id }

// PrepareRelease clears leftovers of interrupted deploys and checks that nothing is in the way.
func PrepareRelease(root *os.Root, id string, shared []string) error {
	if err := CheckShared(shared); err != nil {
		return err
	}
	if st, err := root.Lstat(currentLink); err == nil && st.Mode()&fs.ModeSymlink == 0 {
		return proto.Errorf("conflict", "app/current is not a link; move it away before the first deploy")
	}
	for _, dir := range []string{releasesDir, sharedDir} {
		if err := root.MkdirAll(dir, dirMode); err != nil {
			return err
		}
		if st, err := root.Lstat(dir); err != nil || !st.IsDir() {
			return proto.Errorf("conflict", "app/%s has to be a folder", dir)
		}
	}
	done, all, err := releases(root)
	if err != nil {
		return err
	}
	if slices.Contains(done, id) {
		return proto.Errorf("conflict", "release %s exists already", id)
	}
	active := activeRelease(root)
	for _, r := range all {
		if r != active && !slices.Contains(done, r) {
			if err := removeTree(root, ReleaseDir(r)); err != nil {
				return err
			}
		}
	}
	return nil
}

// CheckShared refuses paths that contain each other: a link cannot sit inside another link.
func CheckShared(shared []string) error {
	for i, a := range shared {
		first, _, _ := strings.Cut(a, "/")
		if a == "." || first == ".git" || a == revisionFile {
			return proto.Errorf("invalid", "%s cannot be shared between releases", a)
		}
		for _, b := range shared[i+1:] {
			if strings.HasPrefix(a+"/", b+"/") || strings.HasPrefix(b+"/", a+"/") {
				return proto.Errorf("invalid", "shared paths %s and %s overlap", a, b)
			}
		}
	}
	return nil
}

// LinkShared replaces the shared paths of a release by links. The first release seeds their content.
func LinkShared(root *os.Root, id string, shared []string) error {
	// A repository must not be able to declare its unbuilt release complete.
	if err := removeTree(root, ReleaseDir(id)+"/"+revisionFile); err != nil {
		return err
	}
	for _, name := range shared {
		if err := linkShared(root, ReleaseDir(id), name); err != nil {
			return fmt.Errorf("shared path %s: %w", name, err)
		}
	}
	return nil
}

func linkShared(root *os.Root, release, name string) error {
	parent, err := resolve(root, path.Join(release, path.Dir(name)))
	if err != nil {
		return err
	}
	if !strings.HasPrefix(parent+"/", release+"/") {
		return proto.Errorf("invalid", "%s: leads outside the release", name)
	}
	inRelease, inShared := path.Join(parent, path.Base(name)), path.Join(sharedDir, name)
	if err := errors.Join(root.MkdirAll(parent, dirMode), root.MkdirAll(path.Dir(inShared), dirMode)); err != nil {
		return err
	}
	if _, err := root.Lstat(inShared); errors.Is(err, fs.ErrNotExist) {
		err = root.Rename(inRelease, inShared)
		if errors.Is(err, fs.ErrNotExist) {
			err = createShared(root, inShared)
		}
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := removeTree(root, inRelease); err != nil {
		return err
	}
	target, err := filepath.Rel(parent, inShared)
	if err != nil {
		return err
	}
	return root.Symlink(target, inRelease)
}

// createShared makes a file for names like .env or config.php and a folder for the rest.
func createShared(root *os.Root, name string) error {
	if path.Ext(name) == "" {
		return root.Mkdir(name, dirMode)
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// Activate marks a built release as complete and switches to it.
func Activate(root *os.Root, id, commit string) error {
	dir := ReleaseDir(id)
	if err := removeTree(root, dir+"/"+revisionFile); err != nil {
		return err
	}
	f, err := root.OpenFile(dir+"/"+revisionFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return err
	}
	_, err = f.WriteString(commit + "\n")
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return SwitchTo(root, id)
}

// SwitchTo points current to a complete release in one step.
func SwitchTo(root *os.Root, id string) error {
	done, _, err := releases(root)
	if err != nil {
		return err
	}
	if !slices.Contains(done, id) {
		return proto.Errorf("not_found", "there is no release %s", id)
	}
	if activeRelease(root) == id {
		return nil
	}
	if st, err := root.Lstat(currentLink); err == nil && st.Mode()&fs.ModeSymlink == 0 {
		return proto.Errorf("conflict", "app/current is not a link")
	}
	const next = ".bcp-current"
	if err := root.Remove(next); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := root.Symlink(ReleaseDir(id), next); err != nil {
		return err
	}
	return root.Rename(next, currentLink)
}

// Prune keeps the active release and the newest others, keep in total.
func Prune(root *os.Root, keep int) error {
	done, _, err := releases(root)
	if err != nil {
		return err
	}
	active := activeRelease(root)
	kept := 1 // the active one
	var errs []error
	for _, r := range done {
		if r == active {
			continue
		}
		if kept++; kept > keep {
			errs = append(errs, removeTree(root, ReleaseDir(r)))
		}
	}
	return errors.Join(errs...)
}

// Discard removes a release that failed, but never the active one.
func Discard(root *os.Root, id string) error {
	if activeRelease(root) == id {
		return nil
	}
	return removeTree(root, ReleaseDir(id))
}

func Releases(root *os.Root) (out ops.SiteReleasesOut, err error) {
	done, _, err := releases(root)
	if errors.Is(err, fs.ErrNotExist) { // not deployed from Git yet
		err = nil
	}
	out.Releases, out.Current = append([]string{}, done...), activeRelease(root)
	return out, err
}

// releases returns the complete ones and all, newest first.
func releases(root *os.Root) (done, all []string, err error) {
	entries, err := readDir(root, releasesDir)
	for _, e := range slices.Backward(entries) {
		if !e.IsDir() || validate.ReleaseID(e.Name()) != nil {
			continue
		}
		all = append(all, e.Name())
		if st, err := root.Lstat(path.Join(releasesDir, e.Name(), revisionFile)); err == nil && st.Mode().IsRegular() {
			done = append(done, e.Name())
		}
	}
	return done, all, err
}

func activeRelease(root *os.Root) string {
	target, err := root.Readlink(currentLink)
	if err != nil {
		return ""
	}
	id, ok := strings.CutPrefix(target, releasesDir+"/")
	if !ok || validate.ReleaseID(id) != nil {
		return ""
	}
	return id
}
