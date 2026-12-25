package server

import (
	"bytes"
	"context"
	"io"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/proto"
)

// roomForRestore returns how much a restore may write. A backup can hold far more than it seems to: a small file unpacks to many
// gigabytes. most is what the panel allows, 0 without a limit. In place, the live files give their room, because most of them are replaced.
func roomForRestore(ctx context.Context, site string, inPlace bool, most int64) (int64, error) {
	app := sitePath(site) + "/app"
	free, err := space(app)
	if err != nil {
		return 0, err
	}
	limit := max(free-diskReserve, 0)
	if most > 0 {
		limit = min(limit, most)
	}
	if !inPlace {
		return limit, nil
	}
	used, err := diskUsage(ctx, app)
	return limit + used, err
}

func diskUsage(ctx context.Context, folder string) (int64, error) {
	var total bytes.Buffer
	_, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.Du, Args: []string{"--summarize", "--one-file-system", "--no-dereference", "--block-size=1", "--", folder},
		Stdout: &total, OKExit: map[int]bool{1: true}, // files that vanish while it counts
	})
	if err != nil {
		return 0, err
	}
	size, _, _ := strings.Cut(total.String(), "\t")
	return strconv.ParseInt(size, 10, 64)
}

// restoreBound ends a tar stream that gets too long, or once others have filled the disk meanwhile.
type restoreBound struct {
	io.Reader
	folder  string
	floor   int64 // free space that stays
	limit   int64
	read    int64
	next    int64
	reached error
}

// newRestoreBound asks for less free space on a disk that is nearly full already: a restore in place may be what helps.
func newRestoreBound(folder string, limit int64) (*restoreBound, error) {
	free, err := space(folder)
	return &restoreBound{folder: folder, floor: min(diskReserve, free/2), limit: limit}, err
}

const roomStep = 64 << 20

func (b *restoreBound) Read(p []byte) (int, error) {
	if b.reached != nil {
		return 0, b.reached
	}
	n, err := b.Reader.Read(p)
	b.read += int64(n)
	if b.reached = b.check(); b.reached != nil {
		return 0, b.reached
	}
	return n, err
}

func (b *restoreBound) check() error {
	if b.read > b.limit {
		return proto.Errorf("failed", "the backup unpacks to more than the %d MB that have room", b.limit>>20)
	}
	if b.read < b.next {
		return nil
	}
	free, err := space(b.folder)
	b.next = b.read + min(roomStep, max((free-b.floor)/2, 1<<20)) // more often when it gets tight
	if err == nil && free < b.floor {
		err = proto.Errorf("failed", "the disk is almost full, so the backup was not unpacked to its end")
	}
	return err
}
