package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/panelupdate"
)

const (
	rollbackTries = 3
	packageTries  = 200
	packagePause  = 3 * time.Second
	// maxUpdateRuns ends an update that takes the server down each time.
	maxUpdateRuns = 3
	reportTries   = 3
	reportPause   = 10 * time.Second
)

// errNotReplaced: the update ended before the new package came in.
var errNotReplaced = errors.New("nothing was replaced")

type panelUpdate struct{ plan panelupdate.Plan }

// RunPanelUpdate brings the planned update to an end. It runs in bulwarkcp-update.service, from a copy of the old version.
// An error means that it was interrupted: systemd or the next start of the server runs it again, and it goes on.
func RunPanelUpdate(ctx context.Context) error {
	ctx = context.WithValue(exec.WithLifetime(ctx), logKey{}, func(line string) { fmt.Println(line) })
	plan, err := panelupdate.Current()
	if err != nil || plan == nil {
		return err
	}
	u := &panelUpdate{plan: *plan}
	if u.plan.Step != panelupdate.Report {
		outcome, err := u.run(ctx)
		if err != nil {
			return err
		}
		result := panelupdate.Result{From: plan.From, To: plan.To, Outcome: outcome, FinishedAt: time.Now().Unix()}
		if outcome != panelupdate.Updated {
			result.Reason, result.Blocked = u.plan.Reason, u.plan.Blocked
		}
		if err := savePanelState(panelupdate.ResultFile, result); err != nil {
			return err
		}
		if err := u.enter(panelupdate.Report); err != nil {
			return err
		}
	}
	_, err = u.step(ctx, "report")
	for try := 1; err != nil && ctx.Err() == nil && try < reportTries; try++ { // without it nobody hears of a failure
		select {
		case <-ctx.Done():
		case <-time.After(reportPause):
			_, err = u.step(ctx, "report")
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		progress(ctx, "The result could not be reported: %v", err)
	}
	if err := u.cleanUp(ctx); err != nil {
		return err
	}
	return os.Remove(filepath.Join(panelupdate.Dir, panelupdate.PlanFile))
}

// cleanUp keeps the package of the version that runs, as the way back of the next update. After a failed way back it also
// keeps the copy of the database.
func (u *panelUpdate) cleanUp(ctx context.Context) error {
	result, err := panelupdate.Last()
	if err != nil {
		return err
	}
	if result != nil && result.Outcome == panelupdate.Broken {
		return nil
	}
	if err := os.Remove(aptDownload(u.plan.To)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := u.step(ctx, "clean"); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		progress(ctx, "The copy of the database could not be deleted: %v", err)
	}
	if result != nil && result.Outcome == panelupdate.Updated {
		return keepPackages(u.plan.To)
	}
	return keepPackages(u.plan.From)
}

func (u *panelUpdate) run(ctx context.Context) (outcome string, err error) {
	if u.plan.Runs++; u.plan.Runs > maxUpdateRuns && (u.plan.Step == panelupdate.Prepare || u.plan.Step == panelupdate.Install) {
		u.plan.Step, u.plan.Reason = panelupdate.Rollback, "The update was interrupted too often."
		if u.plan.Schema == 0 { // no copy of the database yet, so the new version never came in
			return panelupdate.Unchanged, nil
		}
	}
	if err := savePlan(u.plan); err != nil {
		return "", err
	}
	if u.plan.Step == panelupdate.Prepare {
		if err := u.prepare(ctx); err != nil {
			if interrupted(ctx, err) {
				return "", err
			}
			u.plan.Reason = reason(err)
			return panelupdate.Unchanged, nil
		}
		if err := u.enter(panelupdate.Install); err != nil {
			return "", err
		}
	}
	if u.plan.Step == panelupdate.Install {
		err := u.install(ctx)
		if err == nil {
			return panelupdate.Updated, nil
		}
		if interrupted(ctx, err) {
			return "", err
		}
		progress(ctx, "The update failed: %v", err)
		u.plan.Reason = reason(err)
		if errors.Is(err, errNotReplaced) {
			return panelupdate.Unchanged, nil
		}
		if err := u.enter(panelupdate.Rollback); err != nil {
			return "", err
		}
	}
	return u.rollback(ctx)
}

func interrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, exec.ErrLeft)
}

// reason keeps the end of a long output, which names the cause.
func reason(err error) string {
	const most = 700
	text := []rune(strings.ToValidUTF8(strings.TrimSpace(err.Error()), "?"))
	if len(text) > most {
		return "…" + string(text[len(text)-most:])
	}
	return string(text)
}

func (u *panelUpdate) enter(step string) error {
	u.plan.Step = step
	return savePlan(u.plan)
}

// prepare gets everything the update and the way back need, so that neither depends on the network later.
func (u *panelUpdate) prepare(ctx context.Context) error {
	progress(ctx, "Preparing the update from %s to %s", u.plan.From, u.plan.To)
	if err := repairPackages(ctx); err != nil {
		return err
	}
	if err := keepPackages(u.plan.From, u.plan.To); err != nil {
		return err
	}
	if err := u.fetchOld(ctx); err != nil {
		return err
	}
	if err := fetchPackage(ctx, u.plan.To, u.plan.SHA256); err != nil {
		return err
	}
	if err := saveDownload(u.plan.To); err != nil {
		return fmt.Errorf("hand the package to apt: %w", err)
	}
	return patientApt(ctx, "--download-only", "install", "--", keptPackage(u.plan.To)) // what the new version depends on
}

// aptDownload is where apt looks for a package before it downloads it.
func aptDownload(version string) string {
	return filepath.Join("/var/cache/apt/archives", fmt.Sprintf("%s_%s_%s.deb", panelPackage, version, runtime.GOARCH))
}

// saveDownload: for a file that the repository has, too, apt would otherwise download it a second time.
func saveDownload(version string) error {
	data, err := os.ReadFile(keptPackage(version))
	if err != nil {
		return err
	}
	return fsx.WriteFile(aptDownload(version), data, 0o644, 0)
}

func keptPackage(version string) string {
	return filepath.Join(panelupdate.Dir, panelPackage+"_"+version+".deb")
}

// keepPackages deletes the packages of all other versions.
func keepPackages(versions ...string) error {
	files, err := filepath.Glob(keptPackage("*"))
	if err != nil {
		return err
	}
	for _, file := range files {
		if slices.ContainsFunc(versions, func(v string) bool { return keptPackage(v) == file }) {
			continue
		}
		if err := os.Remove(file); err != nil {
			return err
		}
	}
	return nil
}

// fetchOld makes sure that there is a way back.
func (u *panelUpdate) fetchOld(ctx context.Context) error {
	releases, err := panelReleases(ctx)
	if err != nil {
		return err
	}
	for _, r := range releases {
		if r.version == u.plan.From {
			return fetchPackage(ctx, r.version, r.sha256)
		}
	}
	if exists(keptPackage(u.plan.From)) { // checked when it was stored
		return nil
	}
	return fmt.Errorf("the repository no longer has version %s, so there would be no way back", u.plan.From)
}

func fetchPackage(ctx context.Context, version, sum string) error {
	return fetchVersion(ctx, panelupdate.Dir, panelPackage, version, sum, keptPackage(version))
}

// fetchVersion stores a version whose checksum is the one in the signed index. The bytes are checked after they were read,
// because the download belongs to apt's own user. base is the folder for it.
func fetchVersion(ctx context.Context, base, name, version, sum, target string) error {
	if len(sum) != sha256.Size*2 {
		return fmt.Errorf("the index has no checksum of version %s", version)
	}
	if checkSHA256(target, sum) == nil {
		return nil
	}
	folder, err := downloadFolder(base)
	if err != nil {
		return fmt.Errorf("prepare the download: %w", err)
	}
	defer func() { _ = os.RemoveAll(folder) }()
	if err := patiently(ctx, func() error { return downloadPackage(ctx, folder, name, version) }); err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(folder, name+"_*.deb"))
	if err != nil || len(files) != 1 {
		return errors.Join(err, fmt.Errorf("apt downloaded %d packages instead of version %s", len(files), version))
	}
	data, err := readDownload(files[0], maxPackage)
	if err != nil {
		return fmt.Errorf("read the package: %w", err)
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != sum {
		return fmt.Errorf("the checksum of version %s does not match the signed index", version)
	}
	return fsx.WriteFile(target, data, 0o644, 0)
}

// maxPackage is several times the size of the panel's package, and fits into the memory of the agent.
const maxPackage = 256 << 20

// readDownload trusts nothing about the file, because apt's own user could have put anything there.
func readDownload(file string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) // a pipe would wait for a writer
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", file)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("%s is larger than %d MB", file, limit>>20)
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

// downloadFolder belongs to apt's own user, so that apt downloads without root.
func downloadFolder(base string) (string, error) {
	const name = "download"
	apt, err := user.Lookup("_apt")
	if err != nil {
		return "", err
	}
	uid, err := strconv.Atoi(apt.Uid)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := errors.Join(root.RemoveAll(name), root.Mkdir(name, 0o700), root.Chown(name, uid, 0)); err != nil {
		return "", err
	}
	return filepath.Join(base, name), nil
}

func downloadPackage(ctx context.Context, folder, name, version string) error {
	args := append(slices.Clone(panelOnly), "download", "--", name+"="+version)
	_, err := exec.HostToEnd(ctx, exec.PackageUnit, exec.Cmd{Bin: exec.AptGet, Args: args, Dir: folder, Log: logLines(ctx), Env: aptEnv})
	return err
}

func (u *panelUpdate) install(ctx context.Context) error {
	if err := repairPackages(ctx); err != nil {
		return err
	}
	err := patiently(ctx, func() error { return u.replace(ctx) })
	if err != nil {
		return err
	}
	return u.checkNew(ctx)
}

// replace copies the database right before the package comes in, so that going back loses as little as possible. Once the old
// version isn't completely installed any more, the new one may have changed the database, and the copy must stay.
func (u *panelUpdate) replace(ctx context.Context) error {
	if version, err := installedPanel(ctx); err == nil && version == u.plan.From {
		schema, err := u.step(ctx, "backup")
		if err != nil {
			return errors.Join(errNotReplaced, fmt.Errorf("back up the database: %w", err))
		}
		u.plan.Schema = schema
		if err := savePlan(u.plan); err != nil {
			return errors.Join(errNotReplaced, err)
		}
		if err := checkSHA256(keptPackage(u.plan.To), u.plan.SHA256); err != nil {
			return errors.Join(errNotReplaced, err)
		}
	} else if u.plan.Schema == 0 {
		return errors.Join(errNotReplaced, err, fmt.Errorf("version %s is no longer the installed one", u.plan.From))
	}
	// A wait for the lock belongs to patiently, which takes a new copy after it.
	return aptGet(ctx, "-o", "DPkg::Lock::Timeout=0", "install", "--", keptPackage(u.plan.To))
}

// checkNew gives a security release a second chance when the new root agent works and only programs without privileges don't:
// a site that overloads the server must not get rid of the release that closes its hole.
func (u *panelUpdate) checkNew(ctx context.Context) error {
	progress(ctx, "Checking version %s", u.plan.To)
	_, err := u.step(ctx, "check", u.plan.To)
	if err == nil || interrupted(ctx, err) || !u.plan.Security || !u.agentWorks(ctx) {
		return err
	}
	progress(ctx, "Only the programs without privileges don't work: %v. Restarting them once", err)
	if err := systemctl(ctx, "reset-failed", "--", "bulwarkcp-api.service", "bulwarkcp-worker.service"); err != nil {
		return err
	}
	restarted := systemctl(ctx, "restart", "--", "bulwarkcp-api.service", "bulwarkcp-worker.service")
	if _, err = u.step(ctx, "check", u.plan.To); err != nil {
		u.plan.Blocked = u.agentWorks(ctx)
		return errors.Join(err, restarted)
	}
	return nil
}

func (u *panelUpdate) agentWorks(ctx context.Context) bool {
	_, err := u.step(ctx, "check-agent", u.plan.To)
	return err == nil
}

func (u *panelUpdate) rollback(ctx context.Context) (outcome string, err error) {
	progress(ctx, "Going back to %s", u.plan.From)
	for range rollbackTries {
		if err = u.goBack(ctx); err == nil {
			return panelupdate.RolledBack, nil
		}
		if interrupted(ctx, err) {
			return "", err
		}
		progress(ctx, "Going back failed: %v", err)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	u.plan.Reason += "\nGoing back failed: " + reason(err)
	return panelupdate.Broken, nil
}

// goBack can run again at any point.
func (u *panelUpdate) goBack(ctx context.Context) error {
	// Before the database, because this may start the new version once more.
	if err := repairPackages(ctx); err != nil {
		return err
	}
	if err := systemctl(ctx, "stop", "--", "bulwarkcp-api.service", "bulwarkcp-worker.service"); err != nil {
		return err
	}
	services := []string{"--", "bulwarkcp-agent.service", "bulwarkcp-api.service", "bulwarkcp-worker.service"}
	// Services that crashed too often would refuse to start.
	if err := systemctl(ctx, append([]string{"reset-failed"}, services...)...); err != nil {
		return err
	}
	if err := u.restoreDatabase(ctx); err != nil {
		return fmt.Errorf("restore the database: %w", err)
	}
	if version, err := installedPanel(ctx); err != nil || version != u.plan.From {
		if err := u.installKept(ctx); err != nil {
			return err
		}
	}
	if err := systemctl(ctx, append([]string{"start"}, services...)...); err != nil {
		return err
	}
	if _, err := u.step(ctx, "check", u.plan.From); err != nil {
		return err
	}
	if schema, err := u.step(ctx, "schema"); err != nil || schema != u.plan.Schema {
		return errors.Join(err, errors.New("the database has changed again"))
	}
	return nil
}

// restoreDatabase keeps what was changed since the backup, unless the new version has changed the schema.
func (u *panelUpdate) restoreDatabase(ctx context.Context) error {
	if !u.plan.Restore {
		schema, err := u.step(ctx, "schema")
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && schema == u.plan.Schema {
			return nil
		}
		u.plan.Restore = true
		if err := savePlan(u.plan); err != nil {
			return err
		}
	}
	progress(ctx, "Restoring the database from before the update")
	if _, err := u.step(ctx, "restore"); err != nil {
		return err
	}
	u.plan.Restore = false
	return savePlan(u.plan)
}

// step runs a part that needs the panel's database. It drops root first, because the panel's user controls that folder.
func (u *panelUpdate) step(ctx context.Context, name string, args ...string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var out strings.Builder
	_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Updater, Args: append([]string{"update-step", name}, args...), Stdout: &out})
	var failed *exec.Error
	if errors.As(err, &failed) {
		return 0, errors.New(strings.TrimPrefix(strings.TrimSpace(failed.Output), "bulwarkcp: "))
	}
	if err != nil || out.Len() == 0 {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(out.String()), 10, 64)
}

// repairPackages goes on after a failure: the package that can't be set up may be the one that is about to be replaced, and
// otherwise apt names the problem itself.
func repairPackages(ctx context.Context) error {
	err := packagesReady(ctx)
	if err == nil || interrupted(ctx, err) {
		return err
	}
	progress(ctx, "The repair did not work: %v", err)
	return nil
}

// installKept uses dpkg, because apt would download a version that the repository has, too, and refuses all work after a kill
// in the middle of unpacking. What the old version depends on is still installed.
func (u *panelUpdate) installKept(ctx context.Context) error {
	args := append(slices.Clone(dpkgOptions), "--install", keptPackage(u.plan.From))
	err := patiently(ctx, func() error {
		_, err := exec.HostToEnd(ctx, exec.PackageUnit, exec.Cmd{Bin: exec.Dpkg, Args: args, Log: logLines(ctx), Env: aptEnv})
		return err
	})
	if err != nil {
		return err
	}
	return repairPackages(ctx) // for other packages that the new version has brought along
}

func patientApt(ctx context.Context, args ...string) error {
	return patiently(ctx, func() error { return aptGet(ctx, args...) })
}

// patiently waits for other package work, such as security updates. Everyone looks first and starts then, so another one can
// still be faster; that says nothing about the new version.
func patiently(ctx context.Context, work func() error) (err error) {
	for range packageTries {
		if err = work(); !otherWasFaster(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(packagePause):
		}
	}
	return err
}

// dpkg: error: dpkg frontend lock was locked by another process with pid 7
// E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 7 (apt-get)
var heldLock = lazyre.New(`lock was locked by another process|Could not get lock /var/`)

func otherWasFaster(err error) bool {
	var failed *exec.Error
	return errors.As(err, &failed) && (failed.Name == "systemd-run" || heldLock.MatchString(failed.Output))
}
