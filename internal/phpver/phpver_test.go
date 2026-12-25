package phpver

import (
	"slices"
	"testing"
	"time"
)

func TestSupported(t *testing.T) {
	for day, want := range map[string][]string{
		"2026-12-31T23:59:59Z": {"8.6", "8.5", "8.4", "8.3", "8.2"},
		"2027-01-01T00:00:00Z": {"8.6", "8.5", "8.4", "8.3"},
	} {
		now, err := time.Parse(time.RFC3339, day)
		if err != nil {
			t.Fatal(err)
		}
		if got := Supported(now); !slices.Equal(got, want) {
			t.Errorf("%s: %v", day, got)
		}
	}
}
