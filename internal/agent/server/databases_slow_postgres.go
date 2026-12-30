package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/lazyre"
	"bulwarkcp/internal/redact"
)

const (
	postgresSlowFile = "91-bulwarkcp-slow.conf"
	slowRows         = 200  // more than are shown, because equal ones of several users are counted together
	slowQueryLoaded  = 4000 // characters, twice of what is shown
)

func init() { Helpers["postgres-slow"] = postgresSlowHelper }

// postgresSlow lets pg_stat_statements count, which has the queries without their values and in no log. PostgreSQL loads it only when it
// starts. The setting for that is there only during the restart, so that the panel never decides for good what PostgreSQL loads. The library
// stays until the next restart and counts nothing after a recording.
type postgresSlow struct{ postgres }

func slowCluster() (cluster, error) {
	c, err := postgresCluster("/etc/postgresql")
	if ops.ErrorCode(err) == "conflict" {
		return c, proto.Errorf("conflict", "this server has several PostgreSQL clusters or one with another name, so slow queries have to be recorded by hand")
	}
	return c, err
}

func (c cluster) gone() bool {
	_, err := os.Stat(c.confDir())
	return errors.Is(err, fs.ErrNotExist)
}

func postgresUnit(c cluster) string { return "postgresql@" + c.version + "-" + c.name + ".service" }

func (postgresSlow) active(ctx context.Context) (bool, error) {
	c, err := slowCluster()
	if err != nil {
		return false, err
	}
	return unitActive(ctx, postgresUnit(c))
}

// needsRestart is false when PostgreSQL is missing or stopped: then the next start says what is wrong.
func needsRestart(ctx context.Context) (bool, error) {
	c, err := postgresCluster("/etc/postgresql")
	if ops.ErrorCode(err) != "" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if on, err := unitActive(ctx, postgresUnit(c)); err != nil || !on {
		return false, err
	}
	by, err := postgresSlow{}.loadedBy(ctx)
	return by == "" && err == nil, err
}

// loadedBy returns the file whose setting has loaded pg_stat_statements, or "" when it isn't loaded.
func (p postgresSlow) loadedBy(ctx context.Context) (string, error) {
	by, err := p.query(ctx, `SELECT coalesce(sourcefile, source) FROM pg_settings WHERE name = 'shared_preload_libraries'
AND EXISTS (SELECT 1 FROM pg_settings WHERE name = 'pg_stat_statements.max');`)
	if err != nil {
		return "", fmt.Errorf("read the settings of PostgreSQL: %w", err)
	}
	return by, nil
}

func (p postgresSlow) prepare(ctx context.Context, rec *slowRecording, restart bool) error {
	c, err := slowCluster()
	if err != nil {
		return err
	}
	rec.Version, rec.Cluster = c.version, c.name // to find it again when there is a second one later
	by, err := p.loadedBy(ctx)
	if err != nil {
		return err
	}
	if by == "" {
		err = p.load(ctx, c, restart)
	} else if by != c.confDir()+"/"+postgresSlowFile {
		err = proto.Errorf("conflict", "pg_stat_statements is in use on this server already, and a recording would delete what it has counted")
	}
	if err != nil {
		return err
	}
	if err := p.track(ctx, *rec, "none"); err != nil { // takes the library out of the file, too
		if by == "" {
			err = errors.Join(err, c.slowFile(context.WithoutCancel(ctx), "remove"))
		}
		return err
	}
	if err := p.install(ctx); err != nil {
		return err
	}
	data, err := p.query(ctx, "SHOW data_directory;")
	rec.Dir, rec.File = data+"/pg_stat_tmp", "pgss_query_texts.stat"
	return err
}

// load restarts PostgreSQL with the library, and without it when that fails.
func (p postgresSlow) load(ctx context.Context, c cluster, restart bool) error {
	set, err := p.files(ctx)
	if err != nil {
		return err
	}
	libraries, err := withSlowLibrary(set)
	if err != nil {
		return err
	}
	if !restart {
		return proto.Errorf("conflict", "PostgreSQL has to restart once for this recording, which ends its connections; confirm that first")
	}
	if err := c.slowFile(ctx, "load", libraries); err != nil {
		return err
	}
	if set, err = p.files(ctx); err == nil {
		err = set.lets(c.confDir() + "/" + postgresSlowFile)
	}
	if err != nil {
		return errors.Join(err, c.slowFile(context.WithoutCancel(ctx), "remove"))
	}
	return p.restartWithLibrary(ctx, c)
}

func (p postgresSlow) restartWithLibrary(ctx context.Context, c cluster) error {
	server := memoryChange{unit: postgresUnit(c), bytes: "SELECT 1;"}
	err := server.restart(ctx, p.postgres, 0)
	if err == nil {
		var by string
		if by, err = p.loadedBy(ctx); err == nil && by == "" {
			err = proto.Errorf("conflict", "another setting of PostgreSQL decides which libraries it loads, so slow queries can't be recorded")
		}
	}
	if err == nil {
		return nil
	}
	back, cancel := context.WithTimeout(context.WithoutCancel(ctx), databaseRestart)
	defer cancel()
	undo := c.slowFile(back, "remove")
	if undo == nil {
		undo = server.restart(back, p.postgres, 0)
	}
	if undo != nil {
		return errors.Join(err, fmt.Errorf("going back: %w", undo))
	}
	return err
}

var plainLibraries = lazyre.New(`^[\w$./ ,"-]{0,1000}$`)

// postgresFiles is what the config files say, whether PostgreSQL has read them yet or not.
type postgresFiles struct {
	Mistakes  int
	Altered   int    // by ALTER SYSTEM
	Libraries string // without the panel's file
	Decides   string // the file that sets the libraries last
}

// files doesn't take settings that wait for a restart for mistakes. One that was taken out has no file.
func (p postgresSlow) files(ctx context.Context) (set postgresFiles, err error) {
	text, err := p.query(ctx, "%s", `WITH files AS MATERIALIZED (SELECT * FROM pg_file_settings), preload AS (SELECT * FROM files WHERE lower(name) = 'shared_preload_libraries')
SELECT json_build_object(
'mistakes', (SELECT count(*) FROM files WHERE error IS NOT NULL AND sourcefile IS NOT NULL
	AND (name IS NULL OR lower(name) NOT IN (SELECT name FROM pg_settings WHERE pending_restart))),
'altered', (SELECT count(*) FROM preload WHERE sourcefile LIKE '%/postgresql.auto.conf'),
'libraries', coalesce((SELECT setting FROM preload WHERE sourcefile NOT LIKE '%/`+postgresSlowFile+`' ORDER BY seqno DESC LIMIT 1), ''),
'decides', coalesce((SELECT sourcefile FROM preload ORDER BY seqno DESC LIMIT 1), ''));`)
	if err == nil {
		err = json.Unmarshal([]byte(text), &set)
	}
	if err != nil {
		return set, fmt.Errorf("read the config files of PostgreSQL: %w", err)
	}
	return set, nil
}

// lets refuses before a restart that would fail or change nothing.
func (set postgresFiles) lets(file string) error {
	if set.Mistakes > 0 {
		return proto.Errorf("conflict", "a config file of PostgreSQL has a mistake, so it would not start again")
	}
	if set.Decides != file {
		return proto.Errorf("conflict", "a file that PostgreSQL reads later sets shared_preload_libraries, so slow queries can't be recorded: %s", cutText(redact.Clean(set.Decides), 200))
	}
	return nil
}

func withSlowLibrary(set postgresFiles) (string, error) {
	switch {
	case set.Mistakes > 0:
		return "", proto.Errorf("conflict", "a config file of PostgreSQL has a mistake, so it would not start again")
	case set.Altered > 0:
		return "", proto.Errorf("conflict", "shared_preload_libraries was set with ALTER SYSTEM, which the panel leaves alone; reset it there first")
	case strings.Contains(set.Libraries, "pg_stat_statements"):
		return "", proto.Errorf("conflict", "pg_stat_statements is in the settings of this server already, so the panel leaves it alone")
	case !plainLibraries.MatchString(set.Libraries):
		return "", proto.Errorf("conflict", "shared_preload_libraries has unusual names, so slow queries have to be recorded by hand")
	case strings.TrimSpace(set.Libraries) == "":
		return "pg_stat_statements", nil
	}
	return set.Libraries + ",pg_stat_statements", nil
}

// install puts the view where only the administrator gets: into the database postgres, which is closed to others, and a schema of its own.
func (p postgresSlow) install(ctx context.Context) error {
	if err := closePostgres(ctx); err != nil {
		return fmt.Errorf("close the database for administration: %w", err)
	}
	elsewhere, err := sqlCount(p.query(ctx, `SELECT count(*) FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
WHERE e.extname = 'pg_stat_statements' AND n.nspname <> 'bulwarkcp';`))
	if err != nil {
		return fmt.Errorf("look for pg_stat_statements: %w", err)
	}
	if elsewhere > 0 {
		return proto.Errorf("conflict", "the database postgres has pg_stat_statements already, so the panel leaves it alone")
	}
	if _, err := p.query(ctx, `CREATE SCHEMA IF NOT EXISTS bulwarkcp;
REVOKE ALL ON SCHEMA bulwarkcp FROM PUBLIC;
CREATE EXTENSION IF NOT EXISTS pg_stat_statements SCHEMA bulwarkcp;
REVOKE ALL ON bulwarkcp.pg_stat_statements FROM PUBLIC;`); err != nil {
		return fmt.Errorf("set up pg_stat_statements: %w", err)
	}
	return nil
}

func (p postgresSlow) start(ctx context.Context, rec slowRecording) error {
	if err := p.clean(ctx, rec); err != nil {
		return err
	}
	return p.track(ctx, rec, "top")
}

func (p postgresSlow) stop(ctx context.Context, rec slowRecording) error {
	return p.track(ctx, rec, "none")
}

// track returns when new queries follow the setting.
func (p postgresSlow) track(ctx context.Context, rec slowRecording, value string) error {
	c := cluster{rec.Version, rec.Cluster}
	if value == "none" && c.gone() {
		return nil
	}
	if err := c.slowFile(ctx, "track", value); err != nil {
		return err
	}
	if on, err := unitActive(ctx, postgresUnit(c)); err != nil || !on { // it reads the files when it starts
		return err
	}
	if err := systemctl(ctx, "reload", postgresUnit(c)); err != nil {
		return err
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		set, err := p.query(ctx, "SELECT setting FROM pg_settings WHERE name = 'pg_stat_statements.track';")
		if err != nil || set == value || set == "" && value == "none" { // "": the library isn't loaded any more
			return err
		}
		if time.Now().After(deadline) {
			return proto.Errorf("conflict", "another setting of PostgreSQL decides about pg_stat_statements.track: it is %s instead of %s", cutText(redact.Clean(set), 20), value)
		}
		if err := sleep(ctx, startPoll); err != nil {
			return err
		}
	}
}

// tidyPostgres runs when the agent starts. A crash during the restart leaves the setting that loads the library, and after a later restart
// the rest of the file would decide for somebody who uses pg_stat_statements himself.
func tidyPostgres(ctx context.Context) error {
	c, err := postgresCluster("/etc/postgresql")
	if ops.ErrorCode(err) != "" {
		return nil
	}
	if err != nil {
		return err
	}
	file := c.confDir() + "/" + postgresSlowFile
	if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
		return ignoreMissing(err)
	}
	unlock, err := lockSlow(ctx, "postgresql")
	if err != nil {
		return err
	}
	defer unlock()
	text, err := readDownload(file, 1<<20) // postgres owns the folder
	if err != nil {
		return ignoreMissing(err)
	}
	if strings.Contains(string(text), "\nshared_preload_libraries") {
		return postgresSlow{}.dropPreload(ctx, c)
	}
	rec, err := readSlow("postgresql")
	if err != nil || rec.Until > 0 || rec.Dirty {
		return err
	}
	return postgresSlow{}.dropUnused(ctx, c, file)
}

func (p postgresSlow) dropPreload(ctx context.Context, c cluster) error {
	if err := c.slowFile(ctx, "track", "none"); err != nil {
		return err
	}
	unit := postgresUnit(c)
	state, err := unitProperties(ctx, unit, "ActiveState")
	if err != nil || state["ActiveState"] != "failed" {
		return err
	}
	return memoryChange{unit: unit, bytes: "SELECT 1;"}.restart(ctx, p.postgres, 0)
}

func (p postgresSlow) dropUnused(ctx context.Context, c cluster, file string) error {
	if on, err := unitActive(ctx, postgresUnit(c)); err != nil || !on {
		return err
	}
	by, err := p.loadedBy(ctx)
	if err != nil || by == file {
		return err
	}
	if err := c.slowFile(ctx, "remove"); err != nil {
		return err
	}
	return systemctl(ctx, "reload", postgresUnit(c))
}

func (p postgresSlow) recording(ctx context.Context, rec slowRecording) (bool, error) {
	return p.usable(ctx, rec, "AND EXISTS (SELECT 1 FROM pg_settings WHERE name = 'pg_stat_statements.track' AND setting = 'top')")
}

// usable is false when PostgreSQL is stopped, or when somebody has removed the library or the view.
func (p postgresSlow) usable(ctx context.Context, rec slowRecording, and string) (bool, error) {
	if on, err := unitActive(ctx, postgresUnit(cluster{rec.Version, rec.Cluster})); err != nil || !on {
		return false, err
	}
	n, err := sqlCount(p.query(ctx, `SELECT count(*) FROM pg_settings WHERE name = 'pg_stat_statements.max'
AND to_regclass('bulwarkcp.pg_stat_statements') IS NOT NULL %s;`, and))
	return n > 0, err
}

// countedQuery is a line of the statistics.
type countedQuery struct {
	ID, Database, Query string
	Count, Total, Max   int64
}

// keptQuery is a slow query as it was seen last. PostgreSQL has room for 1000 queries and forgets the rare ones first.
type keptQuery struct {
	ID       string `json:"id"`
	Database string `json:"database"`
	Query    string `json:"query"` // without values
	Count    int64  `json:"count"`
	Total    int64  `json:"total"`
	Max      int64  `json:"max"`
	// From before PostgreSQL forgot it and began to count anew
	OldCount int64 `json:"old_count,omitempty"`
	OldTotal int64 `json:"old_total,omitempty"`
}

func (rec *slowRecording) keep(rows []countedQuery) (changed bool) {
	at := map[string]int{}
	for i, q := range rec.Kept {
		at[q.ID] = i
	}
	for _, row := range rows {
		i, known := at[row.ID]
		if !known {
			i = len(rec.Kept)
			at[row.ID] = i
			rec.Kept = append(rec.Kept, keptQuery{ID: row.ID, Database: cutText(redact.Clean(row.Database), 64), Query: plainSQL(row.Query, true)})
		}
		q := &rec.Kept[i]
		if known && q.Count == row.Count && q.Total == row.Total {
			continue
		}
		if row.Count < q.Count || row.Total < q.Total {
			q.OldCount, q.OldTotal = q.OldCount+q.Count, q.OldTotal+q.Total
		}
		q.Count, q.Total, q.Max, changed = row.Count, row.Total, max(q.Max, row.Max), true
	}
	if len(rec.Kept) > slowKept {
		slices.SortStableFunc(rec.Kept, func(a, b keptQuery) int { return cmp.Compare(b.OldTotal+b.Total, a.OldTotal+a.Total) })
		rec.Kept = rec.Kept[:slowKept]
	}
	return changed
}

// collect leaves out administrators: the panel itself and its dumps.
func (p postgresSlow) collect(ctx context.Context, rec *slowRecording) (changed bool, err error) {
	if ok, err := p.usable(ctx, *rec, ""); err != nil || !ok {
		return false, err
	}
	text, err := p.query(ctx, `SELECT json_build_object('id', concat_ws(' ', s.queryid, s.dbid, s.userid), 'database', coalesce(d.datname, ''), 'query', left(s.query, %d),
'count', s.calls, 'total', s.total_exec_time::bigint, 'max', s.max_exec_time::bigint)
FROM bulwarkcp.pg_stat_statements s LEFT JOIN pg_database d ON d.oid = s.dbid LEFT JOIN pg_roles r ON r.oid = s.userid
WHERE s.max_exec_time >= %d AND s.query IS NOT NULL AND NOT coalesce(r.rolsuper, false)
ORDER BY s.total_exec_time DESC LIMIT %d;`, slowQueryLoaded, rec.SlowerMS, slowRows)
	if err != nil {
		return false, fmt.Errorf("read the slow queries of PostgreSQL: %w", err)
	}
	rows, err := countedQueries(text)
	return rec.keep(rows), err
}

func countedQueries(text string) (rows []countedQuery, err error) {
	for line := range strings.Lines(text) {
		var q countedQuery
		if err := json.Unmarshal([]byte(line), &q); err != nil {
			return nil, fmt.Errorf("read a slow query of PostgreSQL: %w", err)
		}
		rows = append(rows, q)
	}
	return rows, nil
}

func (p postgresSlow) read(ctx context.Context, rec slowRecording, into *slowTable) error {
	rec.Kept = slices.Clone(rec.Kept)
	_, err := p.collect(ctx, &rec)
	for _, q := range rec.Kept {
		into.add(slowKey{q.Database, q.Query}, q.OldCount+q.Count, q.OldTotal+q.Total, q.Max)
	}
	return err
}

func (p postgresSlow) clean(ctx context.Context, rec slowRecording) error {
	c := cluster{rec.Version, rec.Cluster}
	if c.gone() {
		return nil
	}
	on, err := unitActive(ctx, postgresUnit(c))
	if err != nil {
		return err
	}
	loaded := ""
	if on {
		if loaded, err = p.loadedBy(ctx); err != nil {
			return err
		}
	}
	if loaded == "" { // a restart has ended the recording, and nobody deletes the texts any more
		return errors.Join(removeIn(rec.Dir, rec.File), c.slowFile(ctx, "remove"))
	}
	if ok, err := p.usable(ctx, rec, ""); err != nil || !ok {
		return err
	}
	_, err = p.query(ctx, "SELECT bulwarkcp.pg_stat_statements_reset();")
	return err
}

func removeIn(dir, name string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ignoreMissing(err)
	}
	defer root.Close()
	return ignoreMissing(root.Remove(name))
}

// slowFile works as postgres, because the folder belongs to that user.
func (c cluster) slowFile(ctx context.Context, args ...string) error {
	args = append([]string{"postgres-slow", c.version, c.name}, args...)
	if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: args, User: "postgres"}); err != nil {
		return fmt.Errorf("write the settings of PostgreSQL: %w", err)
	}
	return nil
}

func postgresSlowHelper(args []string) error {
	usage := errors.New("usage: postgres-slow <version> <cluster> load <libraries> | track top | track none | remove")
	if len(args) < 3 || !isCluster(args[0], args[1]) {
		return usage
	}
	if os.Geteuid() == 0 {
		return errors.New("refusing to run as root")
	}
	dir, err := os.OpenRoot(cluster{args[0], args[1]}.confDir())
	if err != nil {
		return err
	}
	defer dir.Close()
	switch do := args[2:]; {
	case len(do) == 1 && do[0] == "remove":
		return ignoreMissing(dir.Remove(postgresSlowFile))
	case len(do) == 2 && do[0] == "load" && plainLibraries.MatchString(do[1]):
		return writeSlowFile(dir, "shared_preload_libraries = '"+do[1]+"'\npg_stat_statements.max = 1000\n"+slowSettings("none"))
	case len(do) == 2 && do[0] == "track" && (do[1] == "top" || do[1] == "none"):
		return writeSlowFile(dir, slowSettings(do[1]))
	}
	return usage
}

func slowSettings(track string) string {
	return "pg_stat_statements.track_utility = off\npg_stat_statements.save = off\npg_stat_statements.track = " + track + "\n"
}

func writeSlowFile(dir *os.Root, text string) error {
	const next = "." + postgresSlowFile + ".tmp" // PostgreSQL skips names that start with a dot
	text = "# Managed by BulwarkCP for recordings of slow queries. It goes away by itself after a restart of PostgreSQL.\n" + text
	if err := dir.WriteFile(next, []byte(text), 0o644); err != nil {
		return err
	}
	return dir.Rename(next, postgresSlowFile)
}
