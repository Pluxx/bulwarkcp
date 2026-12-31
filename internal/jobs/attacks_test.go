package jobs

import (
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/agent/countries"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/features"
)

func TestListOfCountriesFollowsTheSwitch(t *testing.T) {
	countriesFile = filepath.Join(t.TempDir(), "list")
	t.Cleanup(func() { countriesFile = countries.Path })
	r, agent := newRun(t)
	broken := true
	agent.on("countries.load", func(map[string]any) (any, error) {
		if !features.Enabled(t.Context(), r.Store, attackMapFeature) {
			t.Error("nobody can see that it is being loaded")
		}
		if broken {
			return nil, proto.Errorf("failed", "no network")
		}
		var l countries.List
		l.Add("DE", netip.MustParseAddr("5.0.0.0"), netip.MustParseAddr("5.0.0.255"))
		l.Add("NL", netip.MustParseAddr("2a00::"), netip.MustParseAddr("2a00::ffff:ffff:ffff:ffff"))
		data, n, err := l.Encode()
		if err != nil {
			return nil, err
		}
		return ops.CountriesLoadOut{Networks: n}, os.WriteFile(countriesFile, data, 0o600)
	})
	agent.on("countries.forget", func(map[string]any) (any, error) { return ops.CountriesForgetOut{}, os.Remove(countriesFile) })
	now := time.Now().Add(time.Minute) // behind the time of the file
	due := func(at time.Time) bool {
		t.Helper()
		execSQL(t, r.Deps, "DELETE FROM jobs")
		for range 2 { // the second finds the job of the first
			if err := planCountries(t.Context(), r.Deps, at); err != nil {
				t.Fatal(err)
			}
		}
		kinds := jobKinds(t, r)
		if len(kinds) > 1 {
			t.Errorf("%d jobs", len(kinds))
		}
		return slices.Contains(kinds, countriesJob)
	}

	if due(now) {
		t.Fatal("something happens although the feature is off")
	}
	if err := switchFeature(t.Context(), r, FeatureArgs{Name: attackMapFeature, Enabled: true}); err == nil {
		t.Fatal("nobody hears that the list is missing")
	}
	if !features.Enabled(t.Context(), r.Store, attackMapFeature) || due(now.Add(time.Hour)) || !due(now.Add(7*time.Hour)) {
		t.Error("after a failure it must try again, but not at once")
	}
	broken = false
	if err := syncCountries(t.Context(), r, struct{}{}); err != nil || r.Result != "2 networks" {
		t.Fatal(r.Result, err)
	}
	if due(now) || due(now.Add(29*24*time.Hour)) || !due(now.Add(31*24*time.Hour)) {
		t.Error("it must be loaded again after 30 days")
	}
	broken = true
	if err := syncCountries(t.Context(), r, struct{}{}); err == nil {
		t.Fatal("no error")
	}
	if _, err := countries.Open(countriesFile); err != nil {
		t.Error("a failure lost the old list:", err)
	}
	broken = false
	if err := syncCountries(t.Context(), r, struct{}{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(countriesFile, []byte("damaged"), 0o600); err != nil || !due(now) {
		t.Error("a damaged list stays", err)
	}
	if err := os.Remove(countriesFile); err != nil || !due(now) { // the panel was restored on another server
		t.Error("a missing list isn't loaded", err)
	}

	if err := syncCountries(t.Context(), r, struct{}{}); err != nil {
		t.Fatal(err)
	}
	if err := switchFeature(t.Context(), r, FeatureArgs{Name: attackMapFeature}); err != nil || agent.count("countries.forget") != 1 {
		t.Fatal("the list stays", err)
	}
	if features.Enabled(t.Context(), r.Store, attackMapFeature) || due(now) {
		t.Error("it is still on")
	}
	if err := os.WriteFile(countriesFile, nil, 0o600); err != nil || !due(now) { // as after the restore of a panel without the map
		t.Error("a list without the feature stays", err)
	}
	loads := agent.count("countries.load")
	if err := syncCountries(t.Context(), r, struct{}{}); err != nil || agent.count("countries.load") != loads || agent.count("countries.forget") != 2 {
		t.Error("off, but it loads the list", err)
	}
}
