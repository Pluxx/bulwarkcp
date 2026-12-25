package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/panelupdate"
)

const (
	panelPackage = "bulwarkcp"
	panelSource  = "/etc/apt/sources.list.d/bulwarkcp.sources" // from install.sh
)

// panelOnly makes apt read nothing but the panel's own repository: a version of this name in any other source must not count.
// The caches on disk belong to all sources.
var panelOnly = []string{
	"-o", "Dir::Etc::sourcelist=" + panelSource, "-o", "Dir::Etc::sourceparts=-", "-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache=",
}

// panelRelease is one version in the package index, which apt has checked against the signature of the repository.
type panelRelease struct {
	version, sha256 string
	rollout         int
	security        bool
}

// refreshPanelIndex reads only the panel's own repository: trouble with another one must not hold back an update. The suite may
// change here, because panelIndexProblem judges it: otherwise apt would keep a wrong one for good and refuse the right one.
func refreshPanelIndex(ctx context.Context) error {
	if err := packagesReady(ctx); err != nil {
		return err
	}
	return aptGet(ctx, append(slices.Clone(panelOnly), "-o", "APT::Get::List-Cleanup=0", "-o", "Acquire::AllowReleaseInfoChange=true", "update")...)
}

// panelIndexProblem says why the stored index may offer nothing. apt has checked the signature, but it only warns when a mirror
// serves another suite of the same key, and it goes on using an index that is past its end.
func panelIndexProblem(ctx context.Context, suite string) (string, error) {
	file, err := panelReleaseFile(ctx, suite)
	if err != nil {
		return "", err
	}
	if file == "" {
		return panelupdate.StaleIndex, nil
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	signed := string(text)
	if strings.HasSuffix(file, "_InRelease") { // the signature of a Release file is in a file of its own
		var ok bool
		if signed, ok = signedText(signed); !ok {
			return panelupdate.WrongIndex, nil
		}
	}
	return judgePanelIndex(signed, suite, time.Now()), nil
}

// signedText cuts out what the signature of a clearsigned file covers. gpg also accepts other text around it, in which a mirror
// could claim another suite or a later end.
func signedText(file string) (text string, ok bool) {
	rest, ok := strings.CutPrefix(file, "-----BEGIN PGP SIGNED MESSAGE-----\n")
	if !ok {
		return "", false
	}
	head, rest, ok := strings.Cut(rest, "\n\n")
	if !ok {
		return "", false
	}
	for line := range strings.SplitSeq(head, "\n") {
		if !strings.HasPrefix(line, "Hash: ") {
			return "", false
		}
	}
	body, signature, ok := strings.Cut(rest, "\n-----BEGIN PGP SIGNATURE-----\n")
	if !ok || strings.HasPrefix(body, "-") || strings.Contains(body, "\n-") { // a Release file has no such lines
		return "", false
	}
	const end = "\n-----END PGP SIGNATURE-----"
	if strings.Count(signature, "-----") != 2 || strings.TrimSpace(signature[max(0, strings.Index(signature, end)):]) != strings.TrimSpace(end) {
		return "", false
	}
	return body, true
}

func judgePanelIndex(text, suite string, now time.Time) string {
	fields := controlFields(text)
	if fields["Suite"] != suite || fields["Codename"] != suite {
		return panelupdate.WrongIndex
	}
	until, err := time.Parse(time.RFC1123, fields["Valid-Until"])
	if err != nil {
		until, err = time.Parse(time.RFC1123Z, fields["Valid-Until"])
	}
	if err != nil || now.After(until) {
		return panelupdate.StaleIndex
	}
	return ""
}

// panelSuite is the one suite that the source names.
func panelSuite() (string, error) {
	text, err := os.ReadFile(panelSource)
	if err != nil {
		return "", err
	}
	suite := controlFields(string(text))["Suites"]
	if suite != "stable" && suite != "beta" {
		return "", fmt.Errorf("%s must name one suite, stable or beta, not %q", panelSource, suite)
	}
	return suite, nil
}

// panelReleaseFile returns the signed head of the index, or nothing before the first download.
func panelReleaseFile(ctx context.Context, suite string) (string, error) {
	args := append(slices.Clone(panelOnly), "indextargets", "--format", "$(FILENAME)", "Created-By: Packages")
	files, err := exec.Run(ctx, exec.Cmd{Bin: exec.AptGet, Args: args})
	if err != nil {
		return "", fmt.Errorf("find the index of the panel: %w", err)
	}
	for file := range strings.Lines(files) {
		base, _, ok := strings.Cut(strings.TrimSpace(file), "_dists_"+suite+"_")
		if !ok {
			continue
		}
		for _, head := range []string{"InRelease", "Release"} { // in apt's order
			name := base + "_dists_" + suite + "_" + head
			if _, err := os.Stat(name); err == nil {
				return name, nil
			} else if !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
		}
	}
	return "", nil
}

func panelReleases(ctx context.Context) ([]panelRelease, error) {
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.AptCache, Args: append(slices.Clone(panelOnly), "show", "--", panelPackage)})
	if err != nil {
		return nil, err
	}
	return parsePanelReleases(text), nil
}

// newestRelease leaves out previews in the stable suite.
func newestRelease(releases []panelRelease, suite string) *panelRelease {
	for _, r := range releases {
		if suite != "stable" || !strings.Contains(r.version, "~") {
			return &r
		}
	}
	return nil
}

// parsePanelReleases keeps the order of apt, newest first, and leaves out what only dpkg knows and can't be downloaded.
func parsePanelReleases(text string) []panelRelease {
	releases := []panelRelease{}
	for record := range strings.SplitSeq(text, "\n\n") {
		fields := controlFields(record)
		if fields["Package"] != panelPackage || fields["Filename"] == "" || validate.PanelVersion(fields["Version"]) != nil {
			continue
		}
		r := panelRelease{version: fields["Version"], sha256: fields["SHA256"], security: fields["Bulwarkcp-Security"] == "yes", rollout: 100}
		if share, ok := fields["Bulwarkcp-Rollout"]; ok {
			n, err := strconv.Atoi(share)
			if err != nil || n < 0 || n > 100 {
				n = 0
			}
			r.rollout = n
		}
		releases = append(releases, r)
	}
	return releases
}

func controlFields(text string) map[string]string {
	fields := map[string]string{}
	for line := range strings.Lines(text) {
		if key, value, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, " ") {
			fields[key] = strings.TrimSpace(value)
		}
	}
	return fields
}
