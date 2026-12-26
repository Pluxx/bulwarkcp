package fsquota

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const table = `22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw,errors=remount-ro
30 22 8:17 /data /srv rw shared:5 - xfs /dev/sdb1 rw,attr2
31 30 8:33 / /srv/sites\040old rw - ext4 /dev/sdc1 rw
32 22 8:49 / /srv/site rw - ext4 /dev/sdd1 rw
broken
`

func TestFind(t *testing.T) {
	for path, want := range map[string]Mount{
		"/srv/sites":     {Point: "/srv", Device: "8:17", Type: "xfs"},
		"/srv/sites old": {Point: "/srv/sites old", Device: "8:33", Type: "ext4", whole: true},
		"/var":           {Point: "/", Device: "8:1", Type: "ext4", whole: true},
	} {
		got, err := Find(table, path)
		got.options = ""
		if err != nil || got != want {
			t.Errorf("%s: %+v %v", path, got, err)
		}
	}
	on, err := Find("22 1 8:1 / / rw - ext4 /dev/sda1 rw\n40 22 8:2 / / rw - ext4 /dev/sda2 rw,usrjquota=aquota.user,jqfmt=vfsv1\n", "/srv/sites")
	if err != nil || on.Device != "8:2" || !on.hasOption("usrjquota=") || on.hasOption("usrquota") {
		t.Errorf("the mount on top: %+v %v", on, err)
	}
	if _, err := Find("", "/srv/sites"); err == nil {
		t.Error("found in an empty table")
	}
}

func TestEmptyFile(t *testing.T) {
	file := emptyFile()
	if len(file) != 2048 || binary.LittleEndian.Uint32(file) != 0xd9c01f11 || binary.LittleEndian.Uint32(file[20:]) != 2 {
		t.Errorf("% x", file[:32])
	}
}

func TestCount(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	data := make([]byte, 64<<10)
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(dir + "/a")
	write(outside + "/big")
	if os.Link(dir+"/a", dir+"/b") != nil || os.Symlink(outside, dir+"/link") != nil {
		t.Fatal("prepare")
	}
	const folders, deep = 700, 40 // more than one buffer holds, each with a file, so that reading has to go on in the middle
	for i := range folders {
		folder := fmt.Sprintf("%s/a folder with a name that takes some room, number %d", dir, i)
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(folder+"/x", nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(dir+strings.Repeat("/d", deep), 0o700); err != nil {
		t.Fatal(err)
	}
	count := func(uid int, budget uint64) tally {
		t.Helper()
		c, _, err := newCounter(dir, []Site{{UID: uid}})
		if err == nil {
			err = errors.Join(c.walk(dir, budget), c.walk(filepath.Join(dir, "missing"), budget), c.walk(dir+"/link", budget))
		}
		if err != nil {
			t.Fatal(err)
		}
		return *c.users[uint32(uid)]
	}
	want := uint64(1 + 2 + 2*folders + deep) // the folder itself, a and link
	if got := count(os.Getuid(), 1<<20); got.inodes != want || got.used < 64<<10 {
		t.Errorf("%+v, want %d files", got, want)
	}
	if got := count(os.Getuid()+1, 1<<20); got != (tally{}) {
		t.Errorf("files of somebody else count: %+v", got)
	}
	if got := count(os.Getuid(), 10); got.inodes > 11 {
		t.Errorf("the walk has no end: %+v", got)
	}
}

func TestRootHasNoLimit(t *testing.T) {
	if (Mount{Point: "/"}).Set(0, 1) == nil || (Mount{Point: "/"}).Set(1000, -1) == nil {
		t.Error("accepted")
	}
}

func TestFileLimit(t *testing.T) {
	const gb = 1 << 30
	for name, c := range map[string]struct{ limit, size, all, want uint64 }{
		"no limit":           {0, 10 * gb, 655_360, 0},
		"small disk":         {gb / 2, 10 * gb, 655_360, 50_000},
		"most of it":         {9 * gb, 10 * gb, 655_360, 65_536},
		"share":              {20 * gb, 400 * gb, 26_214_400, 1_310_720},
		"tiny disk":          {gb / 2, gb, 65_536, 16_384},
		"no number of files": {4 * gb, 10 * gb, 0, 262_144},
		"nearly none":        {1, 10 * gb, 1, 1},
	} {
		if got := fileLimit(c.limit, c.size, c.all); got != c.want {
			t.Errorf("%s: %d", name, got)
		}
	}
}
