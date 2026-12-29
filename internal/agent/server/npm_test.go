package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/coding"
)

func consoleLimits(t *testing.T) coding.Limits {
	t.Helper()
	return coding.LimitsFor(8000)
}

// The signature that npm published for this version.
func TestNpmSignature(t *testing.T) {
	const name, version = "@opencode/cli-linux-x64", "2.7.0"
	good := npmRelease{Version: version}
	good.Dist.Integrity = "sha512-BHQKQLSCXRDZwDoc1A1UpOoV/G1bvv8K0RZC9pOqJHyQ6P+O2qnbSdr7UyVRCDfpTS8MO8+KgfdbZYcgvjscZA=="
	good.Dist.Signatures = append(good.Dist.Signatures, struct {
		KeyID string `json:"keyid"`
		Sig   string `json:"sig"`
	}{"SHA256:DhQ8wR5APBvFHLF/+Tc+AYvPOdTpcIDqOhxsBHRwC7U", "MEUCIQCj6WZ98XVzLjO39UhvKD3Uoa9mxinGzwmd94A/qK8apwIgBH/eeDpxjx22z7p/seVqPuD5SBa8eWBQa+Mm1LyoAl4="})
	if err := verifyNpm(name, version, good); err != nil {
		t.Error(err)
	}
	if verifyNpm(name, "2.7.1", good) == nil || verifyNpm("@opencode/cli-linux-arm64", version, good) == nil {
		t.Error("the signature of another package was accepted")
	}
	changed := good
	changed.Dist.Integrity = "sha512-AAAA"
	unsigned := good
	unsigned.Dist.Signatures = nil
	if verifyNpm(name, version, changed) == nil || verifyNpm(name, version, unsigned) == nil {
		t.Error("a changed or unsigned package was accepted")
	}
}

func TestNpmVersions(t *testing.T) {
	list := `{"_id":"x","versions":{"1.0.0":{"time":{"9.9.9":"2020-01-01T00:00:00Z"},"a":[1,{"b":null}]}},"time":{"created":"2026-01-01T00:00:00.000Z",
		"1.9.0-linux-x64":"2026-01-02T00:00:00.000Z","1.10.0-linux-x64":"2026-01-03T00:00:00.000Z","1.11.0-linux-x64":"2026-01-09T00:00:00.000Z",
		"1.10.1":"2026-01-03T00:00:00.000Z","2.0.0-alpha.1-linux-x64":"2026-01-03T00:00:00.000Z","1.12.0-linux-x64":"soon"}}`
	times, err := npmTimes(strings.NewReader(list))
	if err != nil {
		t.Fatal(err)
	}
	before := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	if got := newestNpm(times, "-linux-x64", before); got != "1.10.0" {
		t.Errorf("with a suffix: %q", got)
	}
	if got := newestNpm(times, "", before); got != "1.10.1" {
		t.Errorf("without one: %q", got)
	}
	if got := newestNpm(times, "", time.Time{}); got != "" {
		t.Errorf("nothing is old enough: %q", got)
	}
	for _, broken := range []string{``, `[]`, `{"name":"x"}`, `{"versions":{"a":`} {
		if _, err := npmTimes(strings.NewReader(broken)); err == nil {
			t.Errorf("%q was accepted", broken)
		}
	}
}

func TestIntegrity(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(file, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	const sum = "sha512-3a81oZNherrMQXNJriBBMRLm+k6JqX6iCp7u5ktV05ohkpkqJ0/BqDa6PCOj/uu9RU1EI2Q86A4qmslPpUyknw=="
	if err := checkIntegrity(file, sum); err != nil {
		t.Error(err)
	}
	for _, wrong := range []string{"", "sha1-qZk+NkcGgWq6PiVxeFDCbJzQ2J0=", strings.Replace(sum, "3a81", "3a82", 1)} {
		if checkIntegrity(file, wrong) == nil {
			t.Errorf("%q was accepted", wrong)
		}
	}
}
