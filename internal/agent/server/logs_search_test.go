package server

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

var logDay = time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)

func accessAt(minutes int, request string, status int, seconds string) string {
	return fmt.Sprintf(`203.0.113.7 - - [%s] "%s" %d 12 "-" "Agent x" shop.test %s`+"\n", logDay.Add(time.Duration(minutes)*time.Minute).Format("2006-01-02T15:04:05-07:00"), request, status, seconds)
}

func search(t *testing.T, dir string, in ops.SiteLogsIn, limit int64) ([]string, bool) {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	answer := &newestLines{count: in.Lines, left: siteLogBytes / 4}
	if err := searchFiles(t.Context(), root, in, answer, limit); err != nil {
		t.Fatal(err)
	}
	return answer.result(), answer.cut
}

func TestSearchThroughRotatedLogs(t *testing.T) {
	_, dir := logFolder(t)
	now := logDay.Add(2 * time.Hour)
	put(t, dir+"/access.log.2.gz", []byte(accessAt(0, "GET /old HTTP/1.1", 500, "0.1")+accessAt(1, "GET /b HTTP/1.1", 200, "0.1")+accessAt(2, "GET /c HTTP/1.1", 502, "0.1")), now)
	put(t, dir+"/access.log.1", []byte(accessAt(10, "GET /D HTTP/1.1", 404, "0.1")+strings.Replace(accessAt(10, "GET /long HTTP/1.1", 200, "0.1"), "Agent", strings.Repeat("x", 200000), 1)+accessAt(11, "GET /e HTTP/1.1", 500, "0.1")), now)
	put(t, dir+"/access.log", []byte(accessAt(20, "GET /f?a=500 HTTP/1.1", 200, "0.1")+strings.TrimSuffix(accessAt(21, "GET /g HTTP/1.1", 503, "0.1"), "\n")), now)
	paths := func(lines []string) (out []string) {
		for _, l := range lines {
			out = append(out, strings.Fields(l)[5])
		}
		return out
	}
	since, until := logDay.Unix(), now.Unix()
	at := func(minutes int) int64 { return logDay.Add(time.Duration(minutes) * time.Minute).Unix() }
	for name, test := range map[string]struct {
		in   ops.SiteLogsIn
		want []string
	}{
		"status":       {ops.SiteLogsIn{Lines: 10, Status: "5xx"}, []string{"/old", "/c", "/e", "/g"}},
		"last ones":    {ops.SiteLogsIn{Lines: 3, Status: "5xx"}, []string{"/c", "/e", "/g"}},
		"any case":     {ops.SiteLogsIn{Lines: 10, Search: "get /d"}, []string{"/D"}},
		"both":         {ops.SiteLogsIn{Lines: 10, Search: "/e", Status: "4xx"}, nil},
		"times":        {ops.SiteLogsIn{Lines: 10, Since: at(1), Until: at(10)}, []string{"/b", "/c", "/D", "/long"}},
		"to":           {ops.SiteLogsIn{Lines: 1, Until: at(1)}, []string{"/b"}},
		"from":         {ops.SiteLogsIn{Lines: 10, Since: at(11), Until: until}, []string{"/e", "/f?a=500", "/g"}},
		"long address": {ops.SiteLogsIn{Lines: 1, Search: "2001:DB8:0:0::1"}, nil},
	} {
		test.in.Log = "access"
		test.in.Since = max(test.in.Since, since)
		got, cut := search(t, dir, test.in, searchedBytes)
		if !slices.Equal(paths(got), test.want) || cut {
			t.Errorf("%s: %q, cut %v", name, paths(got), cut)
		}
	}
	if got, cut := search(t, dir, ops.SiteLogsIn{Log: "access", Lines: 10, Status: "5xx"}, 100); !cut || len(got) > 1 {
		t.Errorf("without room: %d lines, cut %v", len(got), cut)
	}
}

func TestSearchFindsAddressesAsNginxWritesThem(t *testing.T) {
	_, dir := logFolder(t)
	put(t, dir+"/error.log", []byte("2026/12/25 14:00:00 [error] 1#1: *1 x, client: 2001:db8::1, server: x\nwithout a time\n2026/12/25 14:05:00 [error] 1#1: *2 ÜBER, client: 2001:db8::2\n"), logDay)
	for text, want := range map[string]int{"2001:0DB8:0:0:0:0:0:1": 1, "2001:db8::2": 1, "2001:db8": 2, "über": 1, "without A": 1, "nothing": 0} {
		if got, _ := search(t, dir, ops.SiteLogsIn{Log: "error", Lines: 10, Search: text}, searchedBytes); len(got) != want {
			t.Errorf("%s: %q", text, got)
		}
	}
}

func TestSearchAnswerHasALimit(t *testing.T) {
	var log strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&log, "%d %s\n", i, strings.Repeat("a", 5000))
	}
	for _, name := range []string{"/error.log", "/error.log.2.gz"} {
		_, dir := logFolder(t)
		put(t, dir+name, []byte(log.String()), logDay)
		if name != "/error.log" {
			put(t, dir+"/error.log.1", nil, logDay)
		}
		got, cut := search(t, dir, ops.SiteLogsIn{Log: "error", Lines: 2000, Search: "aaa"}, searchedBytes)
		size := 0
		for _, l := range got {
			size += len(l)
		}
		if !cut || size > siteLogBytes/4 || len(got) < 10 || !strings.HasPrefix(got[len(got)-1], "999 ") {
			t.Errorf("%s: %d lines of %d bytes, cut %v", name, len(got), size, cut)
		}
	}
}

func TestSearchRefusesAStatusElsewhere(t *testing.T) {
	if _, err := new(Agent).searchSiteLogs(context.Background(), ops.SiteLogsIn{Name: "shop", Log: "app", Status: "5xx"}); err == nil {
		t.Error("accepted")
	}
}

func TestJournalEntriesStayWhole(t *testing.T) {
	answer := &newestLines{count: 4, left: 1000}
	j := &journalSearch{want: &lineFilter{search: []byte("boom")}, answer: answer}
	for _, line := range []string{ // newest first
		"2026-12-25T14:00:03+0100 host boom[1]: fine", "2026-12-25T14:00:02+0100 host php[1]: Error", "                 at BOOM", "2026-12-25T14:00:01+0100 host php[1]: boom",
	} {
		j.line([]byte(line))
	}
	j.flush()
	if got := answer.result(); len(got) != 3 || !strings.HasSuffix(got[0], ": boom") || !strings.HasSuffix(got[1], ": Error") || !strings.HasSuffix(got[2], "at BOOM") {
		t.Errorf("%q", got)
	}
}

func TestSlowPages(t *testing.T) {
	table := pageTable{since: logDay.Unix(), pages: map[string]*pageTime{}}
	for _, line := range []string{
		accessAt(-1, "GET /before HTTP/1.1", 200, "9.0"), accessAt(1, "GET /order/17?token=x HTTP/1.1", 200, "2.0"), accessAt(1, "GET /order/18 HTTP/1.1", 500, "4.0"),
		accessAt(1, "GET /ws HTTP/1.1", 101, "50.0"), accessAt(1, "GET /api/events HTTP/1.1", 200, "50.0"), accessAt(1, "GET /events HTTP/1.1", 200, "1.5"),
		accessAt(1, "GET /open HTTP/1.1", 200, "3600.1"), strings.Replace(accessAt(1, "GET /big.zip HTTP/1.1", 200, "90.0"), " 12 ", " 90000000 ", 1),
		accessAt(1, "GET /reset/3f2504e04f8911d39a0c0305e82c3301/a@b.test HTTP/1.1", 200, "0.5"), accessAt(1, "GET /x HTTP/1.1", 200, "NaN"), accessAt(1, "\\x16\\x03", 400, "0.0"), "x\n",
	} {
		table.line([]byte(strings.TrimSuffix(line, "\n")))
	}
	got := table.slowest()
	want := []ops.SlowPage{{Path: "/order/{id}", Count: 2, AvgMs: 3000, MaxMs: 4000}, {Path: "/events", Count: 1, AvgMs: 1500, MaxMs: 1500}, {Path: "/reset/{id}/[email-1]", Count: 1, AvgMs: 500, MaxMs: 500}}
	if !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestSlowPagesOfAnAttacker(t *testing.T) {
	table := pageTable{pages: map[string]*pageTime{}}
	for i := range 4 * slowPagesKnown {
		table.line([]byte(strings.TrimSuffix(accessAt(1, "GET /"+word(i)+" HTTP/1.1", 404, "0.001"), "\n")))
		if i%100 == 0 {
			table.line([]byte(strings.TrimSuffix(accessAt(1, "GET /slow HTTP/1.1", 200, "1.000"), "\n")))
		}
	}
	got := table.slowest()
	if len(table.pages) > slowPagesKnown || len(got) != slowPagesShown || got[0].Path != "/slow" || got[0].Count != 4*slowPagesKnown/100 {
		t.Errorf("%d kept, %d shown, first %+v", len(table.pages), len(got), got[0])
	}
}
