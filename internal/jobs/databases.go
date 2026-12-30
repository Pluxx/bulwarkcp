package jobs

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

// States of a database. A pending one was never sent to the agent, so nothing on the server belongs to it.
const (
	DatabasePending  = "pending"
	DatabaseCreating = "creating"
	DatabaseActive   = "active"
	DatabaseFailed   = "failed"
)

type DatabaseArgs struct {
	DatabaseID int64  `json:"database_id"`
	Path       string `json:"path,omitempty"`     // of the dump to import
	Password   string `json:"password,omitempty"` // the new one
}

// ErrDatabaseName means that the name is taken. It must be unique across engines, because dumps are named after it.
var ErrDatabaseName = errors.New("a database with this name exists already")

// DatabaseLabel binds a sealed password to its database.
func DatabaseLabel(engine, name string) string {
	return "databases:" + engine + "/" + name + ":password"
}

// AddDatabase stores a new database with a generated password. Its user has the same name. Run it in a transaction.
func AddDatabase(ctx context.Context, q *db.Queries, box *secrets.Box, siteID int64, engine, name string) (db.Database, error) {
	if name == validate.TrialDatabase { // a check of backups would remove it
		return db.Database{}, ErrDatabaseName
	}
	if n, err := q.CountDatabasesNamed(ctx, name); err != nil {
		return db.Database{}, err
	} else if n > 0 {
		return db.Database{}, ErrDatabaseName
	}
	return q.CreateDatabase(ctx, db.CreateDatabaseParams{
		SiteID: &siteID, Engine: engine, Name: name, Username: name,
		PasswordEnc: box.Seal(DatabaseLabel(engine, name), []byte(secrets.Token())), CreatedAt: time.Now().Unix(),
	})
}

// DatabasePassword opens the stored password.
func DatabasePassword(box *secrets.Box, d db.Database) (string, error) {
	raw, err := box.Open(DatabaseLabel(d.Engine, d.Name), d.PasswordEnc)
	return string(raw), err
}

func publishDatabase(ctx context.Context, s *store.Store, d db.Database, state string) error {
	return events.Publish(ctx, s, events.Event{Type: "database", SiteID: d.SiteID, AdminOnly: d.SiteID == nil, Data: map[string]any{"id": d.ID, "state": state}})
}

func setDatabaseState(ctx context.Context, r *Run, d db.Database, state string) error {
	if err := r.Store.SetDatabaseState(ctx, db.SetDatabaseStateParams{State: state, ID: d.ID}); err != nil {
		return err
	}
	return publishDatabase(ctx, r.Store, d, state)
}

func deleteDatabaseRow(ctx context.Context, r *Run, d db.Database) error {
	if err := r.Store.DeleteDatabase(ctx, d.ID); err != nil {
		return err
	}
	return publishDatabase(ctx, r.Store, d, "deleted")
}

func createDatabase(ctx context.Context, r *Run, d db.Database) error {
	password, err := DatabasePassword(r.Box, d)
	if err != nil {
		return err
	}
	if err := setDatabaseState(ctx, r, d, DatabaseCreating); err != nil {
		return err
	}
	r.Printf("Creating database %s", d.Name)
	_, err = r.Agent.DBCreate(ctx, ops.DBCreateIn{Engine: d.Engine, Name: d.Name, User: d.Username, Password: password})
	if err == nil {
		return setDatabaseState(ctx, r, d, DatabaseActive)
	}
	clean := context.WithoutCancel(ctx)
	switch ops.ErrorCode(err) {
	case "conflict", "not_found", "invalid":
		// Refused before anything was created. A row left behind could later drop somebody else's database of this name.
		return errors.Join(err, deleteDatabaseRow(clean, r, d))
	}
	return errors.Join(err, setDatabaseState(clean, r, d, DatabaseFailed))
}

func databaseSite(ctx context.Context, r *Run, d db.Database) (db.Site, error) {
	if d.SiteID == nil {
		return db.Site{}, fmt.Errorf("database %s belongs to no site, so there is no folder for its dumps", d.Name)
	}
	site, err := r.Store.GetSite(ctx, *d.SiteID)
	if err == nil && site.State == "trashed" {
		err = fmt.Errorf("the site %s is in the trash; restore it first", site.Name)
	}
	return site, err
}

// dumpDatabase returns the path of the dump below the site's folder.
func dumpDatabase(ctx context.Context, r *Run, d db.Database, site string) (string, error) {
	r.Printf("Dumping database %s", d.Name)
	out, err := r.Agent.DBDump(ctx, ops.DBDumpIn{Engine: d.Engine, Name: d.Name, Site: site})
	if err != nil {
		return "", fmt.Errorf("dump of database %s: %w", d.Name, err)
	}
	return out.File, nil
}

// onServer is false when somebody removed the database, or its whole engine, outside the panel.
func onServer(ctx context.Context, r *Run, d db.Database) (bool, error) {
	list, err := r.Agent.DBList(ctx, ops.DBListIn{Engine: d.Engine})
	if ops.ErrorCode(err) == "not_found" {
		return false, nil
	}
	return slices.ContainsFunc(list.Databases, func(i ops.DBInfo) bool { return i.Name == d.Name }), err
}

func dropDatabase(ctx context.Context, r *Run, d db.Database) error {
	if d.State != DatabasePending {
		_, err := r.Agent.DBDrop(ctx, ops.DBDropIn{Engine: d.Engine, Name: d.Name, User: d.Username})
		if err != nil && ops.ErrorCode(err) != "not_found" { // not found: the engine itself is gone
			return err
		}
	}
	return deleteDatabaseRow(context.WithoutCancel(ctx), r, d)
}

func refreshDatabaseSizes(ctx context.Context, d *Deps, engine string) error {
	list, err := d.Agent.DBList(ctx, ops.DBListIn{Engine: engine})
	if err != nil {
		return err
	}
	return d.Store.Tx(ctx, func(q *db.Queries) error {
		for _, i := range list.Databases {
			if err := q.SetDatabaseSize(ctx, db.SetDatabaseSizeParams{Size: i.Size, Engine: engine, Name: i.Name}); err != nil {
				return err
			}
		}
		return nil
	})
}

// databaseEnv has the names that Laravel, WordPress and most other applications read.
func databaseEnv(d db.Database, password string) map[string]string {
	connection, port := "mysql", "3306"
	if d.Engine == "postgresql" {
		connection, port = "pgsql", "5432"
	}
	return map[string]string{
		"DB_CONNECTION": connection, "DB_HOST": "127.0.0.1", "DB_PORT": port, "DB_PASSWORD": password,
		"DB_NAME": d.Name, "DB_DATABASE": d.Name, "DB_USER": d.Username, "DB_USERNAME": d.Username,
	}
}

func setEnv(ctx context.Context, r *Run, siteID int64, env map[string]string) error {
	return r.Store.Tx(ctx, func(q *db.Queries) error {
		for name, value := range env {
			if err := q.SetEnv(ctx, db.SetEnvParams{SiteID: siteID, Name: name, ValueEnc: r.Box.Seal(siteconf.EnvLabel(siteID, name), []byte(value))}); err != nil {
				return err
			}
		}
		return nil
	})
}

// addSiteDatabase names the database after the site and adds random characters when the name is taken.
func addSiteDatabase(ctx context.Context, r *Run, site db.Site, engine string) (d db.Database, err error) {
	for _, name := range []string{site.Name, site.Name + "_" + strings.ToLower(rand.Text()[:4])} {
		err = r.Store.Tx(ctx, func(q *db.Queries) error {
			if err := RoomForDatabase(ctx, q, r.Job.UserID); err != nil {
				return err
			}
			d, err = AddDatabase(ctx, q, r.Box, site.ID, engine, name)
			return err
		})
		if err == nil {
			err = createDatabase(ctx, r, d)
		}
		if err == nil || (!errors.Is(err, ErrDatabaseName) && ops.ErrorCode(err) != "conflict") {
			return d, err
		}
	}
	return d, err
}

func createSiteDatabase(ctx context.Context, r *Run, site db.Site, a SiteCreateArgs) error {
	if a.Database == "" {
		return nil
	}
	if !features.Enabled(ctx, r.Store, "databases") {
		return errors.New("the site is ready, but without a database: databases are switched off under Settings, Features")
	}
	d, err := addSiteDatabase(ctx, r, site, a.Database)
	if err != nil {
		return fmt.Errorf("the site is ready, but its database could not be created: %w", err)
	}
	password, err := DatabasePassword(r.Box, d)
	if err != nil {
		return err
	}
	if err := setEnv(ctx, r, site.ID, databaseEnv(d, password)); err != nil {
		return err
	}
	return ApplySite(ctx, r, site.ID)
}

// replaceSitePassword keeps a site working that got its database from the wizard. It reports whether the site used the password.
func replaceSitePassword(ctx context.Context, r *Run, siteID int64, previous, next string) (bool, error) {
	rows, err := r.Store.ListEnv(ctx, siteID)
	if err != nil {
		return false, err
	}
	for _, e := range rows {
		if e.Name != "DB_PASSWORD" {
			continue
		}
		value, err := r.Box.Open(siteconf.EnvLabel(siteID, e.Name), e.ValueEnc)
		if err != nil || string(value) != previous {
			return false, err
		}
		return true, setEnv(ctx, r, siteID, map[string]string{e.Name: next})
	}
	return false, nil
}

func resetDatabasePassword(ctx context.Context, r *Run, a DatabaseArgs) error {
	d, err := r.Store.GetDatabase(ctx, a.DatabaseID)
	if err != nil {
		return err
	}
	previous, err := DatabasePassword(r.Box, d)
	if err != nil {
		return err
	}
	if _, err := r.Agent.DBPassword(ctx, ops.DBPasswordIn{Engine: d.Engine, User: d.Username, Password: a.Password}); err != nil {
		return err
	}
	clean := context.WithoutCancel(ctx) // the server has the new password, so it must be stored
	if err := r.Store.SetDatabasePassword(clean, db.SetDatabasePasswordParams{PasswordEnc: r.Box.Seal(DatabaseLabel(d.Engine, d.Name), []byte(a.Password)), ID: d.ID}); err != nil {
		return err
	}
	if d.SiteID == nil {
		return nil
	}
	used, err := replaceSitePassword(clean, r, *d.SiteID, previous, a.Password)
	if err != nil || !used {
		return err
	}
	r.Printf("Updating DB_PASSWORD of the site")
	if err := ApplySite(clean, r, *d.SiteID); err != nil {
		return fmt.Errorf("the new password is set, but the site did not take it over: %w", err)
	}
	return nil
}

func dropDatabaseJob(ctx context.Context, r *Run, a DatabaseArgs) error {
	d, err := r.Store.GetDatabase(ctx, a.DatabaseID)
	if err != nil {
		return err
	}
	if d.SiteID == nil {
		r.Printf("The database belongs to no site, so there is no folder for a last dump")
	}
	exists := false
	if d.State == DatabaseActive && d.SiteID != nil {
		if exists, err = onServer(ctx, r, d); err != nil {
			return err
		}
	}
	if exists {
		site, err := databaseSite(ctx, r, d)
		if err != nil {
			return err
		}
		file, err := dumpDatabase(ctx, r, d, site.Name)
		if err != nil {
			return fmt.Errorf("the database was kept: %w", err)
		}
		r.Result = "The last dump is in " + file
	}
	return dropDatabase(ctx, r, d)
}

func importDatabase(ctx context.Context, r *Run, a DatabaseArgs) error {
	d, err := r.Store.GetDatabase(ctx, a.DatabaseID)
	if err != nil {
		return err
	}
	site, err := databaseSite(ctx, r, d)
	if err != nil {
		return err
	}
	before, err := dumpDatabase(ctx, r, d, site.Name)
	if err != nil {
		return fmt.Errorf("nothing was imported: %w", err)
	}
	r.Result = "The state before the import is in " + before
	if err := loadDump(ctx, r, d, site.Name, a.Path); err != nil {
		return fmt.Errorf("the import stopped and may be incomplete; the state before it is in %s: %w", before, err)
	}
	return nil
}

func loadDump(ctx context.Context, r *Run, d db.Database, site, path string) error {
	password, err := DatabasePassword(r.Box, d)
	if err != nil {
		return err
	}
	r.Printf("Importing %s into %s", path, d.Name)
	if _, err := r.Agent.DBImport(ctx, ops.DBImportIn{Engine: d.Engine, Name: d.Name, User: d.Username, Password: password, Site: site, Path: path}); err != nil {
		return err
	}
	if err := refreshDatabaseSizes(ctx, r.Deps, d.Engine); err != nil {
		r.Printf("The size could not be read: %v", err)
	}
	return publishDatabase(ctx, r.Store, d, d.State)
}

func init() {
	afterCreate = append(afterCreate, createSiteDatabase)
	duringPurge = append(duringPurge, func(ctx context.Context, r *Run, site db.Site) error {
		rows, err := r.Store.DatabasesOfSite(ctx, &site.ID)
		if err != nil {
			return err
		}
		for _, d := range rows {
			r.Printf("Dropping database %s", d.Name)
			if err := dropDatabase(ctx, r, d); err != nil {
				return err
			}
		}
		return nil
	})
	Handle("database.create", func(ctx context.Context, r *Run, a DatabaseArgs) error {
		d, err := r.Store.GetDatabase(ctx, a.DatabaseID)
		if err != nil {
			return err
		}
		return createDatabase(ctx, r, d)
	})
	Handle("database.drop", dropDatabaseJob)
	Handle("database.password", resetDatabasePassword)
	Handle("database.import", importDatabase)
	Handle("database.dump", func(ctx context.Context, r *Run, a DatabaseArgs) error {
		d, err := r.Store.GetDatabase(ctx, a.DatabaseID)
		if err != nil {
			return err
		}
		site, err := databaseSite(ctx, r, d)
		if err != nil {
			return err
		}
		r.Result, err = dumpDatabase(ctx, r, d, site.Name)
		return err
	})
	Every("database sizes", 6*time.Hour, func(ctx context.Context, d *Deps) error {
		if !features.Enabled(ctx, d.Store, "databases") {
			return nil
		}
		rows, err := d.Store.ListDatabases(ctx)
		if err != nil {
			return err
		}
		var failed error
		for _, engine := range []string{"mariadb", "postgresql"} {
			if slices.ContainsFunc(rows, func(x db.Database) bool { return x.Engine == engine && x.State == DatabaseActive }) {
				failed = errors.Join(failed, refreshDatabaseSizes(ctx, d, engine))
			}
		}
		return failed
	})
}
