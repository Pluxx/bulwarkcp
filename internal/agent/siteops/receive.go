package siteops

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

// FileFacts is what the source says about a file. Size is -1 and Hash is empty where it doesn't know them.
type FileFacts struct {
	Size int64  `json:"size"`
	Hash string `json:"hash"` // one of Checksums
	Sum  string `json:"sum"`  // hexadecimal
}

// Arriving is the first frame for Receive.
type Arriving struct {
	Path      string `json:"path"`
	Overwrite bool   `json:"overwrite"`
	MaxBytes  int64  `json:"max_bytes"`
	FileFacts
}

// Receive stores a file that arrives in frames. It gets its name only after FrameEnd and if size and checksum are right; else nothing of
// it is left. The errors name no file, because the agent's log must not tell what somebody has in a drive.
func Receive(ctx context.Context, root *os.Root, from io.Reader) (out struct{}, err error) {
	frames := NewFrameReader(from)
	in, err := arriving(frames)
	if err != nil {
		return out, err
	}
	target, mode, err := in.place(root)
	if err != nil {
		return out, nameless(err)
	}
	folder, err := root.OpenRoot(path.Dir(target)) // finds the unfinished file also after somebody renamed the folder
	if errors.Is(err, fs.ErrNotExist) {
		return out, proto.Errorf("conflict", "the folder for the file doesn't exist")
	}
	if err != nil {
		return out, nameless(err)
	}
	defer folder.Close()
	part := uploadPart(target)
	f, err := openUpload(root, part, 0)
	if err != nil {
		return out, nameless(err)
	}
	ours, err := f.Stat()
	if err == nil {
		err = in.store(ctx, frames, f)
	}
	if err == nil {
		err = nameless(errors.Join(f.Chmod(mode), f.Sync()))
	}
	err = errors.Join(err, nameless(f.Close()))
	if !isStill(root, part, ours) {
		err = errors.Join(err, proto.Errorf("conflict", "something else was stored under this name meanwhile"))
		if name := path.Base(part); isStill(folder, name, ours) {
			err = errors.Join(err, nameless(dropPart(folder, name)))
		}
		return out, err
	}
	if err == nil {
		err = nameless(rename(root, part, target, in.Overwrite))
	}
	if err != nil {
		return out, errors.Join(err, nameless(dropPart(root, part)))
	}
	return out, nil
}

func arriving(frames *FrameReader) (in Arriving, err error) {
	kind, body, err := frames.Next()
	if err != nil {
		return in, incomplete(err)
	}
	if kind != FrameHead {
		return in, errStrangeFrame
	}
	if err := proto.Decode(body, &in); err != nil {
		return in, err
	}
	return in, validate.FilePath(in.Path)
}

var errStrangeFrame = errors.New("the stream has a part that doesn't belong there")

func incomplete(err error) error {
	return fmt.Errorf("the file didn't arrive completely, so nothing was stored: %w", err)
}

func (in Arriving) place(root *os.Root) (target string, mode fs.FileMode, err error) {
	target, err = resolve(root, in.Path)
	if err != nil {
		return "", 0, err
	}
	if target == "." {
		return "", 0, proto.Errorf("invalid", "not a file name")
	}
	if _, err := root.Lstat(target); err == nil && !in.Overwrite {
		return "", 0, proto.Errorf("conflict", "exists already")
	}
	mode, err = checkTarget(root, target, "")
	return target, mode, err
}

func (in Arriving) store(ctx context.Context, frames *FrameReader, f io.Writer) error {
	var sum hash.Hash
	if in.Hash != "" {
		var err error
		if sum, err = newChecksum(in.Hash); err != nil {
			return err
		}
		f = io.MultiWriter(f, sum)
	}
	for size := int64(0); ; {
		kind, body, err := frames.Next()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch {
		case err != nil:
			return incomplete(err)
		case kind == FrameEnd:
			return in.compare(size, sum)
		case kind != FrameData:
			return errStrangeFrame
		}
		if size += int64(len(body)); size > in.MaxBytes {
			return TooLarge(in.MaxBytes)
		}
		if _, err := f.Write(body); err != nil {
			return nameless(err)
		}
	}
}

func TooLarge(limit int64) error {
	return proto.Errorf("invalid", "the file is larger than the %d MB that are allowed", limit>>20)
}

func (f FileFacts) compare(size int64, sum hash.Hash) error {
	if f.Size >= 0 && size != f.Size {
		return incomplete(fmt.Errorf("%d bytes instead of %d", size, f.Size))
	}
	if sum != nil && !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), f.Sum) {
		return incomplete(errors.New("its checksum is wrong"))
	}
	return nil
}

// isStill: an upload to the same place has the same unfinished file, and the site can put anything there.
func isStill(root *os.Root, part string, ours fs.FileInfo) bool {
	there, err := root.Lstat(part)
	return err == nil && os.SameFile(ours, there)
}

// uploadPart is where a file lies until it is complete.
func uploadPart(target string) string {
	return path.Join(path.Dir(target), ops.UploadName(path.Base(target)))
}

// ArrivingFolder makes a folder for Receive, with the same care for names in errors.
func ArrivingFolder(ctx context.Context, root *os.Root, in ops.FileMkdirIn) (ops.FileMkdirOut, error) {
	out, err := Mkdir(ctx, root, in)
	return out, nameless(err)
}

type DropPartIn struct {
	Path string `json:"path"` // of the finished file
}

func (in DropPartIn) Validate() error { return validate.FilePath(in.Path) }

// DropPart deletes what a Receive has left that was killed.
func DropPart(_ context.Context, root *os.Root, in DropPartIn) (out struct{}, err error) {
	target, err := resolve(root, in.Path)
	if err != nil {
		return out, nameless(err)
	}
	return out, nameless(dropPart(root, uploadPart(target)))
}

func dropPart(root *os.Root, part string) error {
	if err := root.Remove(part); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// nameless is for errors of functions that people call for their own files, where a name helps.
func nameless(err error) error {
	if coded, ok := errors.AsType[*proto.Error](err); ok {
		text := "the file can't be stored under this name"
		switch coded.Code {
		case "denied":
			text = "a link leads outside the site's app folder"
		case "conflict":
			text = "something with this name is there already"
		}
		return proto.Errorf(coded.Code, "%s", text)
	}
	if p, ok := errors.AsType[*fs.PathError](err); ok {
		return p.Err
	}
	if l, ok := errors.AsType[*os.LinkError](err); ok {
		return l.Err
	}
	return err
}
