package fsquota

import (
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// sharedFolders are the places outside of its own where a site can leave files: its programs have a /tmp there each.
var sharedFolders = []string{"/tmp", "/var/tmp", "/var/crash", "/var/lib/php/sessions"}

const (
	maxLinks = 1 << 20 // bounds the memory for files with several names. Beyond it, each name counts
	maxDepth = 4096    // bounds the open folders. What lies deeper is left out
)

type tally struct{ used, inodes uint64 }

// counter adds up files by their user. A site may change its folders meanwhile, so nothing here follows a link or leaves the file system.
// What it misses only makes the start value too low, which gives a site room when it deletes just that.
type counter struct {
	device uint64
	users  map[uint32]*tally
	seen   map[uint64]bool
	left   uint64 // entries to look at in one folder: a site could move folders around for ever
}

func newCounter(point string, sites []Site) (*counter, uint64, error) {
	var st unix.Stat_t
	var all unix.Statfs_t
	if err := errors.Join(unix.Stat(point, &st), unix.Statfs(point, &all)); err != nil {
		return nil, 0, fmt.Errorf("look at the file system %s: %w", point, err)
	}
	c := &counter{device: st.Dev, users: map[uint32]*tally{}, seen: map[uint64]bool{}}
	for _, site := range sites {
		c.users[uint32(site.UID)] = &tally{} //nolint:gosec // from the user database
	}
	return c, max(2*all.Files, 1<<20), nil
}

func (c *counter) add(st *unix.Stat_t) {
	user := c.users[st.Uid]
	if user == nil {
		return
	}
	if st.Nlink > 1 && st.Mode&unix.S_IFMT != unix.S_IFDIR {
		if c.seen[st.Ino] {
			return
		}
		if len(c.seen) < maxLinks {
			c.seen[st.Ino] = true
		}
	}
	user.used += uint64(st.Blocks) * 512 //nolint:gosec // never negative
	user.inodes++
}

// open returns -1 for what is no folder of this file system any more.
func (c *counter) open(parent int, name string) (int, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if gone(err) {
		return -1, nil
	}
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Dev != c.device {
		return -1, errors.Join(err, unix.Close(fd))
	}
	return fd, nil
}

func gone(err error) bool {
	return errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP)
}

// walk keeps one open folder for each level and a single buffer, so that a folder with millions of entries needs no more memory than any
// other. After a folder it goes on reading where it had stopped.
func (c *counter) walk(folder string, budget uint64) error {
	top, err := c.open(unix.AT_FDCWD, folder)
	if err != nil || top < 0 {
		return err
	}
	open := []int{top}
	defer func() {
		for _, fd := range open {
			unix.Close(fd)
		}
	}()
	var st unix.Stat_t
	if err := unix.Fstat(top, &st); err != nil {
		return err
	}
	c.add(&st)
	c.left = budget
	buffer := make([]byte, 32<<10)
	for len(open) > 0 && c.left > 0 {
		here := open[len(open)-1]
		n, err := unix.Getdents(here, buffer)
		if err != nil && !gone(err) {
			return err
		}
		if n <= 0 {
			unix.Close(here)
			open = open[:len(open)-1]
			continue
		}
		child, next, err := c.look(here, buffer[:n], len(open) < maxDepth)
		if err != nil {
			return err
		}
		if child < 0 {
			continue
		}
		open = append(open, child)
		if _, err := unix.Seek(here, next, unix.SEEK_SET); err != nil {
			return err
		}
	}
	return nil
}

// look counts entries up to the first folder, which it opens. next is where to go on after that one.
func (c *counter) look(dir int, entries []byte, deeper bool) (child int, next int64, err error) {
	const head = 19 // of linux_dirent64: number, offset of the next, length, type, name
	for len(entries) > head && c.left > 0 {
		next, size := int64(binary.NativeEndian.Uint64(entries[8:])), int(binary.NativeEndian.Uint16(entries[16:])) //nolint:gosec // an offset for lseek
		if size <= head || size > len(entries) {
			return -1, 0, errors.New("a folder could not be read")
		}
		name := unix.ByteSliceToString(entries[head:size])
		entries = entries[size:]
		if name == "." || name == ".." {
			continue
		}
		c.left--
		var st unix.Stat_t
		if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); gone(err) {
			continue
		} else if err != nil {
			return -1, 0, err
		}
		if st.Dev != c.device {
			continue
		}
		c.add(&st)
		if st.Mode&unix.S_IFMT != unix.S_IFDIR || !deeper {
			continue
		}
		child, err := c.open(dir, name)
		if err != nil || child >= 0 {
			return child, next, err
		}
	}
	return -1, 0, nil
}

// countAll fills in what the sites use already. What they write in the seconds of the count may be off by as much.
func (m Mount) countAll(sites []Site) error {
	c, budget, err := newCounter(m.Point, sites)
	if err != nil {
		return err
	}
	for _, site := range sites {
		for _, folder := range site.Folders {
			if err := c.walk(folder, budget); err != nil {
				return fmt.Errorf("count the files of %s: %w", site.Name, err)
			}
		}
	}
	for _, folder := range sharedFolders {
		if err := c.walk(folder, budget); err != nil {
			return fmt.Errorf("count the files in %s: %w", folder, err)
		}
	}
	for _, site := range sites {
		use := c.users[uint32(site.UID)] //nolint:gosec // see newCounter
		if err := m.setUsed(site.UID, use.used, use.inodes); err != nil {
			return err
		}
	}
	return nil
}
