package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/render"
)

// The error overview, see ADR 038. A log holds what visitors and the site write, so it is read in the sandbox of the log check, and only
// masked messages leave that.

const (
	errorsJournalBytes = 64 << 20
	errorsFileBytes    = 64 << 20
	errorsShown        = 200
	errorsKnown        = 1000 // different ones in one look
	errorAliases       = 5000 // of raw messages, which saves masking equal ones again
	messagesPerPlace   = 10   // one line of code with more has the words of visitors in its messages
	messagesNowhere    = 20   // without a place, where visitors have it easy
	manyMessages       = "(many different messages)"
	openErrors         = 256 // processes whose last line may go on
)

func init() { Helpers["site-errors"] = siteLogHelper(collectErrors) }

func (a *Agent) SiteErrors(ctx context.Context, in ops.SiteErrorsIn) (out ops.SiteErrorsOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	now := time.Now().Unix()
	if quiet, err := nothingLogged(ctx, in); err != nil || quiet {
		return ops.SiteErrorsOut{Errors: []ops.SiteError{}, Until: now}, err
	}
	err = a.askSiteLogs(ctx, "site-errors", in.Name, in, &out)
	if err == nil && (len(out.Errors) > errorsShown || out.Until < in.Since || out.Until > time.Now().Unix()+1) {
		return ops.SiteErrorsOut{}, errors.New("read the errors: the answer doesn't fit the question")
	}
	return out, err
}

func errorUnits(site string) []string { return append(logUnits(site), "bulwarkcp-cron-"+site+"-*") }

// nothingLogged saves the process of its own for sites that nobody visits.
func nothingLogged(ctx context.Context, in ops.SiteErrorsIn) (bool, error) {
	for _, name := range []string{"error.log", "error.log.1"} {
		if st, err := os.Lstat(render.SitesDir + in.Name + "/logs/" + name); err == nil && st.Size() > 0 && st.ModTime().Unix() >= in.Since {
			return false, nil
		}
	}
	text, err := journal(ctx, ops.SiteLogsIn{Lines: 1, Since: in.Since}, errorUnits(in.Name)...)
	return text == "", err
}

func collectErrors(ctx context.Context, in ops.SiteErrorsIn) (out ops.SiteErrorsOut, err error) {
	now := time.Now().Unix()
	table := newErrorTable(in.Name)
	table.since, table.until = in.Since, now
	cut, err := journalErrors(ctx, table, errorUnits(in.Name))
	if err != nil {
		return out, err
	}
	if cut { // the next look goes on there, so nothing after it may count now
		table.until = min(now, table.last+1)
	}
	dir, err := openSiteLogs(in.Name)
	if err != nil {
		return out, err
	}
	defer dir.Close()
	deadline, _ := ctx.Deadline()
	budget := &logcount.Budget{Bytes: errorsFileBytes, Until: deadline.Add(-2 * time.Second)}
	when := errorLogTime(clock.Zone())
	if err := readLogs(dir, "error.log", time.Unix(in.Since, 0), budget, func(line []byte) { table.nginxLine(line, when) }); err != nil {
		return out, err
	}
	found, more := table.result()
	return ops.SiteErrorsOut{Errors: found, Until: table.until, Cut: cut || budget.Spent || more}, nil
}

// journalErrors reads the oldest entries first, because a stack trace follows its error.
func journalErrors(ctx context.Context, table *errorTable, units []string) (cut bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, siteLogTime-10*time.Second)
	defer cancel()
	args := []string{
		"--no-pager", "--quiet", "--all", "--output=json", "--output-fields=MESSAGE,_PID",
		"--since=@" + strconv.FormatInt(table.since, 10), "--until=@" + strconv.FormatInt(table.until, 10),
	}
	for _, unit := range units {
		args = append(args, "--unit="+unit)
	}
	budget := &logcount.Budget{Bytes: errorsJournalBytes, Until: time.Now().Add(siteLogTime - 15*time.Second)}
	err = pipe(func(w io.Writer) error {
		text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Journalctl, Args: args, Stdout: w, OKExit: map[int]bool{1: true}})
		if err == nil && strings.TrimSpace(text) != "" && !strings.HasPrefix(text, "Failed to add filter for units:") {
			err = errors.New("journalctl reported a problem")
		}
		return err
	}, func(r io.Reader) error {
		err := budget.Lines(r, table.journalLine)
		if budget.Spent {
			cancel()
		}
		return err
	})
	table.closeAll()
	if budget.Spent {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the system log: %w", err)
	}
	return false, nil
}

// errorTable counts equal errors together. Its size has limits whatever the logs hold.
type errorTable struct {
	site               string
	since, until, last int64
	errors             map[ops.SiteError]*ops.SiteError // by what makes them equal
	aliases            map[string]*ops.SiteError
	places             map[string]int          // messages by place and level
	open               map[string]*loggedError // by process
	more               bool
}

func newErrorTable(site string) *errorTable {
	return &errorTable{
		site: site, errors: map[ops.SiteError]*ops.SiteError{}, aliases: map[string]*ops.SiteError{}, places: map[string]int{}, open: map[string]*loggedError{},
	}
}

// journalLine leaves out what systemd says about the unit.
func (t *errorTable) journalLine(line []byte) {
	var e journalEntry
	if json.Unmarshal(line, &e) != nil || journalField(e.PID) == "1" {
		return
	}
	at, err := strconv.ParseInt(e.Time, 10, 64)
	if err != nil {
		return
	}
	t.last = at / 1e6
	if t.last < t.since || t.last >= t.until {
		return
	}
	for text := range strings.SplitSeq(journalField(e.Message), "\n") {
		t.text(journalField(e.PID), t.last, text)
	}
}

// text takes one line of a process. What belongs to the error before it only tells more about that one.
func (t *errorTable) text(process string, at int64, line string) {
	line = strings.TrimRight(colors.ReplaceAllString(cutText(line, siteLogLine), ""), " \t\r")
	if line == "" {
		return
	}
	before := t.open[process]
	if before != nil && before.goesOn(line) {
		return
	}
	if before != nil {
		t.close(process)
	}
	if e := recognize(line); e != nil {
		if len(t.open) >= openErrors {
			t.closeAll()
		}
		e.at = at
		t.open[process] = e
	}
}

func (t *errorTable) close(process string) {
	t.add(t.open[process])
	delete(t.open, process)
}

func (t *errorTable) closeAll() {
	for process := range t.open {
		t.close(process)
	}
}

func (t *errorTable) nginxLine(line []byte, when func([]byte) (int64, bool)) {
	at, ok := when(line)
	if !ok || at < t.since || at >= t.until {
		return
	}
	if e := recognizeNginx(string(line[len(errorLogLayout):min(len(line), siteLogLine)])); e != nil {
		e.at = at
		t.add(e)
	}
}

func (t *errorTable) add(e *loggedError) {
	text := e.text()
	if text == "" {
		return
	}
	place := foldPlace(e.file, e.line, t.site)
	alias := strings.Join([]string{e.kind, e.level, place, string(foldIDs(nil, []byte(maskQuotes(text)), "N", "N"))}, "\x00")
	known := t.aliases[alias]
	if known == nil {
		if known = t.entry(ops.SiteError{Kind: e.kind, Level: e.level, Message: maskMessage(text, t.site), Place: place}); known == nil {
			t.more = true
			return
		}
		if len(t.aliases) >= errorAliases {
			clear(t.aliases)
		}
		t.aliases[alias] = known
	}
	if known.Count == 0 || e.at < known.First {
		known.First = e.at
	}
	known.Count++
	known.Last = max(known.Last, e.at)
}

// entry returns nil when there are too many different errors.
func (t *errorTable) entry(key ops.SiteError) *ops.SiteError {
	if known := t.errors[key]; known != nil {
		return known
	}
	limit := messagesPerPlace
	if key.Place == "" {
		limit = messagesNowhere
	}
	place := key.Place + "\x00" + key.Level
	if t.places[place] >= limit {
		key.Message = manyMessages
		if known := t.errors[key]; known != nil {
			return known
		}
	}
	if len(t.errors) >= errorsKnown {
		return nil
	}
	t.places[place]++
	known := new(key)
	t.errors[key] = known
	return known
}

var levelRank = map[string]int{"fatal": 0, "error": 1, "warning": 2}

// errorRank: what a flood of requests can cause goes last, so that it is cut first.
func errorRank(e ops.SiteError) int {
	if e.Level == "fatal" || e.Place != "" {
		return 0
	}
	return 1
}

func (t *errorTable) result() (out []ops.SiteError, more bool) {
	out = []ops.SiteError{}
	for _, e := range t.errors {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b ops.SiteError) int {
		return cmp.Or(errorRank(a)-errorRank(b), levelRank[a.Level]-levelRank[b.Level], cmp.Compare(b.Count, a.Count), cmp.Compare(a.Message, b.Message), cmp.Compare(a.Place, b.Place))
	})
	if len(out) > errorsShown {
		return out[:errorsShown], true
	}
	return out, t.more
}
