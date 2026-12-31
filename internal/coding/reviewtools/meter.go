package reviewtools

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Meter is a folder in which all processes of one run count what they gave out. A tool can start several, and a new one after an error.
type Meter string

type used struct {
	Calls  int `json:"calls"`
	Output int `json:"output"`
	Beyond int `json:"beyond"` // calls after the limit
}

func (m Meter) count() string { return filepath.Join(string(m), "used.json") }
func (m Meter) bell() string  { return filepath.Join(string(m), "over") }

// Watch begins at zero and calls over once if the model goes on after the limit, so that somebody ends the tool.
func (m Meter) Watch(over func()) (stop func(), err error) {
	if err := errors.Join(os.RemoveAll(string(m)), os.MkdirAll(string(m), 0o700)); err != nil {
		return nil, fmt.Errorf("prepare the limit: %w", err)
	}
	if err := unix.Mkfifo(m.bell(), 0o600); err != nil {
		return nil, fmt.Errorf("prepare the limit: %w", err)
	}
	pipe, err := os.OpenFile(m.bell(), os.O_RDWR|unix.O_NONBLOCK, 0) // open for writing, too, or it ends when the first writer goes
	if err != nil {
		return nil, fmt.Errorf("prepare the limit: %w", err)
	}
	go func() {
		if n, _ := pipe.Read(make([]byte, 1)); n > 0 {
			over()
		}
	}()
	return func() { _ = pipe.Close() }, nil
}

func (m Meter) ring() {
	pipe, err := os.OpenFile(m.bell(), os.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return // nobody listens any more
	}
	defer pipe.Close()
	_, _ = pipe.Write([]byte{1})
}

func (m Meter) change(by func(*used)) (now used, err error) {
	f, err := os.OpenFile(m.count(), os.O_RDWR|os.O_CREATE|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return now, err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil { //nolint:gosec // a small number
		return now, err
	}
	text, err := io.ReadAll(io.LimitReader(f, 1000))
	if err != nil {
		return now, err
	}
	if len(text) > 0 {
		if err := json.Unmarshal(text, &now); err != nil {
			return now, err
		}
	}
	by(&now)
	if text, err = json.Marshal(now); err != nil {
		return now, err
	}
	_, err = f.WriteAt(text, 0) // the numbers only grow, so nothing old stays behind
	return now, err
}

// call counts one, and says whether it comes after the limit. Some more are only refused, since the model may still hand in what it has.
func (m Meter) call() (beyond int, err error) {
	now, err := m.change(func(u *used) {
		if u.Calls++; u.Calls > maxCalls || u.Output > maxOutput {
			u.Beyond++
		}
	})
	if now.Beyond > patience {
		m.ring()
	}
	return now.Beyond, err
}

func (m Meter) gave(bytes int) error {
	_, err := m.change(func(u *used) { u.Output += bytes })
	return err
}
