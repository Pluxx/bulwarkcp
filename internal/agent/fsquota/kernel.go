package fsquota

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// From linux/quota.h and linux/dqblk_xfs.h. All of it is about users: that type is 0.
const (
	quotaOn, quotaOff      = 0x800002, 0x800003
	getQuota, setQuota     = 0x800007, 0x800008
	xfsOn, xfsOff, xfsStat = 'X'<<8 + 1, 'X'<<8 + 2, 'X'<<8 + 5

	counts, enforces = 1, 2 // flags of xfsStat

	formatV1 = 4 // journaled quotas of ext4 with 64 bit

	validLimit, validSpace, validInodeLimit, validInodes = 1, 2, 4, 8

	block = 1024 // limits are in steps of this
)

type quotaBlock struct {
	hard, soft, space            uint64
	inodeHard, inodeSoft, inodes uint64
	spaceTime, inodeTime         uint64
	valid                        uint32
	_                            uint32
}

// onFile names the file system by an open folder in it.
func (m Mount) onFile(command, id int, data unsafe.Pointer) error {
	fd, err := unix.Open(m.Point, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", m.Point, err)
	}
	defer unix.Close(fd)
	if _, _, errno := unix.Syscall6(unix.SYS_QUOTACTL_FD, uintptr(fd), uintptr(command<<8), uintptr(id), uintptr(data), 0, 0); errno != 0 {
		return errno
	}
	return nil
}

// state asks for what is on. Every file system answers this question of XFS, or says that it has no quotas.
func (m Mount) state() (flags int, err error) {
	var out [256]byte
	err = m.onFile(xfsStat, 0, unsafe.Pointer(&out[0]))
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ESRCH) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("ask the file system about limits: %w", err)
	}
	return int(out[2]), nil // version, padding, flags
}

func (m Mount) enforce(on bool) error {
	command, flags := int(xfsOff), uint32(enforces)
	if on {
		command = xfsOn
	}
	if m.Type == "ext4" {
		command = map[bool]int{true: quotaOn, false: quotaOff}[on]
		return m.onFile(command, formatV1, unsafe.Pointer(&flags))
	}
	return m.onFile(command, 0, unsafe.Pointer(&flags))
}

// onDevice is for a quota in a file, which the other call can't switch on.
func (m Mount) onDevice(command, id int, file string) error {
	device, err := unix.BytePtrFromString("/dev/block/" + m.Device)
	if err != nil {
		return err
	}
	name, err := unix.BytePtrFromString(file)
	if err != nil {
		return err
	}
	if _, _, errno := unix.Syscall6(unix.SYS_QUOTACTL, uintptr(command<<8), uintptr(unsafe.Pointer(device)), uintptr(id), uintptr(unsafe.Pointer(name)), 0, 0); errno != 0 {
		return errno
	}
	return nil
}

// configure changes options of the mounted file system and leaves all others alone.
func (m Mount) configure(options ...[2]string) error {
	fd, err := unix.Fspick(unix.AT_FDCWD, m.Point, unix.FSPICK_CLOEXEC)
	if err != nil {
		return fmt.Errorf("open the settings of %s: %w", m.Point, err)
	}
	defer unix.Close(fd)
	for _, o := range options {
		if err := unix.FsconfigSetString(fd, o[0], o[1]); err != nil {
			return fmt.Errorf("set the option %s of %s: %w", o[0], m.Point, err)
		}
	}
	if err := unix.FsconfigReconfigure(fd); err != nil {
		return fmt.Errorf("change the options of %s: %w", m.Point, err)
	}
	return nil
}

type Use struct {
	Used  int64 `json:"used"`
	Limit int64 `json:"limit"` // 0: none
}

func (m Mount) Get(uid int) (Use, error) {
	var b quotaBlock
	err := m.onFile(getQuota, uid, unsafe.Pointer(&b))
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ESRCH) { // a user without files
		return Use{}, nil
	}
	if err != nil {
		return Use{}, fmt.Errorf("read the use of user %d: %w", uid, err)
	}
	return Use{Used: int64(b.space), Limit: int64(b.hard) * block}, nil //nolint:gosec // no disk is that large
}

// Set limits a user to a number of bytes, 0 removes the limit. What is there already stays, and can be deleted.
func (m Mount) Set(uid int, limit int64) error {
	if uid <= 0 || limit < 0 {
		return errors.New("there is no limit for this user")
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(m.Point, &fs); err != nil {
		return fmt.Errorf("look at the file system %s: %w", m.Point, err)
	}
	size := fs.Blocks * uint64(fs.Bsize) //nolint:gosec // never negative
	b := quotaBlock{hard: (uint64(limit) + block - 1) / block, inodeHard: fileLimit(uint64(limit), size, fs.Files), valid: validLimit | validInodeLimit}
	if err := m.onFile(setQuota, uid, unsafe.Pointer(&b)); err != nil {
		return fmt.Errorf("set the limit of user %d: %w", uid, err)
	}
	return nil
}

// enoughFiles is for a project with its packages and caches, however small its storage is.
const enoughFiles = 50_000

// fileLimit keeps a site from using up the inodes of the server with empty files: it gets the share of them that its limit has of the
// storage, but no more than a tenth. size and all are those of the file system.
func fileLimit(limit, size, all uint64) uint64 {
	switch {
	case limit == 0:
		return 0
	case all == 0: // some file systems don't count them
		return max(limit/(16<<10), enoughFiles)
	}
	share := min(limit/max(size/all, 1), all/10)
	return max(share, min(enoughFiles, all/4), 1)
}

// Clear takes the limit from users, also while the limits are not enforced.
func (m Mount) Clear(sites []Site) error {
	flags, err := m.state()
	if err != nil || flags&counts == 0 {
		return err
	}
	for _, site := range sites {
		if err := m.Set(site.UID, 0); err != nil {
			return err
		}
	}
	return nil
}

func (m Mount) setUsed(uid int, used, inodes uint64) error {
	b := quotaBlock{space: used, inodes: inodes, valid: validSpace | validInodes}
	if err := m.onFile(setQuota, uid, unsafe.Pointer(&b)); err != nil {
		return fmt.Errorf("set the use of user %d: %w", uid, err)
	}
	return nil
}

const immutable = 0x10 // FS_IMMUTABLE_FL of linux/fs.h

// unlock takes back the flag that keeps a quota file from being changed, which stays when the server crashes.
func unlock(f *os.File) error {
	flags, err := unix.IoctlGetInt(int(f.Fd()), unix.FS_IOC_GETFLAGS)
	if err != nil || flags&immutable == 0 {
		return err
	}
	return unix.IoctlSetPointerInt(int(f.Fd()), unix.FS_IOC_SETFLAGS, flags&^immutable)
}

func removeFile(root *os.Root, name string) error {
	st, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unlock(f); err != nil {
		return fmt.Errorf("unlock %s: %w", name, err)
	}
	return root.Remove(name)
}
