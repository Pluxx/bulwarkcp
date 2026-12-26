package hostprobe

import (
	"os"
	"strconv"
	"strings"
)

// Load is a reading of the counters of all processors.
type Load struct{ busy, steal, total float64 }

func ReadLoad() Load {
	raw, _ := os.ReadFile("/proc/stat")
	return parseLoad(string(raw))
}

func parseLoad(stat string) (l Load) {
	line, _, _ := strings.Cut(stat, "\n")
	for i, field := range strings.Fields(strings.TrimPrefix(line, "cpu ")) {
		value, _ := strconv.ParseFloat(field, 64)
		switch i {
		case 0, 1, 2, 5, 6: // user, nice, system, irq, softirq
			l.busy += value
		case 7:
			l.steal = value
		case 8, 9: // guests are in user and nice already
			continue
		}
		l.total += value
	}
	return l
}

// Since returns the percentages of the time from the earlier reading on: what this server did and what its host took away.
func (l Load) Since(before Load) (busy, steal float64) {
	if total := l.total - before.total; total > 0 {
		return max(0, l.busy-before.busy) / total * 100, max(0, l.steal-before.steal) / total * 100
	}
	return 0, 0
}
