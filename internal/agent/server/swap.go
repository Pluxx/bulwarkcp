package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/lazyre"
)

// A unit of its own instead of a line in /etc/fstab: that file belongs to the administrator, and a mistake in it keeps the server
// from starting. A unit that fails doesn't.
const (
	swapFile     = "/bulwarkcp.swap"
	swapUnit     = "bulwarkcp.swap.swap" // systemd takes the name from the path
	swapUnitFile = "/etc/systemd/system/" + swapUnit
	swapUnitText = `# Managed by BulwarkCP.
[Unit]
Description=Swap file of BulwarkCP

[Swap]
What=` + swapFile + `
# Emptying it reads everything back into memory.
TimeoutSec=600

[Install]
WantedBy=swap.target
`
	extMagic, xfsMagic = 0xEF53, 0x58465342
)

type swapArea struct {
	path       string
	size, used int64
}

// swapState is what the kernel and the disk say. size is 0 without a file.
type swapState struct {
	size     int64
	reserved int64 // on the disk, less than size for what an interrupted attempt left
	active   bool
	used     int64 // of the panel's file
	others   []swapArea
	disk     diskRoom
	problem  string
}

type diskRoom struct{ total, free int64 }

// spare is what has to stay free: a full disk stops databases.
func (d diskRoom) spare() int64 { return max(2<<30, d.total/10) }

func (s swapState) sums() (size, used, free int64) {
	for _, o := range s.others {
		size, used, free = size+o.size, used+o.used, free+o.size-o.used
	}
	return size, used, free
}

// room is the largest size the file can have.
func (s swapState) room() int64 { return max(0, s.disk.free-s.disk.spare()+s.reserved) }

func readSwap() (s swapState, err error) {
	st, err := os.Lstat(swapFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return s, err
	case !st.Mode().IsRegular():
		return s, proto.Errorf("conflict", "%s is not a file; the panel leaves it alone", swapFile)
	default:
		s.size = st.Size()
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			s.reserved = min(s.size, sys.Blocks*512)
		}
	}
	table, err := os.ReadFile("/proc/swaps")
	if err != nil && !errors.Is(err, fs.ErrNotExist) { // a kernel without swap has none
		return s, fmt.Errorf("read the swap areas: %w", err)
	}
	for _, area := range parseSwaps(string(table)) {
		if area.path == swapFile {
			s.active, s.used = true, area.used
		} else {
			s.others = append(s.others, area)
		}
	}
	var root unix.Statfs_t
	if err := unix.Statfs("/", &root); err != nil {
		return s, fmt.Errorf("look for room on the disk: %w", err)
	}
	s.disk = diskRoom{total: int64(root.Blocks) * root.Bsize, free: int64(root.Bavail) * root.Bsize}
	s.problem = swapProblem(exists(containerFile), root.Type)
	return s, nil
}

// swapProblem allows only file systems on which a file with reserved room works as swap without any special care.
func swapProblem(container bool, fileSystem int64) string {
	switch {
	case container:
		return "container"
	case fileSystem != extMagic && fileSystem != xfsMagic:
		return "filesystem"
	}
	return ""
}

// parseSwaps reads /proc/swaps: a line of titles, then path, type, size, used (in KiB) and priority.
func parseSwaps(table string) (areas []swapArea) {
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) != 5 {
			continue
		}
		size, err1 := strconv.ParseInt(f[2], 10, 64)
		used, err2 := strconv.ParseInt(f[3], 10, 64)
		if errors.Join(err1, err2) == nil {
			areas = append(areas, swapArea{f[0], size << 10, used << 10})
		}
	}
	return areas
}

func (a *Agent) SwapShow(context.Context, ops.SwapShowIn) (out ops.SwapShowOut, err error) {
	s, err := readSwap()
	if err != nil {
		return out, err
	}
	other, used, _ := s.sums()
	return ops.SwapShowOut{FileBytes: s.size, Active: s.active, OtherBytes: other, UsedBytes: used + s.used, FreeBytes: s.room(), Problem: s.problem}, nil
}

func (a *Agent) SwapSet(ctx context.Context, in ops.SwapSetIn) (out ops.SwapSetOut, err error) {
	unlock, err := a.locks.lock(ctx, "swap")
	if err != nil {
		return out, err
	}
	defer unlock()
	before, err := readSwap()
	if err != nil {
		return out, err
	}
	size := int64(in.SizeMB) << 20
	memory, err := readMemory()
	if err == nil {
		err = before.allows(size, memory)
	}
	if err != nil {
		return out, err
	}
	if err := arrangeSwap(ctx, size); err != nil {
		progress(ctx, "That did not work. Going back to the swap file as it was")
		back := before.size
		if !before.active { // left over from an attempt that was cut off
			back = 0
		}
		return out, errors.Join(err, arrangeSwap(context.WithoutCancel(ctx), back))
	}
	return out, nil
}

// restoreSwap ends what the last agent left behind when it was stopped or killed in the middle of a change.
func (a *Agent) restoreSwap(ctx context.Context, audit *slog.Logger) {
	if !exists(swapUnitFile) && !exists(swapFile) {
		return
	}
	if err := a.finishSwap(ctx); err != nil && ctx.Err() == nil {
		audit.Error("bring back the swap file after an interruption", "error", clipText(err.Error()))
	}
}

func (a *Agent) finishSwap(ctx context.Context) error {
	unlock, err := a.locks.lock(ctx, "swap")
	if err != nil {
		return err
	}
	defer unlock()
	s, err := readSwap()
	if err != nil {
		return err
	}
	if s.active {
		// systemd may still be emptying it for the last agent. Starting the unit waits for the end of that.
		state, err := unitProperties(ctx, swapUnit, "ActiveState")
		if err != nil || state["ActiveState"] != "deactivating" {
			return err
		}
	}
	if !exists(swapUnitFile) { // the unit comes last and goes first, so this file was never finished or is on its way out
		if s.active {
			return nil
		}
		return fsx.Discard(swapFile)
	}
	if err = s.usable(); err == nil {
		err = arrangeSwap(ctx, s.size)
	}
	if err == nil || ctx.Err() != nil { // the next agent goes on
		return err
	}
	return errors.Join(err, arrangeSwap(ctx, 0))
}

func (s swapState) usable() error {
	if s.size == 0 {
		return errors.New("the swap file is empty")
	}
	return s.fits(s.size)
}

// allows refuses what the disk or the memory has no room for.
func (s swapState) allows(size int64, m memoryRoom) error {
	if err := s.fits(size); err != nil {
		return err
	}
	if !s.active || size == s.size || s.used == 0 {
		return nil
	}
	_, _, elsewhere := s.sums()
	if room := m.available + elsewhere - max(64<<20, m.total/20); s.used > room {
		return proto.Errorf("conflict", "%d MB of memory lie in the swap file, but there is room for only %d MB elsewhere. Stop something large or restart the server first",
			s.used>>20, max(0, room)>>20)
	}
	return nil
}

func (s swapState) fits(size int64) error {
	switch {
	case size > 0 && s.problem == "container":
		return proto.Errorf("conflict", "a container has no swap of its own. Set it up on the host")
	case size > 0 && s.problem != "":
		return proto.Errorf("conflict", "the panel can make a swap file only on ext4 and XFS, and this disk has another file system")
	case size > s.reserved && size > s.room():
		return proto.Errorf("conflict", "the disk has room for a swap file of %d MB at most, because %d MB stay free", s.room()>>20, s.disk.spare()>>20)
	}
	return nil
}

type memoryRoom struct{ total, available int64 }

var memoryLine = lazyre.New(`(?m)^(MemTotal|MemAvailable):\s+(\d+) kB$`)

func readMemory() (m memoryRoom, err error) {
	text, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return m, fmt.Errorf("read how much memory is free: %w", err)
	}
	for _, line := range memoryLine.FindAllStringSubmatch(string(text), -1) {
		kib, _ := strconv.ParseInt(line[2], 10, 64)
		if line[1] == "MemTotal" {
			m.total = kib << 10
		} else {
			m.available = kib << 10
		}
	}
	if m.total == 0 || m.available == 0 {
		return m, errors.New("the kernel doesn't say how much memory is free")
	}
	return m, nil
}

// arrangeSwap makes the file have this size and be in use; 0 removes it. It starts from any state, also one that was cut off, so
// it is the way forward and the way back.
func arrangeSwap(ctx context.Context, size int64) error {
	now, err := readSwap()
	if err != nil {
		return err
	}
	if size == 0 {
		return removeSwap(ctx, now)
	}
	if !now.active || now.size != size {
		if err := stopSwap(ctx, now); err != nil {
			return err
		}
		progress(ctx, "Reserving %d MB on the disk", size>>20)
		if err := fsx.Allocate(swapFile, size); err != nil {
			if errors.Is(err, syscall.ENOSPC) {
				return proto.Errorf("failed", "the disk has no room for this swap file")
			}
			return err
		}
		if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Mkswap, Args: []string{"--", swapFile}}); err != nil {
			return fmt.Errorf("prepare the swap file: %w", err)
		}
	}
	var unit fsx.Txn
	changed, err := unit.Write(swapUnitFile, []byte(swapUnitText), 0o644, 0)
	if err == nil && changed {
		err = systemctl(ctx, "daemon-reload")
	}
	if err != nil {
		return err
	}
	if err := systemctl(ctx, "enable", "--now", "--", swapUnit); err != nil {
		return fmt.Errorf("switch the swap file on: %w", err)
	}
	return expectSwap(true)
}

func stopSwap(ctx context.Context, now swapState) error {
	if !now.active {
		return nil
	}
	if now.used > 0 {
		progress(ctx, "Moving %d MB from the swap file back into memory", now.used>>20)
	}
	if err := systemctl(ctx, "stop", "--", swapUnit); err != nil {
		return fmt.Errorf("switch the swap file off: %w", err)
	}
	return expectSwap(false)
}

func removeSwap(ctx context.Context, now swapState) error {
	if err := stopSwap(ctx, now); err != nil {
		return err
	}
	if exists(swapUnitFile) {
		if err := systemctl(ctx, "disable", "--", swapUnit); err != nil {
			return fmt.Errorf("remove the swap file: %w", err)
		}
	}
	if err := errors.Join(fsx.Discard(swapUnitFile), fsx.Discard(swapFile)); err != nil {
		return err
	}
	return systemctl(ctx, "daemon-reload")
}

// expectSwap asks the kernel, because systemd counts some failures as done.
func expectSwap(active bool) error {
	table, err := os.ReadFile("/proc/swaps")
	if err != nil {
		return fmt.Errorf("read the swap areas: %w", err)
	}
	if slices.ContainsFunc(parseSwaps(string(table)), func(s swapArea) bool { return s.path == swapFile }) == active {
		return nil
	}
	if active {
		return errors.New("the kernel doesn't use the swap file")
	}
	return errors.New("the kernel still uses the swap file")
}
