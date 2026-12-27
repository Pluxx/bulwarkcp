package jobs

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

// The jobs of apps in containers. An app has one stack and one site, and all work on either of them shares the lock of the site.
//
// The rows of the app, its stack and its site always describe the release that is live. A new one is prepared from the arguments of its
// job, and becomes the truth in one transaction. Until then going back means: bring the server to what the database says.
const (
	AppCreate   = "app.create"
	AppSetUp    = "app.setup"    // only the site of a new app
	AppUpdate   = "app.update"   // another version of the source
	AppSettings = "app.settings" // other settings, or another image
	AppSource   = "app.source"   // settings that need a new build. ClaimJob starts one job at a time that builds
	AppActivate = "app.activate" // a release from before
	AppControl  = "app.control"
	AppDelete   = "app.delete"
	AppForget   = "app.forget" // a release that doesn't run
	appRecover  = "app.recover"

	releaseWorking = "working"
	releaseLive    = "live"
	releaseReady   = "ready"
	releaseFailed  = "failed"

	keptReleases       = 5
	keptFailedReleases = 10
)

func AppEnvLabel(siteID int64) string      { return fmt.Sprintf("app:%d:env", siteID) }
func AppRegistryLabel(siteID int64) string { return fmt.Sprintf("app:%d:registry", siteID) }
func AppDatabaseLabel(siteID int64) string { return fmt.Sprintf("app:%d:database", siteID) }

// NewAppPassword is for the database of an app. It is made once, because PostgreSQL reads it only while it sets up its files.
func NewAppPassword() string {
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// AppWanted are settings that go live together with a release.
type AppWanted struct {
	Config   apigen.AppConfig `json:"config"`
	Env      []ops.Env        `json:"env"`
	Registry string           `json:"registry"`
}

type AppReleaseArgs struct {
	SiteID int64 `json:"site_id"`
	// Wanted is nil for the settings that the app has.
	Wanted *AppWanted `json:"wanted,omitempty"`
	// Reuse takes the image of the live release: only settings change.
	Reuse bool `json:"reuse,omitempty"`
	// DeleteDatabase was confirmed by an administrator.
	DeleteDatabase bool  `json:"delete_database,omitempty"`
	Activate       int64 `json:"activate,omitempty"`
	LoadDump       bool  `json:"load_dump,omitempty"`
	// OwnEnv activates a release with its own variables. Without it the app keeps those that it has: a secret may have been changed since.
	OwnEnv bool `json:"own_env,omitempty"`
	// Fresh builds without the cache of earlier builds, because somebody asked for that.
	Fresh bool `json:"fresh,omitempty"`
	// Commit is what a push announced. It only serves to know the same push again.
	Commit      string `json:"commit,omitempty"`
	Certificate bool   `json:"certificate,omitempty"` // of a new app

	// Limits are new ones from the account of a customer. Everything else stays as the job finds it.
	Limits *apigen.Limits `json:"limits,omitempty"`

	// The rest is progress, for the next worker if this one is killed.
	Number  int64  `json:"number,omitempty"`
	Before  string `json:"before,omitempty"`  // state of the stack
	Touched bool   `json:"touched,omitempty"` // the new release may have changed the database
	Dump    int64  `json:"dump,omitempty"`    // number of the copy to go back to
	Tries   int    `json:"tries,omitempty"`
}

// PushedCommit is what the push behind an update announced, if it was one.
func PushedCommit(box *secrets.Box, job db.Job) (string, error) {
	var args AppReleaseArgs
	if err := box.OpenJSON(argsLabel, job.ArgsEnc, &args); err != nil {
		return "", fmt.Errorf("read job %d: %w", job.ID, err)
	}
	return args.Commit, nil
}

type AppControlArgs struct {
	SiteID int64  `json:"site_id"`
	Action string `json:"action"`
}

type AppDeleteArgs struct {
	SiteID int64 `json:"site_id"`
	Backup bool  `json:"backup,omitempty"`
}

type AppForgetArgs struct {
	SiteID int64 `json:"site_id"`
	Number int64 `json:"number"`
}

// AppSpec is a job on an app: it belongs to its site and to its stack.
func AppSpec(kind, title string, app db.App, args any) Spec {
	return Spec{Kind: kind, Title: title, Lock: SiteLock(app.SiteID), SiteID: &app.SiteID, StackID: &app.StackID, Args: args}
}

// lockOf gives the stack of an app the lock of its site. Two locks for one app would let a backup and an update run together.
func lockOf(ctx context.Context, q *db.Queries, s Spec) (string, error) {
	if s.StackID == nil || s.Lock != StackLock(*s.StackID) {
		return s.Lock, nil
	}
	app, err := q.AppOfStack(ctx, *s.StackID)
	if errors.Is(err, sql.ErrNoRows) {
		return s.Lock, nil
	}
	return SiteLock(app.SiteID), err
}

// appWork is an app while a job works on it.
type appWork struct {
	*Run
	site     db.Site
	app      db.App
	release  db.AppRelease // the live one
	stack    db.Stack
	config   apigen.AppConfig
	env      []ops.Env
	registry string
	password string // of the database
	ports    [2]int
	secrets  *appSecrets
}

// openApp returns a context whose progress hides the secrets of the app.
func openApp(ctx context.Context, r *Run, siteID int64) (context.Context, *appWork, error) {
	w := &appWork{Run: r, secrets: &appSecrets{}}
	if err := w.load(ctx, siteID); err != nil {
		return ctx, nil, err
	}
	known, err := AppSecrets(ctx, r.Store.Queries, r.Box, w.app)
	if err != nil {
		return ctx, nil, err
	}
	w.secrets.add(known...)
	return ops.WithLog(ctx, func(line string) { r.Printf("%s", w.secrets.hide(line)) }), w, nil
}

func (w *appWork) load(ctx context.Context, siteID int64) (err error) {
	if w.site, err = w.Store.GetSite(ctx, siteID); err != nil {
		return fmt.Errorf("load the site of the app: %w", err)
	}
	if w.app, err = w.Store.GetApp(ctx, siteID); err != nil {
		return fmt.Errorf("load the app of %s: %w", w.site.Name, err)
	}
	if w.stack, err = w.Store.GetStack(ctx, w.app.StackID); err != nil {
		return fmt.Errorf("load the stack of %s: %w", w.site.Name, err)
	}
	if w.app.Release > 0 {
		if w.release, err = w.Store.GetAppRelease(ctx, db.GetAppReleaseParams{SiteID: siteID, Number: w.app.Release}); err != nil {
			return fmt.Errorf("load the live release: %w", err)
		}
	}
	if err := json.Unmarshal([]byte(w.app.Config), &w.config); err != nil {
		return fmt.Errorf("read the settings of the app: %w", err)
	}
	if w.env, err = OpenAppEnv(w.Box, siteID, w.app.EnvEnc); err != nil {
		return err
	}
	if w.registry, err = OpenAppText(w.Box, AppRegistryLabel(siteID), w.app.RegistryEnc); err != nil {
		return err
	}
	if w.password, err = OpenAppText(w.Box, AppDatabaseLabel(siteID), w.app.DatabaseEnc); err != nil {
		return err
	}
	w.ports, err = appPorts(w.stack)
	return err
}

// OpenAppEnv returns the variables of an app or of one of its releases.
func OpenAppEnv(box *secrets.Box, siteID int64, sealed []byte) (env []ops.Env, err error) {
	if len(sealed) == 0 {
		return nil, nil
	}
	if err := box.OpenJSON(AppEnvLabel(siteID), sealed, &env); err != nil {
		return nil, fmt.Errorf("open the variables of the app: %w", err)
	}
	return env, nil
}

// OpenAppText is the other way of SealAppText.
func OpenAppText(box *secrets.Box, label string, sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	raw, err := box.Open(label, sealed)
	if err != nil {
		return "", fmt.Errorf("open a password of the app: %w", err)
	}
	return string(raw), nil
}

// SealAppText keeps an empty password out of the table.
func SealAppText(box *secrets.Box, label, text string) []byte {
	if text == "" {
		return nil
	}
	return box.Seal(label, []byte(text))
}

// appPorts are the two ports that belong to an app for good, one for each slot.
func appPorts(stack db.Stack) (ports [2]int, err error) {
	stored := StackPorts(stack.Ports)
	if len(stored) != len(ports) {
		return ports, fmt.Errorf("the app %s has %d ports in place of %d", stack.Name, len(stored), len(ports))
	}
	for i := range ports {
		ports[i] = stored[i].Port
	}
	return ports, nil
}

// AppPorts are the entries of stacks.ports for an app.
func AppPorts(ports [2]int, inside int) (string, error) {
	list := make([]StackPort, 0, len(ports))
	for _, port := range ports {
		list = append(list, StackPort{Port: port, ContainerPort: inside, Protocol: "tcp"})
	}
	return encodePorts(list)
}

func appVolumesKey(siteID int64) string { return fmt.Sprintf("app.volumes:%d", siteID) }

// AppVolumes are all that an app ever had: one that somebody takes out of the settings keeps its data until the app is deleted.
func AppVolumes(ctx context.Context, q *db.Queries, siteID int64) (names []string, err error) {
	raw, err := q.GetSetting(ctx, appVolumesKey(siteID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the volumes of the app: %w", err)
	}
	return names, json.Unmarshal([]byte(raw), &names)
}

func noteAppVolumes(ctx context.Context, q *db.Queries, siteID int64, volumes []apigen.AppVolume) error {
	names, err := AppVolumes(ctx, q, siteID)
	if err != nil {
		return err
	}
	known := len(names)
	for _, volume := range volumes {
		if !slices.Contains(names, volume.Name) {
			names = append(names, volume.Name)
		}
	}
	if len(names) == known {
		return nil
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return err
	}
	return q.SetSetting(ctx, db.SetSettingParams{Key: appVolumesKey(siteID), Value: string(raw)})
}

// StoreAppSettings changes an app whose containers don't run. The next release, or the next start, uses the settings.
func StoreAppSettings(ctx context.Context, q *db.Queries, box *secrets.Box, app db.App, wanted AppWanted) error {
	site, err := q.GetSite(ctx, app.SiteID)
	if err != nil {
		return fmt.Errorf("load the site of the app: %w", err)
	}
	stack, err := q.GetStack(ctx, app.StackID)
	if err != nil {
		return fmt.Errorf("load the stack of the app: %w", err)
	}
	row, version := db.SetAppConfigParams{DatabaseEnc: app.DatabaseEnc, SiteID: app.SiteID}, AppVersion{Image: 1, Slot: app.Slot, Config: wanted.Config, Env: wanted.Env}
	if app.Release > 0 {
		live, err := q.GetAppRelease(ctx, db.GetAppReleaseParams{SiteID: app.SiteID, Number: app.Release})
		if err != nil {
			return fmt.Errorf("load the live release: %w", err)
		}
		version.Image = live.ImageNumber
	}
	if wanted.Config.Database && len(row.DatabaseEnc) == 0 {
		row.DatabaseEnc = SealAppText(box, AppDatabaseLabel(app.SiteID), NewAppPassword())
	}
	config, err := json.Marshal(wanted.Config)
	if err != nil {
		return err
	}
	row.Config, row.RegistryEnc = string(config), SealAppText(box, AppRegistryLabel(app.SiteID), wanted.Registry)
	if row.EnvEnc, err = box.SealJSON(AppEnvLabel(app.SiteID), wanted.Env); err != nil {
		return err
	}
	plan := AppPlan{Name: stack.Name, Versions: []AppVersion{version}, Limits: wanted.Config.Limits, Volumes: wanted.Config.Volumes, Database: wanted.Config.Database}
	if plan.Password, err = OpenAppText(box, AppDatabaseLabel(app.SiteID), row.DatabaseEnc); err != nil {
		return err
	}
	if plan.Ports, err = appPorts(stack); err != nil {
		return err
	}
	if stack, err = AppStack(box, stack, plan); err != nil {
		return err
	}
	siteConfig, err := AppSiteConfig(site, wanted.Config)
	if err != nil {
		return err
	}
	var old apigen.AppConfig
	if err := json.Unmarshal([]byte(app.Config), &old); err != nil {
		return fmt.Errorf("read the settings of the app: %w", err)
	}
	if old.Database && !wanted.Config.Database && app.DatabaseReady != 0 { // the API has asked for a confirmation
		if err := q.SetAppDatabaseDoomed(ctx, db.SetAppDatabaseDoomedParams{DatabaseDoomed: 1, SiteID: app.SiteID}); err != nil {
			return fmt.Errorf("note that the database is to be deleted: %w", err)
		}
	}
	return errors.Join(q.SetAppConfig(ctx, row), StoreStack(ctx, q, box, stack), StoreSiteConfig(ctx, q, box, site.ID, siteConfig))
}

// SameAppSource: only then the image that runs can be used again.
func SameAppSource(a, b apigen.AppConfig) bool {
	return a.Source == b.Source && a.Image == b.Image && a.Folder == b.Folder && a.Dockerfile == b.Dockerfile && a.Package == b.Package
}

// SameRegistry says whether the password for one app config may be sent for the other.
func SameRegistry(a, b apigen.AppConfig) bool {
	return a.RegistryUser == b.RegistryUser && registryHost(a.Image) == registryHost(b.Image)
}

// registryHost is where an image comes from. Docker Hub has no name of its own in it.
func registryHost(image string) string {
	first, _, found := strings.Cut(image, "/")
	if !found || first != "localhost" && !strings.ContainsAny(first, ".:") {
		return ""
	}
	return first
}

// WithLimits never goes below what the app needs to run at all.
func WithLimits(c apigen.AppConfig, limits apigen.Limits) apigen.AppConfig {
	least := LeastAppLimits(c.Database)
	c.Limits = apigen.Limits{MemoryMb: max(limits.MemoryMb, least.MemoryMB), CPUPercent: max(limits.CPUPercent, least.CPUPercent), Tasks: max(limits.Tasks, least.Tasks)}
	return c
}

// AppSecrets are the secret values of an app and of all its releases.
func AppSecrets(ctx context.Context, q *db.Queries, box *secrets.Box, app db.App) ([]string, error) {
	sealed := [][]byte{app.EnvEnc}
	releases, err := q.ListAppReleases(ctx, app.SiteID)
	if err != nil {
		return nil, fmt.Errorf("list the releases of the app: %w", err)
	}
	for _, release := range releases {
		sealed = append(sealed, release.EnvEnc)
	}
	var values []string
	for _, raw := range sealed {
		env, err := OpenAppEnv(box, app.SiteID, raw)
		if err != nil {
			return nil, err
		}
		for _, e := range env {
			values = append(values, e.Value)
		}
	}
	registry, err1 := OpenAppText(box, AppRegistryLabel(app.SiteID), app.RegistryEnc)
	password, err2 := OpenAppText(box, AppDatabaseLabel(app.SiteID), app.DatabaseEnc)
	return append(values, registry, password), errors.Join(err1, err2)
}

// AppScrubber hides the secrets of an app in its log.
func AppScrubber(ctx context.Context, q *db.Queries, box *secrets.Box, app db.App) (func(string) string, error) {
	values, err := AppSecrets(ctx, q, box, app)
	if err != nil {
		return nil, err
	}
	return maskValues(values, shortestMask), nil
}

func (w *appWork) errorf(format string, args ...any) error {
	return errors.New(w.secrets.hide(fmt.Sprintf(format, args...)))
}

// hidden is for an error on its way out of a job.
func (w *appWork) hidden(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(w.secrets.hide(err.Error()))
}

func (w *appWork) live() AppVersion {
	return AppVersion{Image: w.release.ImageNumber, Slot: w.app.Slot, Config: w.config, Env: w.env}
}

// apply gives the server a version of the stack. base has the limits, volumes and the database. Without versions only the database runs.
func (w *appWork) apply(ctx context.Context, base apigen.AppConfig, start bool, versions ...AppVersion) error {
	in, err := w.plan(base, versions...).Render(start)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, reapplyTimeout)
	defer cancel()
	_, err = w.Agent.StackApply(ctx, in)
	return err
}

func (w *appWork) plan(base apigen.AppConfig, versions ...AppVersion) AppPlan {
	return AppPlan{Name: w.stack.Name, Ports: w.ports, Versions: versions, Limits: base.Limits, Volumes: base.Volumes, Database: base.Database, Password: w.password}
}

func (w *appWork) control(ctx context.Context, action string) error {
	ctx, cancel := context.WithTimeout(ctx, reapplyTimeout)
	defer cancel()
	_, err := w.Agent.StackControl(ctx, ops.StackControlIn{Name: w.stack.Name, Action: action})
	return err
}

// command runs one of the app's own commands in a container of its own. The command isn't printed: people put passwords into them.
func (w *appWork) command(ctx context.Context, what string, slot int64, command []string) error {
	w.Printf("Running the command for %s", what)
	out, err := w.Agent.StackRun(ctx, ops.StackRunIn{Name: w.stack.Name, Service: AppService(slot), Command: command, Minutes: appCommandMinutes})
	if err != nil {
		return fmt.Errorf("the command for %s failed: %w", what, err)
	}
	for _, line := range out.Lines {
		w.Printf("%s", w.secrets.hide(line))
	}
	if out.ExitCode != 0 {
		return fmt.Errorf("the command for %s ended with exit code %d; the log of the job has its output", what, out.ExitCode)
	}
	return nil
}

const appCommandMinutes = 55

// Replaced in tests.
var (
	appDatabaseWait = 3 * time.Minute
	appHealthWait   = 90 * time.Second
	appPause        = time.Second
	appDrain        = 5 * time.Second
)

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// waitForDatabase notes the first time that it is healthy. From then on nothing empties it by itself.
func (w *appWork) waitForDatabase(ctx context.Context) error {
	deadline := time.Now().Add(appDatabaseWait)
	for {
		out, err := w.Agent.StackStatus(ctx, ops.StackStatusIn{Name: w.stack.Name})
		if err != nil {
			return fmt.Errorf("look at the database: %w", err)
		}
		if slices.ContainsFunc(out.Containers, func(c ops.Container) bool {
			return c.Name == w.stack.Name+"-"+AppDatabase+"-1" && strings.Contains(c.Status, "(healthy)")
		}) {
			return w.databaseWorks(ctx)
		}
		if time.Now().After(deadline) {
			return errors.New("the database did not start in time; the log of the app says why")
		}
		if err := pause(ctx, appPause); err != nil {
			return err
		}
	}
}

func (w *appWork) databaseWorks(ctx context.Context) error {
	if w.app.DatabaseReady != 0 {
		return nil
	}
	if err := w.Store.SetAppDatabaseReady(context.WithoutCancel(ctx), db.SetAppDatabaseReadyParams{DatabaseReady: 1, SiteID: w.site.ID}); err != nil {
		return fmt.Errorf("note that the database works: %w", err)
	}
	w.app.DatabaseReady = 1
	return nil
}

// startDatabase runs PostgreSQL alone. One that was never healthy may have been cut off while it set up its files, and would skip that
// from then on. It starts with an empty folder, and so does one that follows a database whose deletion was confirmed.
func (w *appWork) startDatabase(ctx context.Context, base apigen.AppConfig) error {
	w.Printf("Starting the database")
	unusable := w.app.DatabaseReady == 0 || w.app.DatabaseDoomed != 0
	if unusable && (w.app.Release == 0 || !w.config.Database) { // never that of a live release, whatever the marks say
		if err := w.noteDatabaseGone(ctx); err != nil {
			return err
		}
		if err := w.apply(ctx, base, false); err != nil {
			return err
		}
		if err := w.emptyDatabase(ctx); err != nil {
			return err
		}
		if err := w.noteDeletionOver(ctx); err != nil {
			return err
		}
	}
	if err := w.apply(ctx, base, true); err != nil {
		return err
	}
	return w.waitForDatabase(ctx)
}

// noteDatabaseGone comes before the files go: half of them are no database to start.
func (w *appWork) noteDatabaseGone(ctx context.Context) error {
	if w.app.DatabaseReady == 0 {
		return nil
	}
	if err := w.Store.SetAppDatabaseReady(context.WithoutCancel(ctx), db.SetAppDatabaseReadyParams{SiteID: w.site.ID}); err != nil {
		return fmt.Errorf("note that the database is deleted: %w", err)
	}
	w.app.DatabaseReady = 0
	return nil
}

func (w *appWork) noteDeletionOver(ctx context.Context) error {
	if w.app.DatabaseDoomed == 0 {
		return nil
	}
	if err := w.Store.SetAppDatabaseDoomed(context.WithoutCancel(ctx), db.SetAppDatabaseDoomedParams{SiteID: w.site.ID}); err != nil {
		return fmt.Errorf("note that the deletion of the database is over: %w", err)
	}
	w.app.DatabaseDoomed = 0
	return nil
}

// emptyDatabase needs a Compose file with the service on the server. Nothing may run meanwhile, or PostgreSQL would write into the folder.
func (w *appWork) emptyDatabase(ctx context.Context) error {
	if err := w.control(ctx, "stop"); err != nil {
		return err
	}
	return w.removeDatabaseFiles(ctx)
}

// removeDatabaseFiles runs in the image of PostgreSQL, and the server doesn't fetch that by itself. It isn't there before the first start, and
// goes with the old releases once no container uses it. Without the registry one that is there must do, so the run decides.
func (w *appWork) removeDatabaseFiles(ctx context.Context) error {
	pulled := w.control(ctx, "pull")
	if pulled != nil {
		pulled = fmt.Errorf("get the image of the database: %w", pulled)
	}
	out, err := w.Agent.StackRun(ctx, ops.StackRunIn{Name: w.stack.Name, Service: AppDatabase, Command: []string{"rm", "-rf", "--", databaseData}, Minutes: 10})
	if err != nil {
		return errors.Join(fmt.Errorf("empty the folder of the database: %w", err), pulled)
	}
	if out.ExitCode != 0 {
		for _, line := range out.Lines {
			w.Printf("%s", w.secrets.hide(line))
		}
		return errors.Join(fmt.Errorf("empty the folder of the database: exit code %d", out.ExitCode), pulled)
	}
	return nil
}

// settle stores the state of the stack and gives nginx what belongs to it: the app, or the maintenance page.
func (w *appWork) settle(ctx context.Context, state, lastError string) error {
	if err := SetStackState(ctx, w.Deps, w.stack.ID, state, lastError); err != nil {
		return err
	}
	if err := ApplySite(ctx, w.Run, w.site.ID); err != nil {
		return fmt.Errorf("the site could not be switched: %w", err)
	}
	return nil
}

func (w *appWork) noteResult(ctx context.Context, number int64, imageID, failure string) {
	detail, err := json.Marshal(map[string]any{"release": number, "image_id": imageID, "error": failure})
	if err == nil {
		err = w.Store.AddAudit(ctx, db.AddAuditParams{
			At: time.Now().Unix(), ActorType: "system", Actor: "system", Action: "app-release", Target: w.site.Name, SiteID: &w.site.ID, Detail: string(detail), Ok: flagOf(failure == ""),
		})
	}
	if err != nil {
		w.Log.Error("audit of a release", "app", w.site.Name, "error", err)
	}
}
