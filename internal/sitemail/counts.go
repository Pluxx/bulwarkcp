package sitemail

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

const (
	step        = 10 * time.Minute
	limitPeriod = time.Hour
	keepCounts  = 24 * time.Hour
	countsFile  = "counts.json"
	lockFile    = "lock"
	maxCounts   = 64 << 10
)

// Counts are the messages of a site in the last 24 hours, in steps of 10 minutes. Nothing here tells who wrote to whom.
type Counts struct {
	Steps map[int64]*Numbers `json:"steps"` // by the start of the step
	// LastError stays for 24 hours. SignIn says that it was the provider refusing the account.
	LastError string `json:"last_error,omitempty"`
	SignIn    bool   `json:"sign_in,omitempty"`
	// In nanoseconds: an error and a success can come in the same second.
	ErrorAt int64 `json:"error_at,omitempty"`
	SentAt  int64 `json:"sent_at,omitempty"`
}

type Numbers struct {
	Taken   int64 `json:"taken,omitempty"` // recipients of what began to send, which is what the limit is about
	Sent    int64 `json:"sent,omitempty"`
	Failed  int64 `json:"failed,omitempty"`
	Refused int64 `json:"refused,omitempty"` // over the limit
}

func (c *Counts) now(at time.Time) *Numbers {
	key := at.Truncate(step).Unix()
	if c.Steps == nil {
		c.Steps = map[int64]*Numbers{}
	}
	if c.Steps[key] == nil {
		c.Steps[key] = &Numbers{}
	}
	return c.Steps[key]
}

// since adds up the steps that a period touches, so that never more than the limit goes out in any hour. Steps in the future, from
// before the clock was set, count as well.
func (c *Counts) since(at time.Time) (sum Numbers) {
	from := at.Truncate(step).Unix()
	for key, n := range c.Steps {
		if n != nil && key >= from {
			sum.Taken += n.Taken
			sum.Sent += n.Sent
			sum.Failed += n.Failed
			sum.Refused += n.Refused
		}
	}
	return sum
}

func (c *Counts) forget(now time.Time) {
	for key := range c.Steps {
		if key < now.Add(-keepCounts).Unix() || key > now.Add(keepCounts).Unix() {
			delete(c.Steps, key)
		}
	}
	if c.ErrorAt < now.Add(-keepCounts).UnixNano() {
		c.LastError, c.SignIn, c.ErrorAt = "", false, 0
	}
}

func (c *Counts) fail(err error, now time.Time) {
	c.now(now).Failed++
	c.LastError, c.SignIn = textOf(err)
	c.ErrorAt = now.UnixNano()
}

// Day returns the numbers of the last 24 hours.
func (c *Counts) Day(now time.Time) Numbers {
	c.forget(now)
	return c.since(now.Add(-keepCounts))
}

// ledger is the state folder of one site. All processes for this site share it.
type ledger struct{ dir string }

// change never leaves half a file behind: a site that uses up its memory could otherwise get rid of its limit.
func (l ledger) change(edit func(*Counts) error) error {
	root, err := os.OpenRoot(l.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := root.OpenFile(lockFile, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return fmt.Errorf("lock the counts: %w", err)
	}
	c, err := readCounts(root)
	if err != nil {
		return err
	}
	refusal := edit(&c)
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	const next = countsFile + ".new"
	f, err := root.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return errors.Join(root.Rename(next, countsFile), refusal)
}

func readCounts(root *os.Root) (c Counts, err error) {
	f, err := root.OpenFile(countsFile, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return c, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxCounts {
		return c, errors.New("the counts of the mail are damaged")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxCounts))
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("the counts of the mail are damaged: %w", err)
	}
	return c, nil
}

// ReadCounts is for root, who doesn't trust the folder. A site that never sent anything has none.
func ReadCounts(dir string) (Counts, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return Counts{}, nil
	}
	if err != nil {
		return Counts{}, err
	}
	defer root.Close()
	return readCounts(root)
}

// take counts a message before it goes out, or refuses it.
func (l ledger) take(limit, recipients int, now time.Time) error {
	return l.change(func(c *Counts) error {
		c.forget(now)
		if c.since(now.Add(-limitPeriod)).Taken+int64(recipients) > int64(limit) {
			c.now(now).Refused++
			return refuse(fmt.Sprintf("This site may write to %d recipients in an hour, which this message would exceed. Try again later.", limit))
		}
		c.now(now).Taken += int64(recipients)
		return nil
	})
}

func (l ledger) sent(now time.Time) error {
	return l.change(func(c *Counts) error {
		c.now(now).Sent++
		c.SentAt = now.UnixNano()
		return nil
	})
}

func (l ledger) failed(cause error, now time.Time) error {
	return l.change(func(c *Counts) error {
		c.forget(now)
		c.fail(cause, now)
		return nil
	})
}
