package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func searchLog(text, log string, count, chunk int) []string {
	s := &logSearch{text: strings.ToLower(text), count: count, lines: map[string][]string{}}
	for part := range slices.Chunk([]byte(log), chunk) {
		_, _ = s.Write(part)
	}
	return s.result()
}

func TestSearchLogs(t *testing.T) {
	line := func(container string, second int, text string) string {
		return fmt.Sprintf("%s  | 2026-12-26T10:00:%02d.000000000Z %s\n", container, second, text)
	}
	log := line("web-1", 1, "Steve joined") + line("web-1", 3, "nothing") + line("web-1", 5, "ST\x1b[31mEVE left\x07") + line("web-1", 7, strings.Repeat("x", 200_000)+"steve") +
		line("steve-1", 2, "ready") + line("steve-1", 4, "hello steve") + strings.TrimSuffix(line("steve-1", 6, "steve again"), "\n")
	want := []string{
		"web-1  | 2026-12-26T10:00:01.000000000Z Steve joined", "steve-1  | 2026-12-26T10:00:04.000000000Z hello steve",
		"web-1  | 2026-12-26T10:00:05.000000000Z STEVE left", "steve-1  | 2026-12-26T10:00:06.000000000Z steve again",
	}
	for _, chunk := range []int{1, 7, 1 << 20} {
		if got := searchLog("Steve", log, 10, chunk); !slices.Equal(got, want) {
			t.Errorf("in parts of %d: %q", chunk, got)
		}
	}
	if got := searchLog("steve", log, 2, 100); !slices.Equal(got, want[2:]) {
		t.Errorf("the last two: %q", got)
	}
	if got := searchLog("web-1", log, 10, 100); got == nil || len(got) != 0 {
		t.Errorf("the name of the container counts: %q", got)
	}
}

func TestSearchHasALimitForAllContainers(t *testing.T) {
	s := &logSearch{text: "a", count: 2000, lines: map[string][]string{}}
	long := strings.Repeat("a", 4000)
	for i := range 20_000 {
		fmt.Fprintf(s, "web-%d  | 2026-12-26T10:00:00.%09dZ %s\n", i%40, i, long)
	}
	size := 0
	for _, lines := range s.lines {
		for _, line := range lines {
			size += len(line)
		}
	}
	if size > maxFound || size != s.size {
		t.Errorf("%d bytes in memory, %d counted", size, s.size)
	}
	if got := s.result(); len(got) < 100 || !strings.Contains(got[len(got)-1], "000019999Z") {
		t.Errorf("%d lines", len(got))
	}
}

func TestSearchKeepsLittle(t *testing.T) {
	s := &logSearch{text: "a", count: 3, lines: map[string][]string{}}
	for i := range 1000 {
		fmt.Fprintf(s, "web-1  | 2026-12-26T10:00:00.%09dZ a\n", i)
		if len(s.lines["web-1  "]) >= 6 {
			t.Fatal("too many lines in memory")
		}
	}
	if got := s.result(); len(got) != 3 || !strings.Contains(got[2], "000000999Z") {
		t.Errorf("%q", got)
	}
}
