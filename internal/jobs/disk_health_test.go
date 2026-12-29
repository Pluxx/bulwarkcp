package jobs

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

func diskAnswers(agent *opsAgent, disks ...ops.DiskReport) {
	agent.on("disk.health", func(map[string]any) (any, error) { return ops.DiskHealthOut{Disks: slices.Clone(disks)}, nil })
}

func TestDiskHealthIsOff(t *testing.T) {
	r, agent := newRun(t)
	if err := errors.Join(planDiskCheck(t.Context(), r.Deps, time.Now()), checkDisks(t.Context(), r, diskCheckArgs{})); err != nil {
		t.Fatal(err)
	}
	if len(jobKinds(t, r)) != 0 || agent.count("disk.health") != 0 {
		t.Error("something happens although the feature is off")
	}
}

func TestDiskHealth(t *testing.T) {
	r, agent := newRun(t)
	if err := features.Set(t.Context(), r.Store, diskFeature, true); err != nil {
		t.Fatal(err)
	}
	tested := []string{}
	agent.on("disk.test", func(in map[string]any) (any, error) {
		tested = append(tested, in["name"].(string))
		return ops.DiskTestOut{}, nil
	})
	good := ops.DiskReport{Name: "sda", Model: "A", State: "ok", Reasons: []string{}, WearPercent: -1, Test: "passed"}
	bad := ops.DiskReport{Name: "sda", Model: "A", State: "warning", Reasons: []string{"pending"}, WearPercent: -1, BadSectors: 1}
	worse := ops.DiskReport{Name: "sda", Model: "A", State: "failing", Reasons: []string{"failed", "pending"}, WearPercent: -1}
	sleeping := ops.DiskReport{Name: "sda", State: "unknown", Reasons: []string{}, WearPercent: -1}
	usb := ops.DiskReport{Name: "sdb", State: "unknown", Reasons: []string{"unsupported"}, WearPercent: -1}
	check := func(a diskCheckArgs, disks ...ops.DiskReport) {
		t.Helper()
		diskAnswers(agent, disks...)
		if err := checkDisks(t.Context(), r, a); err != nil {
			t.Fatal(err)
		}
	}
	stored := func(name string) (d ops.DiskReport) {
		t.Helper()
		row, err := r.Store.GetDiskHealth(t.Context(), name)
		if err != nil || json.Unmarshal([]byte(row.Report), &d) != nil {
			t.Fatal(row, err)
		}
		return d
	}
	severity := func() string {
		a, _ := r.Store.OpenAlert(t.Context(), diskAlert+"sda")
		return a.Severity
	}

	// The first check starts the tests of the week, and another job looks for their end.
	check(diskCheckArgs{}, good, usb)
	if !slices.Equal(tested, []string{"sda"}) || stored("sda").Test != "running" || !slices.Contains(jobKinds(t, r), diskCheckJob) || severity() != "" {
		t.Fatalf("tested %v, %+v", tested, stored("sda"))
	}
	if check(diskCheckArgs{}, good, usb); len(tested) != 1 || stored("sda").Test != "passed" {
		t.Fatalf("tested %v, %+v", tested, stored("sda"))
	}

	if check(diskCheckArgs{FollowUp: 1}, bad); severity() != "warning" {
		t.Fatal("nobody hears of the pending sector")
	}
	if n, _ := r.Store.ListDiskHealth(t.Context()); len(n) != 1 {
		t.Errorf("a disk that is gone is still there: %v", n)
	}
	if check(diskCheckArgs{}, worse); severity() != "critical" {
		t.Fatal("nobody hears that the disk fails")
	}
	if check(diskCheckArgs{}, sleeping); severity() != "critical" || stored("sda").State != "failing" {
		t.Fatalf("a sleeping disk looks healthy: %+v", stored("sda"))
	}
	if check(diskCheckArgs{}, good); severity() != "" {
		t.Fatal("the alert stays after the disk was replaced")
	}

	check(diskCheckArgs{}, bad)
	if err := SwitchOff(t.Context(), r.Store, diskFeature); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Store.ListDiskHealth(t.Context()); err != nil || len(n) != 0 || severity() != "" {
		t.Errorf("left after switching off: %v %v %q", n, err, severity())
	}
	if _, err := storeDisks(t.Context(), r.Store, []ops.DiskReport{good}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Store.ListDiskHealth(t.Context()); len(n) != 0 {
		t.Error("a check that was running brought the data back")
	}
}

func TestDiskThatSaysNothingMore(t *testing.T) {
	report := func(state string, usb bool, reasons ...string) ops.DiskReport {
		return ops.DiskReport{Name: "sda", Model: "A", State: state, Removable: usb, Reasons: append([]string{}, reasons...), Hours: 7, WearPercent: -1}
	}
	healthy, usb, bad, worse := report("ok", false), report("ok", true), report("warning", true, "pending"), report("failing", false, "failed")
	silent, asleep, cannot := report("unknown", false, "no_answer"), report("unknown", false), report("unknown", false, "unsupported")
	silent.Hours, asleep.Hours, cannot.Hours = 0, 0, 0
	other := cannot
	other.Model = "B"
	const disappeared, mute = "The disk sda (A) has disappeared", "The disk sda (A) doesn't answer any more"
	for name, c := range map[string]struct {
		checks   []*ops.DiskReport // one after another; nil: the disk isn't there
		title    string            // of the open alert
		severity string
		hours    int64 // that are still known
	}{
		"healthy, then silent":        {[]*ops.DiskReport{&healthy, &silent}, mute, "warning", 7},
		"SMART is suddenly gone":      {[]*ops.DiskReport{&healthy, &cannot}, mute, "warning", 7},
		"silent, then asleep":         {[]*ops.DiskReport{&healthy, &silent, &asleep}, mute, "warning", 7},
		"answers again":               {[]*ops.DiskReport{&healthy, &silent, &healthy}, "", "", 7},
		"never answered":              {[]*ops.DiskReport{&silent, &silent}, "", "", 0},
		"never answered, then gone":   {[]*ops.DiskReport{&cannot, nil}, "", "", -1},
		"another disk without SMART":  {[]*ops.DiskReport{&healthy, &silent, &other}, "", "", 0},
		"healthy, then gone":          {[]*ops.DiskReport{&healthy, nil, nil}, disappeared, "warning", 7},
		"failing, then gone":          {[]*ops.DiskReport{&worse, nil}, disappeared, "critical", 7},
		"comes back":                  {[]*ops.DiskReport{&worse, nil, &healthy}, "", "", 7},
		"healthy USB disk goes":       {[]*ops.DiskReport{&usb, nil}, "", "", -1},
		"silent USB disk goes":        {[]*ops.DiskReport{&usb, &silent, nil}, "", "", -1},
		"USB disk with problems goes": {[]*ops.DiskReport{&bad, nil}, disappeared, "warning", 7},
	} {
		t.Run(name, func(t *testing.T) {
			r, agent := newRun(t)
			agent.on("disk.test", func(map[string]any) (any, error) { return nil, errors.New("not now") })
			if err := features.Set(t.Context(), r.Store, diskFeature, true); err != nil {
				t.Fatal(err)
			}
			for _, d := range c.checks {
				if diskAnswers(agent); d != nil {
					diskAnswers(agent, *d)
				}
				if err := checkDisks(t.Context(), r, diskCheckArgs{}); err != nil {
					t.Fatal(err)
				}
			}
			alert, _ := r.Store.OpenAlert(t.Context(), diskAlert+"sda")
			if alert.Title != c.title || alert.Severity != c.severity {
				t.Errorf("%s: %q", alert.Severity, alert.Title)
			}
			hours := int64(-1)
			if row, err := r.Store.GetDiskHealth(t.Context(), "sda"); err == nil {
				hours = lastReport(row).Hours
			}
			if hours != c.hours {
				t.Errorf("%d hours are known", hours)
			}
		})
	}
}

func TestDiskCheckOncePerDay(t *testing.T) {
	r, agent := newRun(t)
	if err := features.Set(t.Context(), r.Store, diskFeature, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	planned := func(at time.Time) bool {
		t.Helper()
		if err := planDiskCheck(t.Context(), r.Deps, at); err != nil {
			t.Fatal(err)
		}
		n := len(jobKinds(t, r))
		if _, err := r.Store.DB.ExecContext(t.Context(), "DELETE FROM jobs"); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	if !planned(now) {
		t.Fatal("no first check")
	}
	agent.on("disk.health", func(map[string]any) (any, error) { return nil, errors.New("no answer") })
	if checkDisks(t.Context(), r, diskCheckArgs{}) == nil {
		t.Fatal("the failure is lost")
	}
	for after, want := range map[time.Duration]bool{time.Hour: false, 23 * time.Hour: false, 24 * time.Hour: true, -time.Hour: true} {
		if planned(now.Add(after)) != want {
			t.Errorf("after %s: %v", after, !want)
		}
	}
}

func TestDiskProblemText(t *testing.T) {
	a := diskProblem(ops.DiskReport{Name: "sda", Model: "ST8000", State: "failing", Reasons: []string{"pending", "failed"}})
	if a.Title != "The disk sda (ST8000) is failing" || !strings.HasPrefix(a.Detail, "The disk itself reports that it fails. It has sectors") || !strings.Contains(a.Detail, "Back up everything") {
		t.Errorf("%+v", a)
	}
}

func TestHeldPackages(t *testing.T) {
	r, agent := newRun(t)
	waiting := []ops.Package{{Name: "nginx", Current: "1", Candidate: "2", Security: true, Held: true}, {Name: "vim", Current: "1", Candidate: "2", Held: true}, {Name: "git", Current: "1", Candidate: "2"}}
	agent.on("package.list", func(map[string]any) (any, error) { return ops.PackageListOut{Packages: waiting}, nil })
	agent.on("software.versions", func(map[string]any) (any, error) { return ops.SoftwareVersionsOut{}, nil })
	look := func() Updates {
		t.Helper()
		if err := lookForUpdates(t.Context(), r, lookArgs{Known: true}); err != nil {
			t.Fatal(err)
		}
		u, err := PendingUpdates(t.Context(), r.Store)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	if u := look(); u.All != 1 || u.Security != 0 || !slices.Equal(u.Held, []string{"nginx"}) {
		t.Errorf("%+v", u)
	}
	if a, err := r.Store.OpenAlert(t.Context(), updatesHeld); err != nil || a.Severity != "warning" || !strings.Contains(a.Detail, "nginx") || strings.Contains(a.Detail, "vim") {
		t.Errorf("%+v %v", a, err)
	}
	if text, err := reportText(t.Context(), r.Deps, 0, time.Now()); err != nil || !strings.Contains(text, "their version: nginx\n") {
		t.Errorf("%s %v", text, err)
	}
	open := func(key string) bool {
		_, err := r.Store.OpenAlert(t.Context(), key)
		return err == nil
	}
	if !open(updatesWaiting) || open(updatesSecurity) {
		t.Error("git waits, and no security update that can be installed")
	}
	waiting[0].Held = false
	if u := look(); u.All != 2 || u.Security != 1 || open(updatesHeld) || !open(updatesSecurity) || !open(updatesWaiting) {
		t.Errorf("%+v, %d alerts", u, openAlerts(t, r))
	}
	if err := r.Store.SetSetting(t.Context(), db.SetSettingParams{Key: SettingAutoUpdates, Value: "1"}); err != nil {
		t.Fatal(err)
	}
	if look(); open(updatesSecurity) {
		t.Error("the panel installs them itself")
	}
	if waiting = nil; look().All != 0 || openAlerts(t, r) != 0 {
		t.Errorf("%d alerts with nothing to install", openAlerts(t, r))
	}
}
