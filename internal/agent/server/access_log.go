package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

// accessLogChunk is less than 1 MB once it is encoded for the answer.
const accessLogChunk = 640 << 10

func (a *Agent) SiteAccessLog(_ context.Context, in ops.SiteAccessLogIn) (out ops.SiteAccessLogOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	dir, err := os.OpenRoot(render.SitesDir + in.Name + "/logs")
	if err != nil {
		return out, err
	}
	defer dir.Close()
	return readAccessLog(dir, in, 0)
}

type logFile struct {
	*os.File
	inode, size int64
}

// readAccessLog continues in the file the caller read last, by its inode, because logrotate renames it. A file rotated away
// twice is given up: starting over in an older one could count requests again.
func readAccessLog(dir *os.Root, in ops.SiteAccessLogIn, owner uint32) (out ops.SiteAccessLogOut, err error) {
	if err := ownedBy(dir, owner); err != nil {
		return out, err
	}
	out.Data, out.Inode, out.Offset = []byte{}, in.Inode, in.Offset
	current, err := openLog(dir, "access.log")
	if err != nil {
		return out, err
	}
	if current != nil {
		defer current.Close()
	}
	if in.Inode != 0 && (current == nil || current.inode != in.Inode) {
		rotated, err := openLog(dir, "access.log.1")
		if err != nil {
			return out, err
		}
		if rotated != nil {
			defer rotated.Close()
			// nginx writes to the rotated file until it reloads. The first line in the new one says that this is over.
			over := current != nil && current.size > 0
			if rotated.inode == in.Inode && (rotated.size > in.Offset || !over) {
				return rotated.after(in.Offset, over)
			}
		}
	}
	if current == nil {
		return out, nil
	}
	offset := in.Offset
	if current.inode != in.Inode || offset > current.size { // a new file, or one that was emptied
		offset = 0
	}
	return current.after(offset, false)
}

func ownedBy(dir *os.Root, owner uint32) error {
	st, err := dir.Stat(".")
	if err != nil {
		return err
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || sys.Uid != owner || st.Mode().Perm()&0o022 != 0 {
		return proto.Errorf("denied", "the log folder can be changed by others than root")
	}
	return nil
}

// openLog returns nil for a file that doesn't exist. Its owner says nothing: nginx gives open logs to its own user when it
// gets USR1. Only root can put a name into the folder.
func openLog(dir *os.Root, name string) (*logFile, error) {
	st, err := dir.Lstat(name) // os.Root itself follows links inside the folder
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, proto.Errorf("denied", "%s is not a file", name)
	}
	f, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe would block
	if errors.Is(err, fs.ErrNotExist) {                             // rotated just now
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err == nil && !opened.Mode().IsRegular() {
		err = proto.Errorf("denied", "%s is not a file", name)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	st = opened
	return &logFile{f, int64(st.Sys().(*syscall.Stat_t).Ino), st.Size()}, nil
}

// after reads whole lines. The rest of a line follows with the next call, except when nobody will write it any more or it is
// longer than a chunk.
func (f *logFile) after(offset int64, complete bool) (out ops.SiteAccessLogOut, err error) {
	data, err := io.ReadAll(io.NewSectionReader(f, offset, accessLogChunk))
	if err != nil {
		return out, fmt.Errorf("read %s: %w", f.Name(), err)
	}
	atEnd := complete && offset+int64(len(data)) >= f.size
	if end := bytes.LastIndexByte(data, '\n') + 1; !atEnd && (end > 0 || len(data) < accessLogChunk) {
		data = data[:end]
	}
	return ops.SiteAccessLogOut{Data: data, Inode: f.inode, Offset: offset + int64(len(data))}, nil
}

// accessLine is a line in the format "bulwarkcp" of internal/render. The slices are parts of it.
type accessLine struct {
	at              int64
	request, status []byte
	bytes, seconds  []byte
}

// parseAccessLine takes 203.0.113.7 - user [2026-12-25T14:00:00+01:00] "GET /x HTTP/1.1" 200 12 "referer" "agent" example.com 0.004
// nginx writes quotes and control characters in all of its values as \xXX, so the first quote begins the request.
func parseAccessLine(line []byte) (l accessLine, ok bool) {
	const stamp = len("[2026-12-25T14:00:00+01:00] ")
	head, rest, ok := bytes.Cut(line, []byte(`"`))
	if !ok || len(head) < stamp {
		return l, false
	}
	at, err := time.Parse("["+time.RFC3339+"] ", string(head[len(head)-stamp:]))
	if err != nil {
		return l, false
	}
	request, rest, ok := bytes.Cut(rest, []byte(`"`))
	if !ok || len(rest) < len(" 200 ") || rest[0] != ' ' || rest[4] != ' ' {
		return l, false
	}
	size, _, _ := bytes.Cut(rest[5:], []byte(" "))
	return accessLine{at: at.Unix(), request: request, status: rest[1:4], bytes: size, seconds: rest[bytes.LastIndexByte(rest, ' ')+1:]}, true
}
