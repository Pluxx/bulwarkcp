// Package hostprobe takes small measurements of the disk and the network that can be repeated for days without slowing the server down.
package hostprobe

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

const (
	fileSize  = 64 << 20
	block     = 1 << 20
	access    = 4 << 10
	accesses  = 1000 // at most, for reads and for writes
	partLimit = 5 * time.Second
	spare     = 1 << 30
)

// ErrSpace says that the test file would take the last space.
var ErrSpace = errors.New("less than 1 GB free")

// Disk holds milliseconds of single 4k accesses, each waiting for the disk, and bytes a second for large ones. Slow is what
// one access in twenty exceeds.
type Disk struct {
	ReadMS      float64 `json:"read_ms"`
	WriteMS     float64 `json:"write_ms"`
	SlowReadMS  float64 `json:"slow_read_ms"`
	SlowWriteMS float64 `json:"slow_write_ms"`
	ReadSpeed   int64   `json:"read_speed"`
	WriteSpeed  int64   `json:"write_speed"`
}

// MeasureDisk goes around the memory of the kernel (O_DIRECT), which would answer instead of the disk.
func MeasureDisk(ctx context.Context, dir string) (d Disk, err error) {
	var space unix.Statfs_t
	if err := unix.Statfs(dir, &space); err != nil {
		return d, err
	}
	if space.Bavail*uint64(space.Bsize) < fileSize+spare {
		return d, ErrSpace
	}
	file, err := os.CreateTemp(dir, "probe-*")
	if err != nil {
		return d, err
	}
	defer file.Close()
	if err := os.Remove(file.Name()); err != nil { // without a name nothing is left behind, whatever happens
		return d, err
	}
	fd := int(file.Fd())
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFL, unix.O_DIRECT); err != nil {
		return d, err
	}
	buffer, err := unix.Mmap(-1, 0, block, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_ANON|unix.MAP_PRIVATE) // aligned, as O_DIRECT wants it
	if err != nil {
		return d, err
	}
	defer func() { err = errors.Join(err, unix.Munmap(buffer)) }()
	random := rand.NewChaCha8([32]byte{1})
	if _, err := random.Read(buffer); err != nil { // some disks skip zeros
		return d, err
	}

	written := int64(0)
	d.WriteSpeed, err = speed(ctx, func(at int64) (int, error) {
		n, err := unix.Pwrite(fd, buffer, at)
		written = max(written, at+int64(n))
		return n, err
	}, func() error { return unix.Fdatasync(fd) })
	if err != nil {
		return d, err
	}
	places := written / access
	if places == 0 {
		return d, errors.New("the disk took nothing in")
	}
	small := buffer[:access]
	if d.WriteMS, d.SlowWriteMS, err = latency(ctx, places, func(at int64) error {
		if _, err := unix.Pwrite(fd, small, at); err != nil {
			return err
		}
		return unix.Fdatasync(fd)
	}); err != nil {
		return d, err
	}
	if d.ReadMS, d.SlowReadMS, err = latency(ctx, places, func(at int64) error {
		_, err := unix.Pread(fd, small, at)
		return err
	}); err != nil {
		return d, err
	}
	d.ReadSpeed, err = speed(ctx, func(at int64) (int, error) {
		if at >= written {
			return 0, nil
		}
		return unix.Pread(fd, buffer, at)
	}, func() error { return nil })
	return d, err
}

// speed moves the file in large blocks, or as much of it as fits into the time.
func speed(ctx context.Context, move func(at int64) (int, error), finish func() error) (int64, error) {
	start, done := time.Now(), int64(0)
	for done < fileSize && time.Since(start) < partLimit {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := move(done)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			break
		}
		done += int64(n)
	}
	if err := finish(); err != nil {
		return 0, err
	}
	return int64(float64(done) / time.Since(start).Seconds()), nil
}

func latency(ctx context.Context, places int64, try func(at int64) error) (middle, slow float64, err error) {
	times := make([]time.Duration, 0, accesses)
	for start := time.Now(); len(times) < accesses && time.Since(start) < partLimit; {
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		begin := time.Now()
		if err := try(rand.Int64N(places) * access); err != nil { //nolint:gosec // only spreads the accesses
			return 0, 0, err
		}
		times = append(times, time.Since(begin))
	}
	return milliseconds(times, 0.5), milliseconds(times, 0.95), nil
}

// milliseconds sorts the times and returns the one that the given share doesn't exceed.
func milliseconds(times []time.Duration, share float64) float64 {
	if len(times) == 0 {
		return 0
	}
	slices.Sort(times)
	return float64(times[int(share*float64(len(times)-1))].Microseconds()) / 1000
}
