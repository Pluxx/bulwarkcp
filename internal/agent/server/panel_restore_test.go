package server

import (
	"archive/tar"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/panelrestore"
)

func panelTar(t *testing.T, entries ...tar.Header) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for _, h := range entries {
		h.Mode = 0o777
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(bytes.Repeat([]byte("x"), int(h.Size))); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &out
}

func TestUnpackPanelTakesOnlyWhatItKnows(t *testing.T) {
	to := t.TempDir()
	file := func(name string) tar.Header { return tar.Header{Name: name, Typeflag: tar.TypeReg, Size: 3} }
	err := unpackPanel(panelTar(t,
		file("db/panel.db"), file("/manifest.json"), file("etc/panel.key"), file("etc/ssh/deploy/shop"), file("etc/ssh/hosts/shop"),
		file("../../escape"), file("etc/ssh/deploy/../../../../escape"), file("etc/sites/shop.json"), file("etc/ssh/deploy/Bad Name"), file("etc/firewall/rules.nft"),
		tar.Header{Name: "etc/ssh/deploy/blog", Typeflag: tar.TypeSymlink, Linkname: "/etc/shadow"},
		tar.Header{Name: "etc/ssh/deploy/news", Typeflag: tar.TypeLink, Linkname: "etc/panel.key"},
	), to)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	err = filepath.WalkDir(filepath.Dir(to), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			info, _ := d.Info()
			if info.Mode() != 0o600 {
				t.Errorf("%s has mode %v", path, info.Mode())
			}
			below, _ := filepath.Rel(to, path)
			found = append(found, below)
		}
		return err
	})
	if want := []string{"db/panel.db", "etc/panel.key", "etc/ssh/deploy/shop", "etc/ssh/hosts/shop", "manifest.json"}; err != nil || !slices.Equal(found, want) {
		t.Fatalf("unpacked %v, %v", found, err)
	}
}

func TestUnpackPanelRefuses(t *testing.T) {
	key := tar.Header{Name: "etc/panel.key", Typeflag: tar.TypeReg, Size: 3}
	large := key
	large.Size = 2 << 10
	for name, stream := range map[string]*bytes.Buffer{
		"the same file twice": panelTar(t, key, key),
		"a key that is none":  panelTar(t, large),
		"a cut off stream":    bytes.NewBuffer(panelTar(t, key).Bytes()[:513]),
	} {
		if err := unpackPanel(stream, t.TempDir()); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestSSHFilesOfThisServerStay(t *testing.T) {
	from, here := t.TempDir(), t.TempDir()
	for _, name := range []string{from + "/ssh/deploy/shop", from + "/ssh/deploy/blog", from + "/ssh/hosts/blog", here + "/ssh/deploy/shop"} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if names, err := newSSHFiles(from, here); err != nil || !slices.Equal(names, []string{"ssh/deploy/blog", "ssh/hosts/blog"}) {
		t.Fatal(names, err)
	}
	for _, name := range []string{"panel.key", "ssh/deploy/../../panel.key", "ssh/deploy/", "ssh/../panel.key", "/etc/passwd"} {
		if err := removeAdded(name); err == nil || !strings.Contains(err.Error(), "was not added") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOneRestoreAtATime(t *testing.T) {
	panelrestore.Dir = t.TempDir()
	unlock, err := LockPanelRestore()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockPanelRestore(); err == nil {
		t.Fatal("a second one started")
	}
	unlock()
	again, err := LockPanelRestore()
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestDropPanelRestoreFollowsNoLink(t *testing.T) {
	panelrestore.Dir = t.TempDir()
	outside := filepath.Join(t.TempDir(), "keep")
	db := filepath.Join(panelrestore.Dir, panelrestore.Databases)
	if err := os.MkdirAll(outside+"/deep", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(db, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(panelrestore.OldDatabase(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, panelrestore.NewDatabase()); err != nil {
		t.Fatal(err)
	}
	err := DropPanelRestore()
	if os.Geteuid() == 0 && err != nil || !exists(outside+"/deep") || exists(panelrestore.NewDatabase()) {
		t.Fatal(err)
	}
	if !exists(panelrestore.OldDatabase()) {
		t.Fatal("the way back of the last restore is gone")
	}
}

func TestRoomForThePanelCopy(t *testing.T) {
	if err := enoughFor(100<<20, 50<<20); err == nil || !strings.Contains(err.Error(), "101 MB") {
		t.Fatal(err)
	}
	if err := enoughFor(100<<20, 100<<30); err != nil {
		t.Fatal(err)
	}
}

func TestLocksOfOthersStay(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		lock resticLock
		held bool
	}{
		{resticLock{Time: now.Add(-time.Minute), Host: "srv"}, true},
		{resticLock{Time: now.Add(-time.Hour), Host: "srv"}, false},
		{resticLock{Time: now, Host: "other"}, false}, // "restic unlock" leaves it alone by itself
		{resticLock{}, false},
	} {
		if got := c.lock.held("srv", now); got != c.held {
			t.Errorf("%+v: %v", c.lock, got)
		}
	}
	if !lockedByOthers(&exec.Error{Output: "unable to create lock in backend: repository is already locked exclusively by PID 12 on srv"}) || lockedByOthers(errors.New("killed")) {
		t.Error("a foreign lock isn't told from a run that was cut off")
	}
}

// Neither the panel nor the command line can name the repository of the sites here.
func TestPanelHasARepositoryOfItsOwn(t *testing.T) {
	job, err := panelRestoreJob(PanelStorage{Repository: "local:main", Password: "only for the panel"})
	if err != nil || job.Repository != "local:main/panel" {
		t.Fatal(job.Repository, err)
	}
	if name, ok := localRepository(job.Repository); !ok || name != localBackups+"/main/panel" {
		t.Fatal(name)
	}
	if err := notOurs(&exec.Error{Output: "Fatal: wrong password or no key found"}); !strings.Contains(err.Error(), "somebody else's repository") {
		t.Fatal(err)
	}
}

// The typed password is hidden in what restic says, also when it is a part of restic's own words.
func TestWrongPasswordIsRecognised(t *testing.T) {
	for text, want := range map[string]bool{
		"Fatal: wrong password or no key found": true, "Fatal: [hidden] or no key found": true,
		"dial tcp: connection refused": false, "": false,
	} {
		if got := wrongPassword(&exec.Error{Output: text}); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}
