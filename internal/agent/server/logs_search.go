package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/render"
)

const (
	searchedBytes = 256 << 20 // of one log and its older files, unpacked
	searchTime    = 8 * time.Second
	searchPart    = 128 << 10
	searchLine    = 64 << 10 // what counts of a line
	keptLogs      = 100      // as in logrotate.tmpl
	slack         = 5        // seconds by which nginx may write lines in another order
)

// searchSiteLogs answers a question that needs more than the end of a log.
func (a *Agent) searchSiteLogs(ctx context.Context, in ops.SiteLogsIn) (out ops.SiteLogsOut, err error) {
	if in.Status != "" && in.Log != "access" {
		return out, proto.Errorf("invalid", "status: only the access log has one")
	}
	unlock, err := a.locks.lock(ctx, "search-logs:"+in.Name) // many at once would only take the processor from others
	if err != nil {
		return out, err
	}
	defer unlock()
	answer := &newestLines{count: in.Lines, left: siteLogBytes / 4}
	switch in.Log {
	case "access", "error":
		var dir *os.Root
		if dir, err = os.OpenRoot(render.SitesDir + in.Name + "/logs"); err != nil {
			return out, err
		}
		defer dir.Close()
		err = searchFiles(ctx, dir, in, answer, searchedBytes)
	case "app":
		err = searchJournal(ctx, in, answer, logUnits(in.Name)...)
	case "cron":
		err = searchJournal(ctx, in, answer, "bulwarkcp-cron-"+in.Name+"-*")
	}
	return ops.SiteLogsOut{Lines: answer.result(), Cut: answer.cut}, err
}

// newestLines collects from the end, within the limits of siteLogLines.
type newestLines struct {
	count, left int
	lines       []string // newest first
	cut         bool     // there may be more than what was looked at
}

func (n *newestLines) full() bool { return n.cut || len(n.lines) >= n.count }

func (n *newestLines) add(line []byte) {
	if n.full() {
		return
	}
	text := answerLine(line)
	if n.left -= len(text); n.left < 0 {
		n.cut = true
		return
	}
	n.lines = append(n.lines, text)
}

func (n *newestLines) result() []string {
	out := append([]string{}, n.lines...)
	slices.Reverse(out)
	return out
}

func answerLine(line []byte) string {
	if len(line) > siteLogLine {
		return strings.ToValidUTF8(string(line[:siteLogLine]), "?") + "…"
	}
	return strings.ToValidUTF8(string(line), "?")
}

// lineFilter says which lines of a file are wanted. Lines without a time belong to the one read before them.
type lineFilter struct {
	search       []byte // in lower case
	status       byte   // the first digit, or 0
	since, until int64  // until 0: no end
	when         func(line []byte) (int64, bool)
	at           int64 // of the last line, 0: unknown
	lower        []byte
}

func newLineFilter(in ops.SiteLogsIn) *lineFilter {
	f := &lineFilter{since: in.Since, until: in.Until, when: errorLogTime(clock.Zone())}
	if in.Log == "access" {
		f.when = accessLogTime
	}
	if in.Status != "" {
		f.status = in.Status[0]
	}
	search := in.Search
	if address, err := netip.ParseAddr(strings.TrimSpace(search)); err == nil { // as nginx writes it: 2001:db8::1
		search = address.String()
	}
	f.search = bytes.ToLower([]byte(search))
	return f
}

func (f *lineFilter) wants(line []byte) bool {
	if at, ok := f.when(line); ok {
		f.at = at
	}
	if f.at != 0 && (f.at < f.since || f.until > 0 && f.at > f.until) {
		return false
	}
	if f.status != 0 {
		if l, ok := parseAccessLine(line); !ok || l.status[0] != f.status {
			return false
		}
	}
	return f.has(line)
}

func (f *lineFilter) older() bool { return f.at != 0 && f.at < f.since-slack }
func (f *lineFilter) newer() bool { return f.until > 0 && f.at > f.until+slack }

func (f *lineFilter) has(line []byte) bool {
	if len(f.search) == 0 {
		return true
	}
	if slices.ContainsFunc(f.search, func(c byte) bool { return c >= utf8.RuneSelf }) {
		return bytes.Contains(bytes.ToLower(line), f.search)
	}
	f.lower = append(f.lower[:0], line...) // without a new copy for each of a million lines
	for i, c := range f.lower {
		if c >= 'A' && c <= 'Z' {
			f.lower[i] = c + 'a' - 'A'
		}
	}
	return bytes.Contains(f.lower, f.search)
}

func accessLogTime(line []byte) (int64, bool) {
	l, ok := parseAccessLine(line)
	return l.at, ok
}

const errorLogLayout = "2006/01/02 15:04:05"

// errorLogTime: nginx writes the time of the server without its zone.
func errorLogTime(zone *time.Location) func([]byte) (int64, bool) {
	return func(line []byte) (int64, bool) {
		if len(line) <= len(errorLogLayout) || line[len(errorLogLayout)] != ' ' {
			return 0, false
		}
		at, err := time.ParseInLocation(errorLogLayout, string(line[:len(errorLogLayout)]), zone)
		return at.Unix(), err == nil
	}
}

// searchFiles goes back from the end of the log through the files that logrotate made of it.
func searchFiles(ctx context.Context, dir *os.Root, in ops.SiteLogsIn, answer *newestLines, limit int64) error {
	budget := &logcount.Budget{Bytes: limit, Until: time.Now().Add(searchTime)}
	last := int64(0) // rotated between two of the steps, a file would come again
	for i := range keptLogs + 1 {
		if answer.full() {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f, packed, err := openRotated(dir, in.Log+".log", i)
		if err != nil {
			return err
		}
		if f == nil && i == 0 { // a new log comes with the first line after the rotation
			continue
		}
		if f == nil {
			return nil
		}
		over := false
		if f.inode != last {
			over, err = searchFile(f, packed, newLineFilter(in), answer, budget)
		}
		last = f.inode
		f.Close()
		if err != nil {
			return fmt.Errorf("search %s: %w", f.Name(), err)
		}
		if budget.Spent {
			answer.cut = true
		}
		if over {
			return nil
		}
	}
	return nil
}

// openRotated returns nil when there is no such file. 0 is the log itself.
func openRotated(dir *os.Root, name string, i int) (f *logFile, packed bool, err error) {
	if i == 0 {
		f, err = openLog(dir, name)
		return f, false, err
	}
	name += "." + strconv.Itoa(i)
	if f, err = openLog(dir, name); f != nil || err != nil {
		return f, false, err
	}
	f, err = openLog(dir, name+".gz")
	return f, true, err
}

// searchFile reports whether older files have nothing for the question.
func searchFile(f *logFile, packed bool, want *lineFilter, answer *newestLines, budget *logcount.Budget) (over bool, err error) {
	st, err := f.Stat()
	if err != nil {
		return false, err
	}
	if st.ModTime().Unix() < want.since {
		return true, nil
	}
	if packed {
		return false, searchPacked(f, want, answer, budget)
	}
	first := make([]byte, searchLine)
	n, err := f.ReadAt(first, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	line, _, _ := bytes.Cut(first[:n], []byte("\n"))
	if at, ok := want.when(line); ok && want.until > 0 && at > want.until+slack { // all of it is newer
		return false, nil
	}
	err = linesFromEnd(f, f.size, budget, func(line []byte) bool {
		if want.wants(line) {
			answer.add(line)
		}
		over = want.older()
		return !over && !answer.full()
	})
	return over, err
}

// searchPacked can't start at the end, so it keeps the last lines that fit into the answer.
func searchPacked(f *logFile, want *lineFilter, answer *newestLines, budget *logcount.Budget) error {
	unpacked, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer unpacked.Close()
	var found [][]byte
	size, dropped := 0, false
	err = scanLines(unpacked, budget, func(line []byte) bool {
		if want.wants(line) {
			line = bytes.Clone(line[:min(len(line), siteLogLine+1)])
			found = append(found, line)
			size += len(line)
		}
		for len(found) > answer.count-len(answer.lines) || size > answer.left {
			dropped = dropped || size > answer.left
			size -= len(found[0])
			found = found[1:]
		}
		return !want.newer()
	})
	for _, line := range slices.Backward(found) {
		answer.add(line)
	}
	answer.cut = answer.cut || dropped
	return err
}

// linesFromEnd hands out lines from the last to the first until each says that it has enough. The slice is only valid during the call.
func linesFromEnd(f io.ReaderAt, size int64, budget *logcount.Budget, each func(line []byte) bool) error {
	part := make([]byte, searchPart)
	var rest []byte // the beginning of what was read, whose line starts further ahead
	for size > 0 {
		if budget.Bytes <= 0 || !time.Now().Before(budget.Until) {
			budget.Spent = true
			return nil
		}
		n := min(size, searchPart)
		size -= n
		budget.Bytes -= n
		if read, err := f.ReadAt(part[:n], size); int64(read) < n {
			return fmt.Errorf("read a log backwards: %w", err)
		}
		data := part[:n]
		for {
			at := bytes.LastIndexByte(data, '\n')
			if at < 0 {
				break
			}
			line := data[at+1:]
			if len(rest) > 0 {
				line = append(bytes.Clone(line), rest...)
				rest = rest[:0]
			}
			if len(line) > 0 && !each(line[:min(len(line), searchLine)]) {
				return nil
			}
			data = data[:at]
		}
		rest = append(bytes.Clone(data), rest...)
		rest = rest[:min(len(rest), searchLine)] // how a line begins says enough
	}
	if len(rest) > 0 {
		each(rest)
	}
	return nil
}

// searchJournal reads the newest entries first. An entry of several lines, such as a stack trace, stays whole.
func searchJournal(ctx context.Context, in ops.SiteLogsIn, answer *newestLines, units ...string) error {
	ctx, cancel := context.WithTimeout(ctx, searchTime+3*time.Second)
	defer cancel()
	args := []string{"--no-pager", "--quiet", "--reverse", "--output=short-iso", "--since=@" + strconv.FormatInt(in.Since, 10)}
	if in.Until > 0 {
		args = append(args, "--until=@"+strconv.FormatInt(in.Until+1, 10)) // with all of that second
	}
	if in.Search == "" {
		args = append(args, "--lines="+strconv.Itoa(in.Lines))
	}
	for _, u := range units {
		args = append(args, "--unit="+u)
	}
	budget := &logcount.Budget{Bytes: searchedBytes / 4, Until: time.Now().Add(searchTime)}
	entries := &journalSearch{want: &lineFilter{search: bytes.ToLower([]byte(in.Search))}, answer: answer}
	err := pipe(func(w io.Writer) error {
		text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Journalctl, Args: args, Stdout: w, OKExit: map[int]bool{1: true}})
		if err == nil && strings.TrimSpace(text) != "" && !strings.HasPrefix(text, "Failed to add filter for units:") {
			err = errors.New("journalctl reported a problem")
		}
		return err
	}, func(r io.Reader) error {
		stopped := false
		err := scanLines(r, budget, func(line []byte) bool {
			stopped = !entries.line(line)
			return !stopped
		})
		if stopped || budget.Spent {
			cancel()
		}
		return err
	})
	entries.flush()
	if budget.Spent || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		answer.cut = true
		return nil
	}
	if err != nil && !answer.full() {
		return fmt.Errorf("search the system log: %w", err)
	}
	return nil
}

type journalSearch struct {
	want   *lineFilter
	answer *newestLines
	entry  [][]byte
	size   int
}

// line reports whether more is wanted. journalctl indents what belongs to the line before.
func (j *journalSearch) line(line []byte) bool {
	if len(line) == 0 || line[0] != ' ' {
		j.flush()
	}
	if j.answer.full() {
		return false
	}
	if j.size += len(line); j.size <= searchLine {
		j.entry = append(j.entry, bytes.Clone(line))
	}
	return true
}

func (j *journalSearch) flush() {
	if slices.ContainsFunc(j.entry, j.matches) {
		for _, line := range slices.Backward(j.entry) {
			j.answer.add(line)
		}
	}
	j.entry, j.size = nil, 0
}

// matches leaves out the time, the host and the program, which every line has.
func (j *journalSearch) matches(line []byte) bool {
	if _, message, ok := bytes.Cut(line, []byte("]: ")); ok && line[0] != ' ' {
		line = message
	}
	return j.want.has(line)
}

// scanLines is Budget.Lines for a caller that may have enough before the end.
func scanLines(r io.Reader, budget *logcount.Budget, each func(line []byte) bool) error {
	enough, left := false, int64(0)
	err := budget.Lines(r, func(line []byte) {
		if !enough && !each(line) {
			enough, left = true, budget.Bytes
			budget.Bytes = 0
		}
	})
	if enough {
		budget.Bytes, budget.Spent = left, false
	}
	return err
}
