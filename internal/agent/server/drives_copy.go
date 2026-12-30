package server

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
)

// driveCopy passes a file from the unit that reads the drive to the helper that writes into the site. It holds one frame at a time.
type driveCopy struct {
	in    ops.DriveFetchIn
	room  func() error // fails once the disk is nearly full
	news  func(format string, args ...any)
	size  int64
	token string
	done  atomic.Bool // the receiver may store the file
	told  time.Time
	look  int64 // the size at which to ask for room again
}

const driveNews = 5 * time.Second

var (
	errReceiverGone = errors.New("the receiving process ended too early")
	errBrokenStream = errors.New("the process that reads the drive sent something unexpected")
)

func (c *driveCopy) run(ctx context.Context, send func(context.Context, io.Writer) error, receive func(context.Context, *os.File) error) error {
	return connect(ctx, send, c.relay, receive, &c.done)
}

// connect passes frames from one unit to another and waits for both sides. The first error ends the other side and is the one that counts:
// those that follow only tell that it ended. relay sets done once all has arrived.
func connect(
	ctx context.Context, send func(context.Context, io.Writer) error, relay func(io.Reader, io.Writer) error,
	receive func(context.Context, *os.File) error, done *atomic.Bool,
) error {
	stdin, toSite, err := os.Pipe() // a file, so that exec doesn't wait for the drive when the receiver has ended
	if err != nil {
		return err
	}
	fromDrive, toAgent := io.Pipe()
	ctx, fail := context.WithCancelCause(ctx)
	defer fail(nil)
	defer context.AfterFunc(ctx, func() { // the receiver sees an end without FrameEnd and deletes its unfinished file
		toSite.Close()
		fromDrive.CloseWithError(context.Cause(ctx))
	})()
	var others sync.WaitGroup
	others.Go(func() {
		err := send(ctx, toAgent)
		if err != nil {
			fail(err)
		}
		toAgent.CloseWithError(err)
	})
	others.Go(func() {
		if err := relay(fromDrive, toSite); err != nil && !errors.Is(err, errReceiverGone) { // else its own error says more
			fail(err)
		}
		toSite.Close()
	})
	err = receive(ctx, stdin)
	stdin.Close()
	if err == nil && !done.Load() { // the site can't be trusted to tell the truth
		err = errReceiverGone
	}
	if err != nil {
		fail(err)
	}
	others.Wait()
	if err != nil {
		return context.Cause(ctx)
	}
	return nil
}

func (c *driveCopy) relay(from io.Reader, to io.Writer) error {
	frames := siteops.NewFrameReader(from)
	c.told = time.Now()
	facts := siteops.FileFacts{Size: -1}
	for begun := false; ; {
		kind, body, err := frames.Next()
		if err != nil {
			return errors.Join(errBrokenStream, err)
		}
		switch {
		case kind == siteops.FrameEnd:
			return c.finish(frames, body, begun, to)
		case kind == siteops.FrameHead && !begun:
			begun = true
			if err := proto.Decode(body, &facts); err != nil {
				return errors.Join(errBrokenStream, err)
			}
			err = c.start(facts, to)
		case kind == siteops.FrameData && begun:
			err = c.pass(body, facts.Size, to)
		default:
			return errBrokenStream
		}
		if err != nil {
			return err
		}
	}
}

func (c *driveCopy) start(facts siteops.FileFacts, to io.Writer) error {
	if facts.Size > c.in.MaxBytes {
		return siteops.TooLarge(c.in.MaxBytes)
	}
	head := siteops.Arriving{Path: c.in.Target, Overwrite: c.in.Overwrite, MaxBytes: c.in.MaxBytes, FileFacts: facts}
	return receiverError(writeJSONFrame(to, siteops.FrameHead, head))
}

func (c *driveCopy) pass(body []byte, expected int64, to io.Writer) error {
	if c.size += int64(len(body)); c.size > c.in.MaxBytes {
		return siteops.TooLarge(c.in.MaxBytes)
	}
	if c.size > c.look {
		if err := c.room(); err != nil {
			return err
		}
		c.look = c.size + roomStep
	}
	c.tell(expected)
	return receiverError(siteops.WriteFrame(to, siteops.FrameData, body))
}

func (c *driveCopy) tell(expected int64) {
	if time.Since(c.told) < driveNews {
		return
	}
	c.told = time.Now()
	if expected < 0 {
		c.news("%d MB copied", c.size>>20)
		return
	}
	c.news("%d of %d MB copied", c.size>>20, expected>>20)
}

// finish lets the receiver store the file, once the unit has ended without an error.
func (c *driveCopy) finish(frames *siteops.FrameReader, body []byte, begun bool, to io.Writer) error {
	var end driveEnd
	if err := proto.Decode(body, &end); err != nil {
		return errors.Join(errBrokenStream, err)
	}
	if end.Error != nil {
		return end.Error
	}
	if !begun {
		return errBrokenStream
	}
	if _, _, err := frames.Next(); !errors.Is(err, io.EOF) {
		return errors.Join(errBrokenStream, err)
	}
	c.token = end.Token
	c.done.Store(true)
	return receiverError(siteops.WriteFrame(to, siteops.FrameEnd, nil))
}

func receiverError(err error) error {
	if err != nil {
		return errors.Join(errReceiverGone, err)
	}
	return nil
}
