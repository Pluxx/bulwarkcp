package ask

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// takeTurn: one question at a time for a workspace, and so many a day. The file has the day and how many there were.
func (r Room) takeTurn(now time.Time) (free func(), err error) {
	dir := filepath.Join(r.home(), ".consoles")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "asked"), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, fmt.Errorf("count the questions: %w. If your commands run in a sandbox, ask to run this one outside of it", err)
	}
	free = func() { _ = f.Close() }
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() { // reading from a pipe would never end
		free()
		return nil, errors.Join(err, problemf("%s is no file, so the questions can't be counted. Delete it.", f.Name()))
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil { //nolint:gosec // a small number
		free()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, problemf("Another question is being answered in this workspace. Only one is possible at a time: go on with something else and ask again in some minutes.")
		}
		return nil, err
	}
	if err := count(f, now); err != nil {
		free()
		return nil, err
	}
	return free, nil
}

func count(f *os.File, now time.Time) error {
	text, err := io.ReadAll(io.LimitReader(f, 100))
	if err != nil {
		return err
	}
	today, day, asked := now.Format(time.DateOnly), "", 0
	if _, err := fmt.Sscan(string(text), &day, &asked); err != nil || day != today || asked < 0 {
		asked = 0
	}
	if asked >= perDay {
		return problemf("This workspace has asked %d times today, which is the limit. Go on without another opinion.", perDay)
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteAt(fmt.Appendf(nil, "%s %d\n", today, asked+1), 0)
	return err
}
