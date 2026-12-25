package jobs

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/traffic"
)

func TestPathsThatBecomePopularLater(t *testing.T) {
	d := newDeps(t)
	site := newSite(t, &Run{Deps: d}, "shop")
	day := time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC)
	visit := func(at time.Time, paths ...string) {
		t.Helper()
		var log []byte
		for _, path := range paths {
			log = fmt.Appendf(log, "203.0.113.9 - - [%s] \"GET %s HTTP/1.1\" 200 10 \"-\" \"B\" shop.test 0.1\n", at.Format(time.RFC3339), path)
		}
		if err := saveTraffic(t.Context(), d, site.ID, new(traffic.Counter).Add(log, at), traffic.Cursor{}); err != nil {
			t.Fatal(err)
		}
	}
	stored := func() (n int) {
		t.Helper()
		if err := d.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM site_top_paths WHERE day = ?", day.Unix()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	var old []string
	for i := range 300 {
		old = append(old, fmt.Sprintf("/old/%d", i))
	}
	visit(day.Add(time.Hour), slices.Concat(old, old)...)
	for range 4 { // in several batches, each with fewer than the others have for the day
		visit(day.Add(2*time.Hour), "/new")
	}
	top, err := d.Store.SiteTopPaths(t.Context(), db.SiteTopPathsParams{SiteID: site.ID})
	if err != nil || top[0].Path != "/new" || top[0].Requests != 4 || stored() != 301 {
		t.Fatalf("%+v %d %v", top[0], stored(), err)
	}
	visit(day.Add(25*time.Hour), "/next")
	if stored() != pathsKept {
		t.Fatalf("%d paths left of a day that is over", stored())
	}
}
