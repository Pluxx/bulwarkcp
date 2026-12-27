package jobs

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func TestSiteErrors(t *testing.T) {
	r, agent := newRun(t)
	shop := newSite(t, r, "shop")
	var found []ops.SiteError
	var since []int64
	agent.on("site.errors", func(in map[string]any) (any, error) {
		since = append(since, int64(in["since"].(float64)))
		return ops.SiteErrorsOut{Errors: append([]ops.SiteError{}, found...), Until: time.Now().Unix()}, nil
	})
	look := func() {
		t.Helper()
		if err := readSiteErrors(t.Context(), r, siteErrorsArgs{}); err != nil {
			t.Fatal(err)
		}
	}
	alert := func() string {
		a, err := r.Store.OpenAlert(t.Context(), siteErrorsKey(shop.ID))
		if err != nil {
			return ""
		}
		return a.Title
	}
	rows := func() []db.SiteError {
		t.Helper()
		rows, err := r.Store.ListSiteErrors(t.Context(), shop.ID)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	now := time.Now().Unix()
	one := func(message, level string) ops.SiteError {
		return ops.SiteError{Kind: "php", Level: level, Message: message, Place: "app/a.php:1", Count: 2, First: now, Last: now}
	}

	if look(); len(since) != 0 {
		t.Fatal("it is off by default")
	}
	if err := features.Set(t.Context(), r.Store, "errors", true); err != nil {
		t.Fatal(err)
	}
	found = []ops.SiteError{one("old", "fatal")}
	if look(); alert() != "" || len(rows()) != 1 || now-since[0] < 86000 {
		t.Fatalf("the first look: %q, since %v", alert(), since)
	}
	found = append(found, one("careful", "warning"))
	if look(); alert() != "" || since[1] < now {
		t.Fatalf("known errors and warnings: %q, since %v", alert(), since)
	}
	found = []ops.SiteError{one("one", "error"), one("two", "fatal")}
	if look(); alert() != "The site shop has 2 new errors" {
		t.Fatal(alert())
	}
	for _, e := range rows() {
		if e.Message == "old" && e.Count != 4 {
			t.Errorf("%+v", e)
		}
		if e.Level == "warning" {
			continue
		}
		if alert() == "" {
			t.Error("closed although an error is open")
		}
		state := "done"
		if e.Message == "two" {
			state = "ignored"
		}
		if _, err := r.Store.SetSiteErrorState(t.Context(), db.SetSiteErrorStateParams{State: state, SiteID: shop.ID, ID: e.ID}); err != nil {
			t.Fatal(err)
		}
		if err := ClearSiteErrorsAlert(t.Context(), r.Deps, shop.ID); err != nil {
			t.Fatal(err)
		}
	}
	if alert() != "" {
		t.Error("the alert stays")
	}
	found = []ops.SiteError{one("two", "fatal")}
	if look(); alert() != "" {
		t.Error("an ignored one alerts")
	}
	found = []ops.SiteError{one("three", "fatal")}
	if look(); alert() != "The site shop has a new error" {
		t.Error(alert())
	}
	if err := SwitchOff(t.Context(), r.Store, "errors"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Store.SiteErrorsRead(t.Context(), shop.ID); err == nil || len(rows()) != 0 || alert() != "" {
		t.Error("switched off, it keeps what it found")
	}
	if fresh, err := storeSiteErrors(t.Context(), r.Store, shop.ID, ops.SiteErrorsOut{Errors: found, Until: now}); err != nil || len(fresh)+len(rows()) != 0 {
		t.Errorf("a look that was running stores its errors: %v", err)
	}
}

func TestSiteErrorsOfManySites(t *testing.T) {
	r, agent := newRun(t)
	if err := features.Set(t.Context(), r.Store, "errors", true); err != nil {
		t.Fatal(err)
	}
	sites := map[string]db.Site{}
	for _, name := range []string{"broken", "flood", "off"} {
		sites[name] = newSite(t, r, name)
	}
	if err := r.Store.SetSiteState(t.Context(), db.SetSiteStateParams{State: "trashed", ID: sites["off"].ID}); err != nil {
		t.Fatal(err)
	}
	asked := map[string]int{}
	agent.on("site.errors", func(in map[string]any) (any, error) {
		name := in["name"].(string)
		if asked[name]++; name == "broken" {
			return nil, errors.New("no such log")
		}
		out := ops.SiteErrorsOut{Until: int64(in["since"].(float64)) + 60, Cut: true}
		for i := range 200 {
			out.Errors = append(out.Errors, ops.SiteError{Kind: "app", Level: "error", Message: "x", Place: fmt.Sprint(asked[name], "-", i), Count: 1, First: time.Now().Unix(), Last: time.Now().Unix()})
		}
		return out, nil
	})
	if err := readSiteErrors(t.Context(), r, siteErrorsArgs{}); err == nil || !strings.Contains(err.Error(), "1 sites") {
		t.Errorf("a failure goes unnoticed: %v", err)
	}
	if asked["broken"] != 1 || asked["flood"] != errorsRounds || asked["off"] != 0 {
		t.Errorf("%v", asked)
	}
	if rows, err := r.Store.ListSiteErrors(t.Context(), sites["flood"].ID); err != nil || len(rows) != errorsPerSite {
		t.Errorf("%d rows, %v", len(rows), err)
	}
	if n, err := r.Store.CountQueuedJobsOfKind(t.Context(), siteErrorsJob); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	for range 2 {
		if err := planSiteErrors(t.Context(), r.Deps); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.Store.CountQueuedJobsOfKind(t.Context(), siteErrorsJob); err != nil || n != 1 {
		t.Errorf("%d jobs wait, %v", n, err)
	}
	if err := readSiteErrors(t.Context(), r, siteErrorsArgs{SiteID: 999}); err != nil {
		t.Errorf("a deleted site: %v", err)
	}
}

func TestNewSiteErrorGetsRoom(t *testing.T) {
	r, _ := newRun(t)
	if err := features.Set(t.Context(), r.Store, "errors", true); err != nil {
		t.Fatal(err)
	}
	shop := newSite(t, r, "shop")
	store := func(from, to int) []db.SiteError {
		t.Helper()
		out := ops.SiteErrorsOut{Until: 1}
		for i := from; i < to; i++ {
			out.Errors = append(out.Errors, ops.SiteError{Kind: "app", Level: "error", Message: fmt.Sprint(i), Place: fmt.Sprint(i), Count: 1, First: int64(1000 + i), Last: int64(1000 + i)})
		}
		fresh, err := storeSiteErrors(t.Context(), r.Store, shop.ID, out)
		if err != nil {
			t.Fatal(err)
		}
		return fresh
	}
	all := store(0, errorsPerSite)
	for i, state := range map[int]string{300: "done", 200: "ignored"} {
		if _, err := r.Store.SetSiteErrorState(t.Context(), db.SetSiteErrorStateParams{State: state, SiteID: shop.ID, ID: all[i].ID}); err != nil {
			t.Fatal(err)
		}
	}
	store(0, 1) // it is still known, and no room is needed
	if fresh := store(1000, 1003); len(fresh) != 3 {
		t.Fatalf("%d are new", len(fresh))
	}
	rows, err := r.Store.ListSiteErrors(t.Context(), shop.ID)
	if err != nil || len(rows) != errorsPerSite {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	left := map[string]bool{}
	for _, row := range rows {
		left[row.Message] = true
	}
	for message, want := range map[string]bool{"300": false, "200": false, "0": false, "1": true, "1002": true} {
		if left[message] != want {
			t.Errorf("%s is there: %v", message, left[message])
		}
	}
}

// A visitor whose words get into the messages must not fill the list or cause one alert after the other.
func TestSiteErrorsOfAVisitor(t *testing.T) {
	r, agent := newRun(t)
	if err := features.Set(t.Context(), r.Store, "errors", true); err != nil {
		t.Fatal(err)
	}
	shop := newSite(t, r, "shop")
	var found []ops.SiteError
	agent.on("site.errors", func(map[string]any) (any, error) {
		return ops.SiteErrorsOut{Errors: append([]ops.SiteError{}, found...), Until: time.Now().Unix()}, nil
	})
	word := 0
	add := func(count int, place, level string) {
		for range count {
			word++
			found = append(found, ops.SiteError{Kind: "php", Level: level, Message: fmt.Sprint("word ", word), Place: place, Count: 1, First: 5, Last: time.Now().Unix()})
		}
	}
	look := func() (causes string) {
		t.Helper()
		if err := readSiteErrors(t.Context(), r, siteErrorsArgs{SiteID: shop.ID}); err != nil {
			t.Fatal(err)
		}
		found = nil
		if a, err := r.Store.OpenAlert(t.Context(), siteErrorsKey(shop.ID)); err == nil {
			return a.Cause
		}
		return ""
	}
	look() // the first one is quiet
	for range 5 {
		add(8, "app/a.php:1", "error")
		add(15, "", "error")
		look()
	}
	add(1, "app/a.php:1", "fatal")
	look()
	rows, err := r.Store.ListSiteErrors(t.Context(), shop.ID)
	if err != nil {
		t.Fatal(err)
	}
	many, total, fatal := 0, int64(0), 0
	for _, row := range rows {
		total += row.Count
		if row.Message == manyMessages {
			many++
		}
		if row.Level == "fatal" {
			fatal++
		}
	}
	if len(rows) != messagesPerPlace+1+messagesNowhere+1+1 || many != 2 || total != 5*23+1 || fatal != 1 {
		t.Errorf("%d rows, %d folded, %d counted, %d fatal", len(rows), many, total, fatal)
	}

	open, err := r.Store.OpenAlert(t.Context(), siteErrorsKey(shop.ID))
	if err != nil {
		t.Fatal(err)
	}
	add(1, "app/b.php:1", "error")
	if look() != open.Cause {
		t.Error("it is sent again although nobody has read the first one")
	}
	user, err := r.Store.CreateUser(t.Context(), db.CreateUserParams{Email: "a@example.com", Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Store.ReadAlert(t.Context(), db.ReadAlertParams{AlertID: open.ID, UserID: user.ID}); err != nil {
		t.Fatal(err)
	}
	if look() != open.Cause {
		t.Error("it is sent again without a new error")
	}
	add(1, "app/c.php:1", "error")
	if look() == open.Cause {
		t.Error("nobody hears of a new error after the alert was read")
	}
}

func TestDoneErrorsFreeThePlace(t *testing.T) {
	r, _ := newRun(t)
	if err := features.Set(t.Context(), r.Store, "errors", true); err != nil {
		t.Fatal(err)
	}
	shop := newSite(t, r, "shop")
	word := 0
	store := func(count int) (fresh []string) {
		t.Helper()
		out := ops.SiteErrorsOut{Until: 1}
		for range count {
			word++
			out.Errors = append(out.Errors, ops.SiteError{Kind: "php", Level: "error", Message: fmt.Sprint("word ", word), Place: "a.php:1", Count: 1, First: 5, Last: 5})
		}
		rows, err := storeSiteErrors(t.Context(), r.Store, shop.ID, out)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			fresh = append(fresh, row.Message)
		}
		return fresh
	}
	mark := func(state string) {
		t.Helper()
		rows, err := r.Store.ListSiteErrors(t.Context(), shop.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if _, err := r.Store.SetSiteErrorState(t.Context(), db.SetSiteErrorStateParams{State: state, SiteID: shop.ID, ID: row.ID}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if fresh := store(messagesPerPlace + 5); len(fresh) != messagesPerPlace+1 {
		t.Fatal(fresh)
	}
	if fresh := store(3); len(fresh) != 0 {
		t.Errorf("a full place: %v", fresh)
	}
	mark("done")
	if fresh := store(1); len(fresh) != 1 || fresh[0] == manyMessages {
		t.Errorf("the place is free, but: %v", fresh)
	}
	if fresh := store(messagesPerPlace); len(fresh) != messagesPerPlace || !slices.Contains(fresh, manyMessages) {
		t.Errorf("nobody hears that the collected ones are open again: %v", fresh)
	}
	mark("ignored")
	if fresh := store(messagesPerPlace + 2); len(fresh) != messagesPerPlace || slices.Contains(fresh, manyMessages) {
		t.Errorf("ignored: %v", fresh)
	}
}
