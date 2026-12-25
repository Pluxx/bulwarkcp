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
	f, err := dir.Open(name)
	if errors.Is(err, fs.ErrNotExist) { // rotated just now
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if st, err = f.Stat(); err != nil {
		f.Close()
		return nil, err
	}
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
