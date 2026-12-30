package api

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/redact"
)

func equal(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func notFoundOr(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	return err
}

// found turns a change that met no row into errNotFound.
func found(rows int64, err error) error {
	if err == nil && rows == 0 {
		return errNotFound
	}
	return err
}

const maxName = 60

// checkName refuses names that are too long for the lists they are shown in, or that hide or forge text there and in
// the audit log.
func checkName(name string) error {
	if err := checkLength("name", name, maxName); err != nil {
		return err
	}
	if redact.Clean(name) != name || strings.ContainsAny(name, "\n\t") {
		return badInput("name", "The name contains characters that can't be shown.")
	}
	return nil
}

// linkMarks: mail programs and chats turn such text into links.
var linkMarks = regexp.MustCompile(`(?i)://|www\.|\.[a-z]{2,}/`)

// checkAccount refuses a name or address that could forge text where others read it. People choose their own.
func checkAccount(name, email string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if linkMarks.MatchString(name) {
		return badInput("name", "The name can't contain a link.")
	}
	if redact.Clean(email) != email {
		return badInput("email", "The address contains characters that can't be shown.")
	}
	return nil
}

func itoa(n int) string { return strconv.Itoa(n) }

func deref[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

// some leaves out what isn't set.
func some[T comparable](v T) *T {
	if v == *new(T) {
		return nil
	}
	return &v
}

func flag(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// mapAll converts a list; the result is never null in JSON.
func mapAll[A, B any](in []A, fn func(A) B) []B {
	out := make([]B, 0, len(in))
	for _, v := range in {
		out = append(out, fn(v))
	}
	return out
}

func toJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func fromJSON[T any](s string) (v T) {
	_ = json.Unmarshal([]byte(s), &v)
	return v
}

// limiter allows a number of attempts per key and minute. It holds at most limiterKeys keys.
type limiter struct {
	mu     sync.Mutex
	minute int64
	counts map[string]int
}

const limiterKeys = 10000

func (l *limiter) allow(key string, max int) bool { return l.count(key, max, false) }

// allowNew lets keys through that find no place. For work where a flood does less harm than keeping people out.
func (l *limiter) allowNew(key string, max int) bool { return l.count(key, max, true) }

func (l *limiter) count(key string, max int, whenFull bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.nextMinute()
	if len(l.counts) >= limiterKeys && l.counts[key] == 0 {
		return whenFull
	}
	l.counts[key]++
	return l.counts[key] <= max
}

// room says whether allow would let the key through, without counting.
func (l *limiter) room(key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.nextMinute()
	return l.counts[key] < max
}

func (l *limiter) nextMinute() {
	if now := time.Now().Unix() / 60; now != l.minute || l.counts == nil {
		l.minute, l.counts = now, map[string]int{}
	}
}

const maxStreams = 12

// streamCount limits the open event streams of each user.
type streamCount struct {
	mu   sync.Mutex
	open map[int64]int
}

func (c *streamCount) enter(user int64) bool { return c.enterUpTo(user, maxStreams) }

func (c *streamCount) enterUpTo(user int64, most int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open[user] >= most {
		return false
	}
	if c.open == nil {
		c.open = map[int64]int{}
	}
	c.open[user]++
	return true
}

func (c *streamCount) leave(user int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open[user]--; c.open[user] <= 0 {
		delete(c.open, user)
	}
}
