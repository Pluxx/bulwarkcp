// Package store opens the panel database.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"time"

	"github.com/pressly/goose/v3"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"bulwarkcp/internal/store/db"
	dbspec "bulwarkcp/spec/db"
)

// Store is the database with its generated queries.
type Store struct {
	*db.Queries
	DB *sql.DB
}

func Open(path string) (*Store, error) {
	q := url.Values{}
	for _, p := range []string{"journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(ON)", "busy_timeout(10000)", "cache_size(-4000)", "temp_store(MEMORY)"} {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate")
	conn, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(4)
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, err
	}
	return &Store{Queries: db.New(conn), DB: conn}, nil
}

// Migrate brings the schema up to date.
func (s *Store) Migrate(ctx context.Context) error {
	p, err := s.migrations()
	if err != nil {
		return err
	}
	_, err = p.Up(ctx)
	return err
}

// WaitMigrated returns once the database fits this version. Only bulwarkcp-api migrates it; others start at the same time after a
// reboot, which may come in the middle of an update. A newer schema fits as well.
func (s *Store) WaitMigrated(ctx context.Context) error {
	p, err := s.migrations()
	if err != nil {
		return err
	}
	sources := p.ListSources()
	for {
		current, err := s.schemaVersion(ctx)
		if err != nil || current >= sources[len(sources)-1].Version {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for the migration of the database: %w", ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

// schemaVersion is 0 for a new database.
func (s *Store) schemaVersion(ctx context.Context) (version int64, err error) {
	var tables int
	err = s.DB.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'goose_db_version'").Scan(&tables)
	if err != nil || tables == 0 {
		return 0, err
	}
	err = s.DB.QueryRowContext(ctx, "SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied = 1").Scan(&version)
	return version, err
}

func (s *Store) migrations() (*goose.Provider, error) {
	files, err := fs.Sub(dbspec.Migrations, "migrations")
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.DialectSQLite3, s.DB, files)
}

// Tx runs fn in a transaction.
func (s *Store) Tx(ctx context.Context, fn func(*db.Queries) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(s.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Close() error { return s.DB.Close() }

// IsUnique reports a violated UNIQUE or PRIMARY KEY constraint.
func IsUnique(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && (e.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE || e.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY)
}

// Setting returns "" for a missing key.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	v, err := s.GetSetting(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}
