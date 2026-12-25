package server

import (
	"os"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

// logFollower reads like the worker does: from the position the last answer named.
type logFollower struct {
	t   *testing.T
	dir *os.Root
	at  ops.SiteAccessLogOut
}

func newLogFollower(t *testing.T) (*logFollower, string) {
	path := t.TempDir()
	if err := os.Chmod(path, 0o750); err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	return &logFollower{t: t, dir: dir}, path + "/"
}

func (f *logFollower) read(want string) {
	f.t.Helper()
	out, err := readAccessLog(f.dir, ops.SiteAccessLogIn{Inode: f.at.Inode, Offset: f.at.Offset}, uint32(os.Getuid()))
	if err != nil {
		f.t.Fatal(err)
	}
	if string(out.Data) != want {
		f.t.Fatalf("got %.80q (%d bytes), want %.80q", out.Data, len(out.Data), want)
	}
	f.at = out
}

func appendLog(t *testing.T, name, text string) {
	t.Helper()
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func TestAccessLogFollowsRotation(t *testing.T) {
	f, dir := newLogFollower(t)
	current, rotated := dir+"access.log", dir+"access.log.1"
	f.read("") // no log yet
	appendLog(t, current, "1\n2\nhal")
	f.read("1\n2\n")
	appendLog(t, current, "f\n")
	f.read("half\n")

	if err := os.Rename(current, rotated); err != nil {
		t.Fatal(err)
	}
	f.read("") // between the rename and the new file
	appendLog(t, current, "")
	appendLog(t, rotated, "late\ncut") // nginx has not reloaded yet
	f.read("late\n")
	appendLog(t, current, "new\n")
	f.read("cut")
	f.read("new\n")
	f.read("")

	if err := os.Truncate(current, 0); err != nil {
		t.Fatal(err)
	}
	appendLog(t, current, "x\n")
	f.read("x\n")

	f.at.Inode += 1 << 40 // rotated away twice: neither file is the known one
	f.read("x\n")
}

func TestAccessLogInChunks(t *testing.T) {
	f, dir := newLogFollower(t)
	line := strings.Repeat("x", 999) + "\n"
	appendLog(t, dir+"access.log", strings.Repeat(line, 1000))
	first := accessLogChunk / len(line)
	f.read(strings.Repeat(line, first))
	f.read(strings.Repeat(line, 1000-first))
	appendLog(t, dir+"access.log", strings.Repeat("y", accessLogChunk+5)+"\n")
	f.read(strings.Repeat("y", accessLogChunk)) // an endless line must not block the rest
	f.read("yyyyy\n")
}

func TestAccessLogRefusesWhatRootDidNotMake(t *testing.T) {
	uid := uint32(os.Getuid())
	refuses := func(name string, dir *os.Root, owner uint32) {
		t.Helper()
		if out, err := readAccessLog(dir, ops.SiteAccessLogIn{}, owner); err == nil {
			t.Errorf("%s: read %q", name, out.Data)
		}
	}
	f, path := newLogFollower(t)
	appendLog(t, path+"secret", "s\n")
	refuses("folder of someone else", f.dir, uid+1)
	if err := os.Symlink("secret", path+"access.log"); err != nil {
		t.Fatal(err)
	}
	refuses("link", f.dir, uid)
	if err := os.Remove(path + "access.log"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+"access.log", 0o755); err != nil {
		t.Fatal(err)
	}
	refuses("folder instead of a file", f.dir, uid)
	if err := os.Chmod(path, 0o770); err != nil {
		t.Fatal(err)
	}
	refuses("folder others may change", f.dir, uid)
}
