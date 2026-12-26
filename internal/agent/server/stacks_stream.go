package server

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

// An archive of a stack passes through several processes. When one of them dies, the next only sees a stream that ends, like that of a
// complete archive. So it travels in blocks, each after its length, and only the sender's success adds the end mark: a block without content.

type blockWriter struct{ to io.Writer }

const maxBlock = 1 << 20

func (b blockWriter) Write(p []byte) (written int, err error) {
	for len(p) > 0 {
		n := min(len(p), maxBlock)
		if err := b.length(n); err != nil {
			return written, err
		}
		if n, err = b.to.Write(p[:n]); err != nil {
			return written + n, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

func (b blockWriter) length(n int) error {
	_, err := b.to.Write(binary.BigEndian.AppendUint32(nil, uint32(n))) //nolint:gosec // up to maxBlock
	return err
}

func (b blockWriter) end() error { return b.length(0) }

var errBrokenOff = errors.New("the archive broke off before its end")

// blockReader returns io.EOF only after the end mark.
type blockReader struct {
	from io.Reader
	left int
	err  error
}

func (b *blockReader) Read(p []byte) (int, error) {
	if b.err != nil || len(p) == 0 {
		return 0, b.err
	}
	if b.left == 0 {
		if b.err = b.next(); b.err != nil {
			return 0, b.err
		}
	}
	n, err := b.from.Read(p[:min(len(p), b.left)])
	b.left -= n
	b.err = brokenOff(err)
	return n, b.err
}

func (b *blockReader) next() error {
	var length [4]byte
	if _, err := io.ReadFull(b.from, length[:]); err != nil {
		return brokenOff(err)
	}
	n := binary.BigEndian.Uint32(length[:])
	if n == 0 {
		return io.EOF
	}
	if n > maxBlock {
		return errors.New("the archive is damaged")
	}
	b.left = int(n)
	return nil
}

func brokenOff(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errBrokenOff
	}
	return err
}

// filePipe is pipe with a pipe of the kernel. from gives its end to a process, which can then end while the other side still reads.
func filePipe(from, to func(*os.File) error) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		err := to(r)
		_ = r.Close()
		done <- err
	}()
	err = from(w)
	_ = w.Close()
	if received := <-done; !errors.Is(received, err) || err == nil {
		err = errors.Join(err, received)
	}
	return err
}

// idleLimit is generous: restic can wait minutes for a slow storage before it takes more.
const idleLimit = 15 * time.Minute

// streamWatch ends work whose stream stands still. The processes of a stack belong to its user, who can stop one without ending it,
// and the backups of others wait for the same repository.
type streamWatch struct {
	io.Reader
	limit time.Duration
	timer *time.Timer
	tail  bool // the time after the end of the stream counts, too
}

func watchStream(ctx context.Context, limit time.Duration, tail bool) (context.Context, *streamWatch) {
	ctx, cancel := context.WithCancelCause(ctx)
	timer := time.AfterFunc(limit, func() {
		cancel(proto.Errorf("failed", "the work stood still for %d minutes, so it was ended", int(limit.Minutes())))
	})
	return ctx, &streamWatch{limit: limit, timer: timer, tail: tail}
}

func (w *streamWatch) Read(p []byte) (int, error) {
	n, err := w.Reader.Read(p)
	switch {
	case err != nil && !w.tail:
		w.timer.Stop()
	case err != nil || n > 0:
		w.timer.Reset(w.limit)
	}
	return n, err
}

// verdict replaces "canceled" by the reason.
func (w *streamWatch) verdict(ctx context.Context, err error) error {
	w.timer.Stop()
	var idle *proto.Error
	if err != nil && errors.As(context.Cause(ctx), &idle) {
		return idle
	}
	return err
}

// stackArchive is the name of the one file in a stack's snapshot.
const stackArchive = "stack.tar"

// save stores the archive from the blocks of stdin.
func (j resticJob) save(ctx context.Context, blocks io.Reader) error {
	result, err := j.saveArchive(ctx, &blockReader{from: blocks})
	if err != nil {
		if result.Snapshot != "" {
			err = errors.Join(err, j.discard(ctx, result.Snapshot))
		}
		return err
	}
	if err := j.saved(ctx, result); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(ops.StackBackupOut{
		Snapshot: result.Snapshot, Size: result.Bytes, Stored: j.stored(ctx), Token: changedToken(j.Cloud),
	})
}

// saveArchive never lets restic see the end of an archive that broke off, because restic would store that as a good snapshot: the pipe
// stays open until restic was stopped.
func (j resticJob) saveArchive(ctx context.Context, archive io.Reader) (result backupLog, err error) {
	read, write, err := os.Pipe()
	if err != nil {
		return result, err
	}
	defer write.Close()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	copied := make(chan error, 1)
	go func() {
		_, err := io.Copy(write, archive)
		if err == nil {
			err = write.Close()
		}
		copied <- err
		if err != nil {
			stop()
		}
	}()
	j.stdin = read
	_, err = j.restic(ctx, nil, result.line, "backup", "--json", "--host", j.host(), "--tag", j.tag(), "--stdin", "--stdin-filename", stackArchive)
	read.Close()
	if err == nil {
		return result, <-copied
	}
	select {
	case failed := <-copied:
		if failed != nil && !errors.Is(failed, syscall.EPIPE) { // that is why restic was stopped
			return result, failed
		}
	default: // the sender may go on for long
	}
	return result, err
}

// discard removes a snapshot that restic reported although something failed.
func (j resticJob) discard(ctx context.Context, snapshot string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if _, err := j.restic(ctx, nil, nil, "forget", snapshot); err != nil {
		return fmt.Errorf("the incomplete snapshot %.8s could not be removed: %w", snapshot, err)
	}
	return nil
}

// load writes the archive of a snapshot to stdout as blocks, after checking that the snapshot belongs to the stack.
func (j resticJob) load(ctx context.Context) error {
	list, err := j.snapshots(ctx)
	if err != nil {
		return err
	}
	id, err := matchSnapshot(list, j.Snapshot)
	if err != nil {
		return err
	}
	out := blockWriter{os.Stdout}
	if _, err := j.restic(ctx, out, nil, "dump", id, "/"+stackArchive); err != nil {
		return err
	}
	return out.end()
}
