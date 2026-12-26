package jobs

import (
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/store/db"
)

func TestNewBrowserAlert(t *testing.T) {
	d := newDeps(t)
	anna, start := db.User{ID: 7, Email: "Anna", Name: "<b>", Role: "owner"}, time.Now()
	tell := func(after time.Duration, browser, source string) string {
		t.Helper()
		if err := TellNewBrowser(t.Context(), d, anna, BrowserSignIn{At: start.Add(after).Unix(), Browser: browser, Place: "from " + source, Source: source}); err != nil {
			t.Fatal(err)
		}
		a, err := d.Store.OpenAlert(t.Context(), NewBrowserKey(anna.ID))
		if err != nil {
			t.Fatal(err)
		}
		return a.Detail
	}
	first := tell(0, "Firefox on Linux", "203.0.113.5")
	if got := openTitles(t, d); got != "warning Anna signed in with a new browser" || !strings.Contains(first, "Firefox on Linux from 203.0.113.5 at 2") {
		t.Fatalf("%q %q", got, first)
	}
	if again := tell(30*time.Minute, "Firefox on Linux", "203.0.113.5"); again != first {
		t.Errorf("told twice within an hour: %q", again)
	}
	if both := tell(40*time.Minute, "Chrome on Windows", "198.51.100.1"); !strings.Contains(both, "Firefox") || !strings.Contains(both, "Chrome") {
		t.Errorf("the first one is hidden: %q", both)
	}
	for _, source := range []string{"a", "b", "c", "d", "e"} {
		tell(41*time.Minute, "Safari on macOS", source)
	}
	if full := tell(42*time.Minute, "Safari on macOS", "last"); strings.Contains(full, "last") || strings.Count(full, " at 2") != browserMost {
		t.Errorf("no limit: %q", full)
	}
	if later := tell(2*time.Hour, "Firefox on Linux", "203.0.113.5"); strings.Contains(later, "Chrome") || !strings.Contains(later, "Firefox") {
		t.Errorf("after an hour: %q", later)
	}

	if err := endBrowserAlerts(t.Context(), d, start.Add(browserAlert+time.Hour)); err != nil || openTitles(t, d) == "" {
		t.Fatalf("closed before the last sign-in is old enough: %v", err)
	}
	if err := endBrowserAlerts(t.Context(), d, start.Add(browserAlert+3*time.Hour)); err != nil || openTitles(t, d) != "" {
		t.Fatalf("stays open: %v %s", err, openTitles(t, d))
	}
	anna.Role = "viewer"
	tell(100*time.Hour, "Firefox on Linux", "203.0.113.5")
	if got := openTitles(t, d); !strings.HasPrefix(got, "info ") {
		t.Errorf("%q", got)
	}
}
