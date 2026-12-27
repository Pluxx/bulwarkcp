package server

import (
	"bytes"
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"time"

	"bulwarkcp/internal/agent/logcount"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/redact"
)

const (
	slowPagesBytes = 1 << 30
	slowPagesShown = 50
	slowPagesKnown = 5000 // paths at the same time; visitors can invent any number
	slowPathLength = 200

	// The log doesn't say what kind of answer it was, so long ones are judged by their name and their time.
	streamSeconds  = 20
	noPageSeconds  = 600
	downloadsBegin = 10 << 20 // bytes; they take as long as the visitor's line is slow
)

var streamNames = []string{"/events", "/stream", "/sse", "/eventsource", "/subscribe", "/mercure", "/socket.io/", "/sockjs", "hmr"}

func init() { Helpers["site-slow-pages"] = siteLogHelper(slowPages) }

func (a *Agent) SiteSlowPages(ctx context.Context, in ops.SiteSlowPagesIn) (out ops.SiteSlowPagesOut, err error) {
	err = a.askSiteLogs(ctx, "site-slow-pages", in.Name, in, &out)
	return out, err
}

func slowPages(ctx context.Context, in ops.SiteSlowPagesIn) (out ops.SiteSlowPagesOut, err error) {
	dir, err := openSiteLogs(in.Name)
	if err != nil {
		return out, err
	}
	defer dir.Close()
	deadline, _ := ctx.Deadline()
	budget := &logcount.Budget{Bytes: slowPagesBytes, Until: deadline.Add(-time.Second)}
	table := pageTable{since: in.Since, pages: map[string]*pageTime{}}
	if err := readLogs(dir, "access.log", time.Unix(in.Since, 0), budget, table.line); err != nil {
		return out, err
	}
	return ops.SiteSlowPagesOut{Pages: table.slowest(), Cut: budget.Spent}, nil
}

type pageTime struct{ count, total, most int64 } // milliseconds

type pageTable struct {
	since int64
	pages map[string]*pageTime
	path  []byte
}

func (t *pageTable) line(line []byte) {
	l, ok := parseAccessLine(line)
	if !ok || l.at < t.since {
		return
	}
	_, target, _ := bytes.Cut(l.request, []byte(" "))
	target = cutBytes(cutBytes(target, " HTTP/"), "?")
	seconds, err := strconv.ParseFloat(string(l.seconds), 64)
	if err != nil || !(seconds >= 0 && seconds < 1e6) || len(target) == 0 || target[0] != '/' || !isPage(l, target, seconds) {
		return
	}
	t.path = foldIDs(t.path[:0], target[:min(len(target), slowPathLength)], "{id}", "{id}")
	page := t.pages[string(t.path)]
	if page == nil {
		if len(t.pages) >= slowPagesKnown {
			t.forget()
		}
		page = &pageTime{}
		t.pages[string(t.path)] = page
	}
	ms := int64(seconds * 1000)
	page.count++
	page.total += ms
	page.most = max(page.most, ms)
}

func isPage(l accessLine, target []byte, seconds float64) bool {
	if string(l.status) == "101" || seconds >= noPageSeconds { // a WebSocket, or something else that stays open
		return false
	}
	if size, err := strconv.ParseInt(string(l.bytes), 10, 64); err == nil && size >= downloadsBegin {
		return false
	}
	return seconds < streamSeconds || !slices.ContainsFunc(streamNames, func(name string) bool { return bytes.Contains(bytes.ToLower(target), []byte(name)) })
}

// forget drops the half that took the least time. What really takes long comes back or was never dropped.
func (t *pageTable) forget() {
	paths := t.byTime()
	for _, path := range paths[len(paths)/2:] {
		delete(t.pages, path)
	}
}

func (t *pageTable) byTime() []string {
	return slices.SortedFunc(maps.Keys(t.pages), func(a, b string) int {
		return cmp.Or(cmp.Compare(t.pages[b].total, t.pages[a].total), cmp.Compare(a, b))
	})
}

func (t *pageTable) slowest() []ops.SlowPage {
	paths := t.byTime()
	paths = paths[:min(len(paths), slowPagesShown)]
	out := make([]ops.SlowPage, 0, len(paths))
	for i, path := range redactEach(paths) {
		page := t.pages[paths[i]]
		out = append(out, ops.SlowPage{Path: path, Count: page.count, AvgMs: page.total / page.count, MaxMs: page.most})
	}
	return out
}

func redactEach(texts []string) []string {
	out := make([]string, len(texts))
	for i, text := range texts {
		out[i] = redact.Text(text)
	}
	return out
}
