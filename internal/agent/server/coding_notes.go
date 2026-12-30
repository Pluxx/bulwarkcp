package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/lazyre"
)

// What the tools in a workspace leave in its home folder. The workspace can write anything there, so these files are read through an
// os.Root, up to a limit, and only numbers come out of them.

const (
	notesFolder   = ".consoles"
	codexSessions = ".codex/sessions"
	maxNote       = 256 << 10
	codexDays     = 7 // a conversation goes on in the file of the day it began
	codexMonths   = 12
	maxNames      = 200 // of a folder
	maxAhead      = 366 * 24 * time.Hour
)

// readNotes adds to a console when it began, when it last called for a person, and the use of the subscriptions of its workspace.
func readNotes(home string, c *ops.CodingConsole, now time.Time) {
	c.Usage = []ops.CodingUsage{}
	root, err := os.OpenRoot(home)
	if err != nil {
		return
	}
	defer root.Close()
	name := fmt.Sprintf("%s/%d", notesFolder, c.ID)
	c.StartedAt = changedAt(root, name, now) // the socket of tmux
	c.WaitingAt = changedAt(root, name+".waiting", now)
	c.Asks = len(readEnd(root, name+".waiting")) > 0 // see claude.json
	c.ActiveAt = changedAt(root, name+".active", now)
	line := readEnd(root, name+".usage")
	c.Usage = append(append(c.Usage, claudeUsage(line, now)...), antigravityUsage(line, now)...)
	c.Usage = append(c.Usage, codexUsage(readEnd(root, newestSession(root)), now)...)
}

func changedAt(root *os.Root, name string, now time.Time) int64 {
	st, err := root.Lstat(name)
	if err != nil {
		return 0
	}
	return max(0, min(st.ModTime().Unix(), now.Unix()))
}

// readEnd returns the last part of a plain file, or nothing.
func readEnd(root *os.Root, name string) []byte {
	if name == "" {
		return nil
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe must not hold up the agent
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	data, err := io.ReadAll(io.NewSectionReader(f, max(0, st.Size()-maxNote), maxNote))
	if err != nil {
		return nil
	}
	return data
}

func usageOf(tool string, minutes int, percent float64, resets int64, now time.Time) []ops.CodingUsage {
	if resets <= now.Unix() || resets > now.Add(maxAhead).Unix() || minutes < 0 || minutes > 60*24*366 || math.IsNaN(percent) || percent < 0 { // over, or nonsense
		return nil
	}
	return []ops.CodingUsage{{Tool: tool, Minutes: minutes, Percent: int(min(percent, 100)), ResetsAt: resets}}
}

// claudeUsage reads what Claude Code hands to its status line, see packaging/coding/console.
func claudeUsage(data []byte, now time.Time) []ops.CodingUsage {
	type window struct {
		Percent float64 `json:"used_percentage"`
		Resets  int64   `json:"resets_at"`
	}
	var note struct {
		Limits struct {
			Hours window `json:"five_hour"`
			Week  window `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(data, &note) != nil {
		return nil
	}
	l := note.Limits
	return append(usageOf("claude-code", 5*60, l.Hours.Percent, l.Hours.Resets, now), usageOf("claude-code", 7*24*60, l.Week.Percent, l.Week.Resets, now)...)
}

const maxQuotas = 6

// antigravityUsage reads what Antigravity hands to its status line: what is left of each quota.
func antigravityUsage(data []byte, now time.Time) (usage []ops.CodingUsage) {
	var note struct {
		Quota map[string]struct {
			Left     *float64  `json:"remaining_fraction"`
			Resets   time.Time `json:"reset_time"`
			Disabled bool      `json:"disabled"`
		} `json:"quota"`
	}
	if json.Unmarshal(data, &note) != nil {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(note.Quota)) {
		q := note.Quota[name]
		if q.Disabled || q.Left == nil || !quotaName.MatchString(name) || len(usage) == maxQuotas {
			continue
		}
		for _, u := range usageOf("antigravity", 0, (1-*q.Left)*100, q.Resets.Unix(), now) {
			u.Name = name
			usage = append(usage, u)
		}
	}
	return usage
}

var quotaName = lazyre.New(`\A[A-Za-z0-9][A-Za-z0-9 ._-]{0,39}\z`)

// someNames returns the names in a folder in descending order. It looks at a few only: this runs in the agent itself, and a workspace can
// fill a folder with millions.
func someNames(root *os.Root, name string) []fs.DirEntry {
	d, err := root.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer d.Close()
	entries, _ := d.ReadDir(maxNames) // what it could read is enough
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(b.Name(), a.Name()) })
	return entries
}

// lastDays are the newest folders below sessions/year/month.
func lastDays(root *os.Root) (days []string) {
	seen := 0
	for _, year := range someNames(root, codexSessions) {
		for _, month := range someNames(root, codexSessions+"/"+year.Name()) {
			if seen++; seen > codexMonths {
				return days
			}
			parent := codexSessions + "/" + year.Name() + "/" + month.Name()
			for _, day := range someNames(root, parent) {
				if len(days) == codexDays {
					return days
				}
				days = append(days, parent+"/"+day.Name())
			}
		}
	}
	return days
}

// newestSession is the conversation that Codex wrote to last.
func newestSession(root *os.Root) (newest string) {
	var last time.Time
	for _, day := range lastDays(root) {
		for _, e := range someNames(root, day) {
			if st, err := e.Info(); err == nil && st.Mode().IsRegular() && st.ModTime().After(last) {
				newest, last = day+"/"+e.Name(), st.ModTime()
			}
		}
	}
	return newest
}

// codexUsage finds the last limits in a conversation. Each line is one event.
func codexUsage(data []byte, now time.Time) []ops.CodingUsage {
	type window struct {
		Percent float64 `json:"used_percent"`
		Minutes int     `json:"window_minutes"`
		Resets  int64   `json:"resets_at"`
	}
	for _, line := range slices.Backward(bytes.Split(data, []byte("\n"))) {
		if !bytes.Contains(line, []byte(`"rate_limits"`)) {
			continue
		}
		var event struct {
			Payload struct {
				Limits *struct {
					Primary, Secondary window
				} `json:"rate_limits"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &event) != nil || event.Payload.Limits == nil {
			continue
		}
		a, b := event.Payload.Limits.Primary, event.Payload.Limits.Secondary
		return append(usageOf("codex", a.Minutes, a.Percent, a.Resets, now), usageOf("codex", b.Minutes, b.Percent, b.Resets, now)...)
	}
	return nil
}
