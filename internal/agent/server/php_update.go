package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

// phpKept holds the packages of the installed and the previous version of each PHP, about 8 MB per version. The PHP repository
// only offers the newest one, so without them there would be no way back.
const phpKept = "/var/lib/bulwarkcp-php"

// phpSet is the installed version of each package of one PHP, such as 8.4.
type phpSet map[string]string

func (s phpSet) args() []string {
	args := []string{}
	for _, name := range slices.Sorted(maps.Keys(s)) {
		args = append(args, name+"="+s[name])
	}
	return args
}

func (s phpSet) folder(php string) string {
	sum := sha256.Sum256([]byte(strings.Join(s.args(), "\n")))
	return filepath.Join(phpKept, php, hex.EncodeToString(sum[:8]))
}

func (s phpSet) version(php string) string { return s["php"+php+"-common"] }

func installedPHP(ctx context.Context) (map[string]phpSet, error) {
	var stdout strings.Builder
	_, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.DpkgQuery, Args: []string{"--show", "--showformat=${db:Status-Status} ${Package} ${Version}\n", "php[78].*"},
		Stdout: &stdout, OKExit: map[int]bool{1: true}, // 1: there is none
	})
	return parseInstalledPHP(stdout.String()), err
}

var phpPackage = regexp.MustCompile(`\Aphp([78]\.[0-9]{1,2})(-[a-z0-9.+-]+)?\z`)

func parseInstalledPHP(text string) map[string]phpSet {
	sets := map[string]phpSet{}
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != "installed" {
			continue
		}
		m := phpPackage.FindStringSubmatch(fields[1])
		if m == nil {
			continue
		}
		if sets[m[1]] == nil {
			sets[m[1]] = phpSet{}
		}
		sets[m[1]][fields[1]] = fields[2]
	}
	maps.DeleteFunc(sets, func(php string, s phpSet) bool { return s.version(php) == "" })
	return sets
}

// keepPHP stores the packages of the installed versions while the repository still has them. The caller holds the lock of apt.
func keepPHP(ctx context.Context) {
	sets, err := installedPHP(ctx)
	if err != nil {
		progress(ctx, "Warning: %v", err)
	}
	for php, set := range sets {
		if exists(set.folder(php)) {
			continue
		}
		if err := downloadPHP(ctx, php, set); err != nil {
			progress(ctx, "PHP %s has no way back after its next update: %v", php, err)
		}
	}
}

func downloadPHP(ctx context.Context, php string, set phpSet) error {
	folder := filepath.Join(phpKept, php, "new")
	if err := errors.Join(os.RemoveAll(folder), os.MkdirAll(folder, 0o755)); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(folder) }()
	args := []string{"-o", "Dir::Cache::archives=" + folder, "--reinstall", "--download-only", "install", "--"}
	if err := aptGet(ctx, append(args, set.args()...)...); err != nil {
		return err
	}
	for name, version := range set {
		if keptPHP(folder, name, version) == "" {
			return fmt.Errorf("the repository no longer has %s %s", name, version)
		}
	}
	return os.Rename(folder, set.folder(php)) //nolint:forbidigo // a folder that only root can write to
}

// keptPHP finds the file of a package. Apt writes the colon of an epoch as %3a.
func keptPHP(folder, name, version string) string {
	files, _ := filepath.Glob(filepath.Join(folder, name+"_"+strings.ReplaceAll(version, ":", "%3a")+"_*.deb")) // a version has no special characters
	if len(files) != 1 {
		return ""
	}
	return files[0]
}

// previousPHP is the oldest kept version other than the installed one, or "". Packages that someone adds by hand after an update
// make a third folder, and only the oldest is from before the update.
func previousPHP(php string, installed phpSet) string {
	folders, _ := filepath.Glob(filepath.Join(phpKept, php, strings.Repeat("[0-9a-f]", 16))) // fails only on a bad pattern
	return oldestFolder(slices.DeleteFunc(folders, func(f string) bool { return f == installed.folder(php) }))
}

func oldestFolder(folders []string) (oldest string) {
	var since time.Time
	for _, folder := range folders {
		if info, err := os.Stat(folder); err == nil && (oldest == "" || info.ModTime().Before(since)) {
			oldest, since = folder, info.ModTime()
		}
	}
	return oldest
}

func forgetPreviousPHP(sets map[string]phpSet) error {
	var errs []error
	for php, set := range sets {
		if !exists(set.folder(php)) {
			continue
		}
		for old := previousPHP(php, set); old != ""; old = previousPHP(php, set) {
			if err := os.RemoveAll(old); err != nil {
				errs = append(errs, err)
				break
			}
		}
	}
	return errors.Join(errs...)
}

// phpUpdates compares the installed versions before and after an upgrade.
func phpUpdates(before, after map[string]phpSet) []ops.PHPUpdate {
	updates := []ops.PHPUpdate{}
	for _, php := range slices.Sorted(maps.Keys(before)) {
		old, set := before[php], after[php]
		if set == nil || maps.Equal(old, set) {
			continue
		}
		updates = append(updates, ops.PHPUpdate{
			PHP: php, From: old.version(php), To: set.version(php), WayBack: exists(old.folder(php)),
		})
	}
	return updates
}

// skipPath has no dot: apt ignores files whose name seems to have an extension.
func skipPath(php string) string {
	return "/etc/apt/preferences.d/bulwarkcp-php" + strings.ReplaceAll(php, ".", "-") + "-skip"
}

// skipVersions keeps apt, also when the system's own updater runs it, from installing exactly these versions again. Newer ones arrive.
func skipVersions(bad phpSet, folder string) string {
	var b strings.Builder
	b.WriteString("# Managed by BulwarkCP: sites had errors with these versions. Delete this file to allow them again.\n")
	for _, name := range slices.Sorted(maps.Keys(bad)) {
		if keptPHP(folder, name, bad[name]) == "" {
			fmt.Fprintf(&b, "Package: %s\nPin: version %s\nPin-Priority: -1\n\n", name, bad[name])
		}
	}
	return b.String()
}

func (a *Agent) PHPRollback(ctx context.Context, in ops.PHPRollbackIn) (out ops.PHPRollbackOut, err error) {
	if out.Version, err = a.rollBackPHP(ctx, in.PHP); err != nil {
		return out, err
	}
	out.SitesFailed, err = a.restartOutdated(ctx)
	return out, err
}

func (a *Agent) rollBackPHP(ctx context.Context, php string) (version string, err error) {
	unlock, err := a.locks.lock(ctx, "apt")
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := packagesReady(ctx); err != nil {
		return "", err
	}
	sets, err := installedPHP(ctx)
	if err != nil {
		return "", err
	}
	folder := previousPHP(php, sets[php])
	if sets[php] == nil || folder == "" {
		return "", proto.Errorf("not_found", "there is no earlier version of PHP %s to go back to", php)
	}
	files, err := filepath.Glob(folder + "/*.deb")
	if err != nil {
		return "", err
	}
	var tx fsx.Txn
	if _, err := tx.Write(skipPath(php), []byte(skipVersions(sets[php], folder)), 0o644, 0); err != nil {
		return "", errors.Join(err, tx.Rollback())
	}
	progress(ctx, "Going back from PHP %s", sets[php].version(php))
	if err := aptGet(ctx, append([]string{"--allow-downgrades", "--no-remove", "install", "--"}, files...)...); err != nil {
		if errors.Is(err, exec.ErrLeft) { // it goes on without the agent
			tx.Commit()
			return "", err
		}
		return "", errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	sets, err = installedPHP(ctx)
	return sets[php].version(php), err
}

// PHPCheck compares the errors of the sites since an update with those of the week before.
func (a *Agent) PHPCheck(ctx context.Context, in ops.PHPCheckIn) (out ops.PHPCheckOut, err error) {
	out.Problems = []ops.PHPProblem{}
	sets, err := installedPHP(ctx)
	if err != nil {
		return out, err
	}
	out.Version = sets[in.PHP].version(in.PHP)
	names, _ := filepath.Glob(statePath("*")) // fails only on a bad pattern
	for _, file := range names {
		site, err := readSite(strings.TrimSuffix(filepath.Base(file), ".json"))
		if err != nil {
			return out, err
		}
		if site.Kind != "php" || site.PHPVersion != in.PHP || site.Suspended || render.UsesFrankenPHP(site) {
			continue
		}
		problem, err := phpProblem(ctx, site.Name, time.Unix(in.Since, 0))
		if err != nil {
			return out, err
		}
		if problem != "" {
			out.Problems = append(out.Problems, ops.PHPProblem{Site: site.Name, Problem: problem})
		}
	}
	return out, nil
}

func phpProblem(ctx context.Context, site string, since time.Time) (string, error) {
	unit := render.MainUnit(site)
	state, err := unitProperties(ctx, unit, "ActiveState", "Result")
	if err != nil {
		return "", err
	}
	if state["ActiveState"] != "active" && state["Result"] != "success" { // failed, or between two attempts
		before, err := phpJournal(ctx, unit, unitFailure, since.AddDate(0, 0, -1), since)
		if err != nil || strings.TrimSpace(before) == "" {
			return "start", err
		}
	}
	after, err := phpJournal(ctx, unit, phpErrorLine.String(), since, time.Now())
	if err != nil || after == "" {
		return "", err
	}
	before, err := phpJournal(ctx, unit, phpErrorLine.String(), since.AddDate(0, 0, -7), since)
	if err != nil {
		return "", err
	}
	return newPHPErrors(before, after), nil
}

func phpJournal(ctx context.Context, unit, pattern string, from, to time.Time) (string, error) {
	return exec.Run(ctx, exec.Cmd{Bin: exec.Journalctl, OKExit: map[int]bool{1: true}, Args: []string{ // 1: nothing found
		"--no-pager", "--quiet", "--output=cat", "--lines=2000", "--unit=" + unit, "--grep=" + pattern,
		"--since=@" + strconv.FormatInt(from.Unix(), 10), "--until=@" + strconv.FormatInt(to.Unix(), 10),
	}})
}

// unitFailure is what systemd writes when a service ends badly.
const unitFailure = "Failed with result"

var (
	phpErrorLine = regexp.MustCompile(`PHP (Fatal|Parse|Core|Startup)|exited (on signal|with code [1-9])`)
	// Limits that a busy hour reaches with any version.
	phpLimit   = regexp.MustCompile(`Allowed memory size|Maximum execution time`)
	phpCrash   = regexp.MustCompile(`\A\[WARNING\] \[pool [^\]]+\] child [0-9]+ exited (on signal|with code [1-9])`)
	phpDetails = regexp.MustCompile(`"[^"]*"|'[^']*'|[0-9]+`)
)

// phpErrorRepeats keeps a single odd request from undoing a security update.
const phpErrorRepeats = 3

// newPHPErrors returns "crash" or "error" if a kind of error comes up again and again that did not exist before.
func newPHPErrors(before, after string) string {
	known := phpErrorKinds(before)
	found := ""
	for kind, count := range phpErrorKinds(after) {
		if known[kind] > 0 || count < phpErrorRepeats {
			continue
		}
		if kind == "crash" {
			return kind
		}
		found = "error"
	}
	return found
}

func phpErrorKinds(text string) map[string]int {
	kinds := map[string]int{}
	for line := range strings.Lines(text) {
		switch {
		case phpCrash.MatchString(line):
			kinds["crash"]++
		case phpErrorLine.MatchString(line) && !phpLimit.MatchString(line):
			kinds[phpDetails.ReplaceAllString(strings.TrimSpace(line), "#")]++
		}
	}
	return kinds
}
