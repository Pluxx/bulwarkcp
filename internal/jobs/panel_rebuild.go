package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	panelRebuild       = "panel.rebuild"
	interruptedRebuild = "The panel restarted during this. Start the setup again to repeat it."
	// settingRebuild holds what the states in the database don't say any more, see rebuildNotes.
	settingRebuild = "rebuild"
)

// The kinds and states of rebuild_items.
const (
	rebuildComponent = "component"
	rebuildSite      = "site"
	rebuildStack     = "stack"

	RebuildWaiting = "waiting"
	RebuildRunning = "running"
	RebuildDone    = "done"
	RebuildFailed  = "failed"
	RebuildSkipped = "skipped" // set up, but there was no data for it
)

// rebuildNotes is how things were on the other server.
type rebuildNotes struct {
	Suspended     []string            `json:"suspended"` // sites
	Running       []string            `json:"running"`   // stacks
	Hosts         map[string]string   `json:"hosts"`     // of the snapshots, for each "kind name"
	PHPExtensions map[string][]string `json:"php_extensions"`
}

func readRebuildNotes(ctx context.Context, st *store.Store) (n rebuildNotes, err error) {
	raw, err := st.Setting(ctx, settingRebuild)
	if err != nil || raw == "" {
		return n, err
	}
	return n, json.Unmarshal([]byte(raw), &n)
}

func PanelRebuildSpec() Spec {
	return Spec{Kind: panelRebuild, Title: "Set up the server again", Lock: SystemLock, Args: struct{}{}}
}

// RebuildUnderWay is true from the request until the job has ended.
func RebuildUnderWay(ctx context.Context, q *db.Queries) (bool, error) {
	n, err := q.CountOpenJobsOfKind(ctx, panelRebuild)
	return n > 0, err
}

// HalfSetUp is true while a backup of the site would have only what the panel made here, and not the data.
func HalfSetUp(ctx context.Context, q *db.Queries, site string) (bool, error) {
	return openItem(ctx, q, rebuildSite, site)
}

func HalfSetUpStack(ctx context.Context, q *db.Queries, stack string) (bool, error) {
	return openItem(ctx, q, rebuildStack, stack)
}

func openItem(ctx context.Context, q *db.Queries, kind, name string) (bool, error) {
	n, err := q.CountOpenRebuildItems(ctx, db.CountOpenRebuildItemsParams{Kind: kind, Name: name})
	return n > 0, err
}

// EndRebuild forgets the list. From then on the nightly backups count what is there now.
func EndRebuild(ctx context.Context, q *db.Queries) error {
	return errors.Join(q.DeleteRebuildItems(ctx), q.DeleteSetting(ctx, settingRebuild))
}

// noData says why something is set up without its files.
type noData string

func (e noData) Error() string { return string(e) }

// remark is for something that is set up, but not without a doubt that people have to know of.
type remark string

func (e remark) Error() string { return string(e) }

// rebuildPanel does one after the other, and a failure of one doesn't stop the rest.
func rebuildPanel(ctx context.Context, r *Run, _ struct{}) error {
	items, err := r.Store.ListRebuildItems(ctx)
	if err != nil {
		return err
	}
	notes, err := readRebuildNotes(ctx, r.Store)
	if err != nil {
		return err
	}
	items = slices.DeleteFunc(items, func(i db.RebuildItem) bool { return i.State != RebuildWaiting })
	failed := 0
	for i, item := range items {
		r.Printf("[%d/%d] %s %s", i+1, len(items), item.Kind, item.Name)
		if err := rebuildOne(ctx, r, item, notes); err != nil {
			failed++
			r.Printf("%s %s: %v", item.Kind, item.Name, err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d could not be set up. The list says why; start again to repeat only those", failed, len(items))
	}
	r.Result = fmt.Sprintf("%d set up", len(items))
	return shellKeysChanged(ctx, r)
}

// rebuildOne returns an error only for a failure, not for missing data.
func rebuildOne(ctx context.Context, r *Run, item db.RebuildItem, notes rebuildNotes) error {
	if err := setRebuildState(ctx, r, item.ID, RebuildRunning, ""); err != nil {
		return err
	}
	var err error
	switch item.Kind {
	case rebuildComponent:
		err = rebuildTheComponent(ctx, r, item.Name, notes)
	case rebuildSite:
		err = rebuildTheSite(ctx, r, item.Name, notes)
	case rebuildStack:
		err = rebuildTheStack(ctx, r, item.Name, notes)
	default:
		err = fmt.Errorf("unknown kind %q", item.Kind)
	}
	clean := context.WithoutCancel(ctx)
	var without noData
	var doubt remark
	switch {
	case err == nil:
		return setRebuildState(clean, r, item.ID, RebuildDone, "")
	case errors.As(err, &doubt):
		r.Printf("%v", err)
		return setRebuildState(clean, r, item.ID, RebuildDone, err.Error())
	case errors.As(err, &without):
		r.Printf("%v", err)
		return setRebuildState(clean, r, item.ID, RebuildSkipped, err.Error())
	}
	err = why(ctx, err)
	return errors.Join(err, setRebuildState(clean, r, item.ID, RebuildFailed, sentence(err)))
}

func sentence(err error) string {
	text := strings.TrimSpace(err.Error())
	if text == "" {
		return "It failed without saying why."
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func setRebuildState(ctx context.Context, r *Run, id int64, state, reason string) error {
	if err := r.Store.SetRebuildItem(ctx, db.SetRebuildItemParams{State: state, Error: reason, ID: id}); err != nil {
		return fmt.Errorf("store the state: %w", err)
	}
	return events.Publish(ctx, r.Store, events.Event{Type: "system", AdminOnly: true, Data: map[string]any{"rebuild": true}})
}

func rebuildTheComponent(ctx context.Context, r *Run, name string, notes rebuildNotes) error {
	if _, err := r.Agent.ComponentInstall(ctx, ops.ComponentInstallIn{Component: name}); err != nil {
		return err
	}
	if (name == "mariadb" || name == "postgresql") && features.Enabled(ctx, r.Store, "databases") {
		if _, err := r.Agent.DBPower(ctx, ops.DBPowerIn{On: true}); err != nil {
			return fmt.Errorf("start the database servers: %w", err)
		}
	}
	version, ok := strings.CutPrefix(name, "php")
	if !ok || len(notes.PHPExtensions[version]) == 0 {
		return nil
	}
	return rebuildExtensions(ctx, r, version, notes.PHPExtensions[version])
}

func rebuildExtensions(ctx context.Context, r *Run, version string, names []string) error {
	list, err := r.Agent.PHPExtensions(ctx, ops.PHPExtensionsIn{PHP: version})
	if err != nil {
		return err
	}
	var problems []error
	for _, name := range names {
		if slices.ContainsFunc(list.Extensions, func(e ops.PHPExtension) bool { return e.Name == name && e.Installed }) {
			continue
		}
		if _, err := r.Agent.PHPExtension(ctx, ops.PHPExtensionIn{PHP: version, Name: name, Installed: true}); err != nil {
			problems = append(problems, fmt.Errorf("extension %s: %w", name, err))
		}
	}
	return errors.Join(problems...)
}

// waitUntilAlone lets a job end that was running before the item was marked. ClaimJob starts no other meanwhile.
func waitUntilAlone(ctx context.Context, open func(context.Context) ([]db.Job, error)) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		jobs, err := open(ctx)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(jobs, func(j db.Job) bool { return j.State == "running" }) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func rebuildTheSite(ctx context.Context, r *Run, name string, notes rebuildNotes) error {
	site, err := siteNamed(ctx, r, name)
	if err != nil {
		return err
	}
	if err := waitUntilAlone(ctx, func(ctx context.Context) ([]db.Job, error) { return r.Store.OpenJobsOfSite(ctx, &site.ID) }); err != nil {
		return err
	}
	if err := rebuildCertificate(ctx, r, site); err != nil {
		return fmt.Errorf("certificate: %w", err)
	}
	if slices.Contains(notes.Suspended, name) { // it must not come online for a moment
		if err := r.Store.SetSiteState(ctx, db.SetSiteStateParams{State: "suspended", ID: site.ID}); err != nil {
			return err
		}
	}
	r.Printf("Applying the settings")
	if err := ApplySite(ctx, r, site.ID); err != nil {
		failSite(context.WithoutCancel(ctx), r.Deps, site.ID, err)
		return err
	}
	if site, err = r.Store.GetSite(ctx, site.ID); err != nil {
		return err
	}
	databases, err := rebuildDatabases(ctx, r, site)
	if err != nil {
		return err
	}
	from, err := notes.source(ctx, r.Store, rebuildSite, name)
	if err != nil {
		return err
	}
	data := rebuildFiles(ctx, r, site, databases, from)
	var without noData
	var doubt remark
	if data != nil && !errors.As(data, &without) && !errors.As(data, &doubt) {
		return data // its scheduled commands must not work on half of the data
	}
	if err := bringBack(ctx, r, site); err != nil {
		return fmt.Errorf("the site is back, but not all of its keys and scheduled commands: %w", err)
	}
	return data
}

func siteNamed(ctx context.Context, r *Run, name string) (db.Site, error) {
	sites, err := r.Store.ListSites(ctx)
	if err != nil {
		return db.Site{}, err
	}
	i := slices.IndexFunc(sites, func(s db.Site) bool { return s.Name == name })
	if i < 0 || sites[i].State == "trashed" {
		return db.Site{}, errors.New("the site was deleted meanwhile")
	}
	return sites[i], nil
}

func rebuildCertificate(ctx context.Context, r *Run, site db.Site) error {
	if site.CertificateID == nil {
		return nil
	}
	cert, err := r.Store.GetCertificate(ctx, *site.CertificateID)
	if err != nil || cert.NotAfter == 0 { // never issued
		return err
	}
	if cert.ChainPem != "" && len(cert.KeyEnc) > 0 { // also one that has run out: a new one replaces it as always, and the clock may be wrong
		return install(ctx, r, &cert)
	}
	r.Printf("The backup lacks the files of the certificate %s. The site works without HTTPS until you request a new one under Certificates", cert.Name)
	return r.Store.DropLostCertificate(ctx, db.DropLostCertificateParams{
		LastError: "The backup lacked its files. Request it again when the domain leads here.", ID: cert.ID,
	})
}

// rebuildDatabases makes them with the names and passwords that the site's own settings have.
func rebuildDatabases(ctx context.Context, r *Run, site db.Site) ([]db.Database, error) {
	rows, err := r.Store.DatabasesOfSite(ctx, &site.ID)
	if err != nil {
		return nil, err
	}
	for i, d := range rows {
		if err := rebuildDatabase(ctx, r, d); err != nil {
			return nil, fmt.Errorf("database %s: %w", d.Name, err)
		}
		rows[i].State = DatabaseActive
	}
	return rows, nil
}

func rebuildDatabase(ctx context.Context, r *Run, d db.Database) error {
	there, err := onServer(ctx, r, d)
	if err != nil || there && d.State == DatabaseActive {
		return err
	}
	// Only the panel sets this state, right before it creates one. In any other it belongs to somebody else.
	ours := d.State == DatabaseFailed || d.State == DatabaseCreating
	if there && !ours {
		return errors.New("this server already has one of this name that doesn't belong to the site. Rename or remove it, then start again")
	}
	password, err := DatabasePassword(r.Box, d)
	if err != nil {
		return err
	}
	r.Printf("Creating database %s", d.Name)
	if err := setDatabaseState(ctx, r, d, DatabaseCreating); err != nil {
		return err
	}
	if ours {
		if _, err = r.Agent.DBDrop(ctx, ops.DBDropIn{Engine: d.Engine, Name: d.Name, User: d.Username}); ops.ErrorCode(err) == "not_found" {
			err = nil // the next call says what is missing
		}
	}
	if err == nil {
		_, err = r.Agent.DBCreate(ctx, ops.DBCreateIn{Engine: d.Engine, Name: d.Name, User: d.Username, Password: password})
	}
	clean := context.WithoutCancel(ctx)
	if err == nil {
		return setDatabaseState(clean, r, d, DatabaseActive)
	}
	state := DatabaseFailed
	if slices.Contains([]string{"conflict", "not_found", "invalid"}, ops.ErrorCode(err)) { // refused before anything was created
		state = DatabasePending
	}
	return errors.Join(err, setDatabaseState(clean, r, d, state))
}

// newestBackup looks at both places. doubt names a place without a backup, or one that can't be read: it may have had a newer one.
func newestBackup(ctx context.Context, r *Run, site db.Site, from rebuildSource) (place *BackupPlace, backup SavedBackup, doubt, err error) {
	type placed struct {
		SavedBackup
		place *BackupPlace
	}
	host := func(b SavedBackup) string {
		if b.Zip != nil { // the panel knows only its own files
			return from.from
		}
		return b.Host
	}
	var problems []error
	var all []placed
	for _, name := range []string{FirstPlace, SecondPlace} {
		plan, place, err := OpenBackup(ctx, r.Store.Queries, r.Box, site.ID, name)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		var list []SavedBackup
		if err == nil {
			list, err = place.List(ctx, r.Deps, site, plan.Format)
		}
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if _, ok := newest(from, list, host); !ok { // none, or only those of this panel itself, which have nothing worth restoring yet
			problems = append(problems, noBackupThere(place.Target))
		}
		for _, b := range list {
			all = append(all, placed{b, place})
		}
	}
	slices.SortStableFunc(all, func(a, b placed) int { return b.at().Compare(a.at()) })
	if found, ok := newest(from, all, func(b placed) string { return host(b.SavedBackup) }); ok {
		return found.place, found.SavedBackup, errors.Join(problems...), nil
	}
	if len(problems) == 0 {
		return nil, backup, nil, noData("Set up without its files and data: the site has no backup plan.")
	}
	return nil, backup, nil, errors.Join(problems...)
}

// noBackupThere says it differently for backups that stayed on the other server. Whole sentences, because they are translated.
func noBackupThere(target db.BackupTarget) error {
	if name, ok := strings.CutPrefix(target.Repository, "local:"); ok {
		return fmt.Errorf("the target %s has no backup of it. Backups on the old server itself have to be copied to /var/lib/bulwarkcp-backups/%s here", target.Name, name)
	}
	return fmt.Errorf("the target %s has no backup of it", target.Name)
}

// rebuildFiles brings back the newest backup. There is no safety copy: what is there now is only what the panel has just made.
func rebuildFiles(ctx context.Context, r *Run, site db.Site, databases []db.Database, from rebuildSource) error {
	if err := installRestic(ctx, r); err != nil {
		return err
	}
	place, backup, doubt, err := newestBackup(ctx, r, site, from)
	if err != nil {
		return err
	}
	r.Printf("Restoring the backup of %s", backup.Time)
	if backup.Zip != nil {
		defer dropZips(ctx, r, site.Name)
	}
	var dumps []databaseDump
	if len(databases) > 0 {
		defer dropCopy(ctx, r, site.Name, copyFolder(backup.ID))
		if err := restoreFiles(ctx, r, site, place, backup, false, true, ""); err != nil {
			return fmt.Errorf("fetch the database dumps: %w", err)
		}
		if dumps, err = dumpsIn(ctx, r, site, backup.ID, databases); err != nil {
			return err
		}
	}
	if err := overwriteWith(ctx, r, site, place, backup, dumps); err != nil || doubt == nil {
		return err
	}
	return remark(fmt.Sprintf("Set up from the backup of %s. There may be a newer one: %v", backup.at().In(clock.Zone()).Format("2006-01-02 15:04"), doubt))
}

func overwriteWith(ctx context.Context, r *Run, site db.Site, place *BackupPlace, backup SavedBackup, dumps []databaseDump) error {
	applied, err := replaceFiles(ctx, r, site, place, backup)
	if err := errors.Join(err, applied); err != nil {
		return fmt.Errorf("restore the files: %w", err)
	}
	for _, d := range dumps {
		if err := loadDump(ctx, r, d.Database, site.Name, "app/"+copyFolder(backup.ID)+"/"+d.file); err != nil {
			return fmt.Errorf("restore the database %s: %w", d.Name, err)
		}
	}
	if site.State != "active" {
		return nil
	}
	if _, err := r.Agent.SiteRestart(ctx, ops.SiteRestartIn{Name: site.Name}); err != nil {
		return fmt.Errorf("the files and data are back, but the site did not start: %w", err)
	}
	return nil
}

// dumpsIn finds the dump of each database in an unpacked backup. The panel knows only those made before its own backup, so for the
// others the name of the file decides.
func dumpsIn(ctx context.Context, r *Run, site db.Site, id string, databases []db.Database) ([]databaseDump, error) {
	notes, err := readNotes(ctx, r.Store, site.ID)
	if err != nil {
		return nil, err
	}
	folder := copyFolder(id) + "/backups"
	list, err := r.Agent.FileList(ctx, ops.FileListIn{Site: site.Name, Path: folder})
	if err != nil {
		return nil, fmt.Errorf("look for the database dumps: %w", err)
	}
	var found []databaseDump
	for _, d := range databases {
		file := notes.Dumps[id][dumpKey(d)]
		if file == "" {
			file = newestDump(list.Entries, d.Name)
		}
		if file == "" {
			return nil, fmt.Errorf("the backup has no dump of the database %s, so nothing was restored. Restore the files under Backups and import the database by hand", d.Name)
		}
		found = append(found, databaseDump{d, file})
	}
	return found, nil
}

const dumpTime = "20060102T150405Z"

// newestDump returns the path below the site's folder. The agent names dumps after the database and the time.
func newestDump(files []ops.FileEntry, database string) string {
	newest, at := "", time.Time{}
	for _, f := range files {
		rest, ok := strings.CutPrefix(f.Name, database+"-")
		if !ok || f.Dir || f.Link {
			continue
		}
		stamp, ok := strings.CutSuffix(rest, ".sql.gz")
		made, err := time.Parse(dumpTime, stamp)
		if ok && err == nil && made.After(at) {
			newest, at = "backups/"+f.Name, made
		}
	}
	return newest
}

func rebuildTheStack(ctx context.Context, r *Run, name string, notes rebuildNotes) error {
	if !features.Enabled(ctx, r.Store, "docker") {
		return errors.New("docker is switched off. Switch it on under Settings, Features, then start again")
	}
	stacks, err := r.Store.ListStacks(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(stacks, func(s db.Stack) bool { return s.Name == name })
	if i < 0 || stacks[i].State == StackDeleting {
		return errors.New("the stack was deleted meanwhile")
	}
	stack := stacks[i]
	if err := waitUntilAlone(ctx, func(ctx context.Context) ([]db.Job, error) { return r.Store.OpenJobsOfStack(ctx, &stack.ID) }); err != nil {
		return err
	}
	stack.State = StackStopped
	if slices.Contains(notes.Running, name) {
		stack.State = StackActive
	}
	ctx, c, err := newStackChange(ctx, r, stack, stack)
	if err != nil {
		return err
	}
	from, err := notes.source(ctx, r.Store, rebuildStack, name)
	if err != nil {
		return err
	}
	err = c.rebuild(ctx, from)
	var without noData
	if err == nil || errors.As(err, &without) {
		return err
	}
	err = errors.New(c.scrub(why(ctx, err).Error()))
	return errors.Join(err, SetStackState(context.WithoutCancel(ctx), r.Deps, stack.ID, StackFailed, sentence(err)))
}

func (c *stackChange) rebuild(ctx context.Context, from rebuildSource) error {
	c.Printf("Applying the settings")
	if err := agentApply(ctx, c.Run, c.next, false); err != nil {
		return err
	}
	data := c.rebuildData(ctx, from)
	var without noData
	if data != nil && !errors.As(data, &without) {
		return data
	}
	if err := rebuildAppImage(ctx, c.Run, c.before); err != nil {
		return err
	}
	if c.starts() {
		if err := c.start(ctx); err != nil {
			return err
		}
	}
	return errors.Join(c.finish(ctx), data)
}

func (c *stackChange) rebuildData(ctx context.Context, from rebuildSource) (err error) {
	c.place, err = OpenStackPlace(ctx, c.Store.Queries, c.Box, c.before.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return noData("Set up without its data: the stack has no backup plan.")
	}
	if err != nil {
		return err
	}
	if err := installRestic(ctx, c.Run); err != nil {
		return err
	}
	list, err := c.place.Snapshots(ctx, c.Deps, c.before)
	if err != nil {
		return err
	}
	found, ok := newest(from, list, func(s StackSnapshot) string { return s.Host })
	if !ok {
		return noBackupThere(c.place.Target)
	}
	c.Printf("Restoring the backup of %s", found.Time)
	return c.load(ctx, found.ID)
}

func init() { Handle(panelRebuild, rebuildPanel) }
