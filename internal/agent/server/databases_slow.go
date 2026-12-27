package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

// Slow queries are written down for a while only, see ADR 038. The state is on disk, and a unit of its own ends the recording: at its time
// or when what is collected gets too large. So neither a restart of the agent nor one of the server leaves it on.

const (
	slowDir       = "/etc/bulwarkcp/slow-queries"
	slowUnit      = "bulwarkcp-slow-" // plus the engine and .service
	slowBytes     = 32 << 20
	slowLook      = 500 * time.Millisecond
	slowFreeSpace = 1 << 30
	slowEndTime   = 2 * time.Minute
	slowSample    = 10 * time.Second
	slowKept      = 500
)

func init() {
	Helpers["slow-watch"] = slowWatchHelper
	Helpers["slow-end"] = slowEndHelper
}

// slowRecording is the current or the last one of an engine.
type slowRecording struct {
	Started  int64           `json:"started"`
	Until    int64           `json:"until"` // 0: over
	SlowerMS int             `json:"slower_ms"`
	Before   mariadbSlowLog  `json:"before,omitzero"`
	Dir      string          `json:"dir"`               // of the file that grows
	File     string          `json:"file"`              // its name
	Version  string          `json:"version,omitempty"` // of PostgreSQL, with the name of its cluster
	Cluster  string          `json:"cluster,omitempty"`
	Kept     []keptQuery     `json:"kept,omitempty"` // so far, while it records
	Queries  []ops.SlowQuery `json:"queries"`
	Dirty    bool            `json:"dirty,omitempty"` // over, but the database server still has the queries
}

// slowEngine is what differs between the database servers.
type slowEngine interface {
	active(ctx context.Context) (bool, error)
	// prepare notes where the queries will be and what was set before.
	prepare(ctx context.Context, rec *slowRecording, restart bool) error
	start(ctx context.Context, rec slowRecording) error
	// stop can be repeated. It changes nothing that somebody else has set meanwhile.
	stop(ctx context.Context, rec slowRecording) error
	// recording is false when the server has forgotten it with a restart.
	recording(ctx context.Context, rec slowRecording) (bool, error)
	// collect saves what the server may forget before the end.
	collect(ctx context.Context, rec *slowRecording) (changed bool, err error)
	read(ctx context.Context, rec slowRecording, into *slowTable) error
	// clean deletes the queries. It can be repeated.
	clean(ctx context.Context, rec slowRecording) error
}

func slowEngineOf(name string) slowEngine {
	if name == "postgresql" {
		return postgresSlow{}
	}
	return mariadbSlow{}
}

func (a *Agent) DBSlowStart(ctx context.Context, in ops.DBSlowStartIn) (out ops.DBSlowStartOut, err error) {
	if in.Restart { // not during a dump or another change of the server
		free, err := a.locks.lock(ctx, "db:"+in.Engine)
		if err != nil {
			return out, err
		}
		defer free()
	}
	unlock, err := lockSlow(ctx, in.Engine)
	if err != nil {
		return out, err
	}
	defer unlock()
	last, err := readSlow(in.Engine)
	if err != nil {
		return out, err
	}
	if err := exec.Stop(slowUnit + in.Engine + ".service"); err != nil {
		return out, err
	}
	if err := closeSlow(ctx, in.Engine, last); err != nil {
		return out, fmt.Errorf("end the last recording: %w", err)
	}
	on, err := slowEngineOf(in.Engine).active(ctx)
	if err != nil {
		return out, err
	}
	if !on {
		return out, proto.Errorf("conflict", "%s is not running", in.Engine)
	}
	return out, startSlow(ctx, in)
}

func startSlow(ctx context.Context, in ops.DBSlowStartIn) error {
	engine, now := slowEngineOf(in.Engine), time.Now()
	rec := slowRecording{Started: now.Unix(), Until: now.Add(time.Duration(in.Minutes) * time.Minute).Unix(), SlowerMS: in.SlowerMs}
	if err := engine.prepare(ctx, &rec, in.Restart); err != nil {
		return err
	}
	var disk unix.Statfs_t
	if err := unix.Statfs(rec.Dir, &disk); err != nil {
		return fmt.Errorf("look for free space in %s: %w", rec.Dir, err)
	}
	if disk.Bavail*uint64(disk.Bsize) < slowFreeSpace {
		return proto.Errorf("conflict", "less than 1 GB is free, too little for recording slow queries")
	}
	err := writeSlow(in.Engine, rec) // first, so that a crash from here on is put right
	if err == nil {
		err = engine.start(ctx, rec)
	}
	if err == nil {
		err = watchSlow(ctx, in.Engine)
	}
	if err == nil {
		return nil
	}
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), slowEndTime)
	defer cancel()
	return errors.Join(err, exec.Stop(slowUnit+in.Engine+".service"), closeSlow(undo, in.Engine, rec))
}

func (a *Agent) DBSlowStop(ctx context.Context, in ops.DBSlowStopIn) (out ops.DBSlowStopOut, err error) {
	unlock, err := lockSlow(ctx, in.Engine)
	if err != nil {
		return out, err
	}
	defer unlock()
	rec, err := readSlow(in.Engine)
	if err != nil || rec.Until == 0 {
		return out, err
	}
	return out, endSlow(ctx, in.Engine, rec) // its unit sees that and ends, or tries it again
}

func (a *Agent) DBSlowReport(ctx context.Context, in ops.DBSlowReportIn) (out ops.DBSlowReportOut, err error) {
	unlock, err := lockSlow(ctx, in.Engine)
	if err != nil {
		return out, err
	}
	defer unlock()
	rec, err := readSlow(in.Engine)
	out = ops.DBSlowReportOut{Started: rec.Started, Queries: append([]ops.SlowQuery{}, rec.Queries...)}
	if err != nil {
		return out, err
	}
	if in.Engine == "postgresql" {
		if out.NeedsRestart, err = needsRestart(ctx); err != nil {
			return out, err
		}
	}
	if rec.Until == 0 {
		return out, nil
	}
	engine := slowEngineOf(in.Engine)
	on, err := engine.recording(ctx, rec)
	if err != nil {
		return out, err
	}
	if on { // also after its time, when it can't be switched off
		out.Until = rec.Until
	}
	out.Queries, err = slowQueries(ctx, engine, rec)
	return out, err
}

// lockSlow works across processes, because a unit of its own ends a recording.
func lockSlow(ctx context.Context, engine string) (unlock func(), err error) {
	if err := os.MkdirAll(slowDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(slowDir+"/"+engine+".lock", os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, fmt.Errorf("lock the slow queries of %s: %w", engine, err)
		}
		if err := sleep(ctx, startPoll); err != nil {
			f.Close()
			return nil, fmt.Errorf("another operation is still running: %w", err)
		}
	}
}

func slowState(engine string) string { return slowDir + "/" + engine + ".json" }

// readSlow returns an empty one when there never was any.
func readSlow(engine string) (rec slowRecording, err error) {
	data, err := os.ReadFile(slowState(engine))
	if errors.Is(err, fs.ErrNotExist) {
		return rec, nil
	}
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, fmt.Errorf("%s: %w", slowState(engine), err)
	}
	return rec, nil
}

func writeSlow(engine string, rec slowRecording) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return fsx.WriteFile(slowState(engine), data, 0o600, 0)
}

// endSlow puts the settings back and keeps the report. The caller holds the lock.
func endSlow(ctx context.Context, name string, rec slowRecording) error {
	engine := slowEngineOf(name)
	if err := engine.stop(ctx, rec); err != nil {
		return fmt.Errorf("stop writing down slow queries: %w", err)
	}
	found, err := slowQueries(ctx, engine, rec)
	rec.Until, rec.Queries, rec.Kept, rec.Dirty = 0, found, nil, true
	if err := errors.Join(err, writeSlow(name, rec)); err != nil {
		return err
	}
	return cleanSlow(ctx, name, rec)
}

// collectSlow also ends a recording that a restart of PostgreSQL has ended already.
func collectSlow(ctx context.Context, name string, rec slowRecording) error {
	engine := slowEngineOf(name)
	if name == "postgresql" {
		on, err := engine.recording(ctx, rec)
		if err != nil {
			return err
		}
		if !on {
			return endSlow(ctx, name, rec)
		}
	}
	changed, err := engine.collect(ctx, &rec)
	if err != nil || !changed {
		return err
	}
	return writeSlow(name, rec)
}

func cleanSlow(ctx context.Context, name string, rec slowRecording) error {
	if err := slowEngineOf(name).clean(ctx, rec); err != nil {
		return fmt.Errorf("delete the recorded queries: %w", err)
	}
	rec.Dirty = false
	return writeSlow(name, rec)
}

func closeSlow(ctx context.Context, name string, rec slowRecording) error {
	if rec.Until > 0 {
		return endSlow(ctx, name, rec)
	}
	if rec.Dirty {
		return cleanSlow(ctx, name, rec)
	}
	return nil
}

func slowQueries(ctx context.Context, engine slowEngine, rec slowRecording) ([]ops.SlowQuery, error) {
	table := &slowTable{}
	err := engine.read(ctx, rec, table)
	return table.slowest(), err
}

func unitActive(ctx context.Context, unit string) (bool, error) {
	states, err := unitStates(ctx, unit)
	return states[unit].active, err
}

func watchSlow(ctx context.Context, engine string) error {
	return exec.Detach(ctx, slowUnit+engine+".service", exec.Cmd{Bin: exec.Self, Args: []string{"slow-watch", engine}},
		"Restart=on-failure", "RestartSec=15", "MemoryMax=128M", "Nice=10")
}

func slowWatchHelper(args []string) error {
	if len(args) != 1 || !slices.Contains([]string{"mariadb", "postgresql"}, args[0]) {
		return errors.New("usage: slow-watch mariadb | postgresql")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	sampled := time.Now()
	for started := int64(0); ; {
		rec, err := readSlow(args[0])
		if err != nil {
			return err
		}
		if started == 0 {
			started = rec.Started
		}
		if rec.Started != started || rec.Until == 0 && !rec.Dirty {
			return nil
		}
		if rec.Until == 0 || slowIsOver(rec) {
			if err := lockedSlow(ctx, args[0], rec, closeSlow); err != nil {
				return err
			}
			continue
		}
		if time.Since(sampled) > slowSample {
			if err := lockedSlow(ctx, args[0], rec, collectSlow); err != nil {
				return err
			}
			sampled = time.Now()
			continue
		}
		if sleep(ctx, slowLook) != nil {
			return nil // the server shuts down; the agent goes on with it
		}
	}
}

// slowEndHelper runs when the package is removed: nobody would end a recording afterwards.
func slowEndHelper([]string) error {
	ctx, cancel := context.WithTimeout(context.Background(), slowEndTime)
	defer cancel()
	var errs []error
	for _, s := range databaseServers {
		rec, err := readSlow(s.engine)
		if err == nil && (rec.Until > 0 || rec.Dirty) {
			err = errors.Join(exec.Stop(slowUnit+s.engine+".service"), lockedSlow(ctx, s.engine, rec, closeSlow))
		}
		errs = append(errs, err)
	}
	return errors.Join(append(errs, tidyPostgres(ctx))...)
}

// slowIsOver is also true when the clock was set back.
func slowIsOver(rec slowRecording) bool {
	if now := time.Now().Unix(); now >= rec.Until || now < rec.Started {
		return true
	}
	st, err := os.Lstat(rec.Dir + "/" + rec.File)
	return err == nil && st.Size() > slowBytes
}

// lockedSlow does it unless the agent was faster.
func lockedSlow(ctx context.Context, engine string, seen slowRecording, do func(context.Context, string, slowRecording) error) error {
	ctx, cancel := context.WithTimeout(ctx, slowEndTime)
	defer cancel()
	unlock, err := lockSlow(ctx, engine)
	if err != nil {
		return err
	}
	defer unlock()
	rec, err := readSlow(engine)
	if err != nil || rec.Started != seen.Started || rec.Until != seen.Until {
		return err
	}
	return do(ctx, engine, rec)
}

// resumeSlowQueries runs when the agent starts: a restart of the server ends the unit that watches a recording.
func (a *Agent) resumeSlowQueries(ctx context.Context, audit *slog.Logger) {
	if err := tidyPostgres(ctx); err != nil && ctx.Err() == nil {
		audit.Error("tidy up the settings for slow queries", "error", clipText(err.Error()))
	}
	for _, s := range databaseServers {
		if err := a.resumeSlow(ctx, s.engine); err != nil && ctx.Err() == nil {
			audit.Error("go on with the recording of slow queries", "engine", s.engine, "error", clipText(err.Error()))
		}
	}
}

func (a *Agent) resumeSlow(ctx context.Context, engine string) error {
	if rec, err := readSlow(engine); err != nil || rec.Until == 0 && !rec.Dirty {
		return err
	}
	unlock, err := lockSlow(ctx, engine)
	if err != nil {
		return err
	}
	defer unlock()
	return keepWatch(ctx, engine)
}

func keepWatch(ctx context.Context, engine string) error {
	if watched, err := unitActive(ctx, slowUnit+engine+".service"); err != nil || watched {
		return err
	}
	return watchSlow(ctx, engine)
}

// mariadbSlowLog is what was set before.
type mariadbSlowLog struct {
	On      int    `json:"on"`
	File    string `json:"file"`
	Output  string `json:"output"`
	Seconds string `json:"seconds"`
}

const mariadbSlowFile = "bulwarkcp-slow.log" // in its data folder, where it may write on every system

type mariadbSlow struct{ mariadb }

func (m mariadbSlow) prepare(ctx context.Context, rec *slowRecording, _ bool) error {
	text, err := m.query(ctx, "SELECT JSON_OBJECT('on', @@GLOBAL.slow_query_log + 0, 'file', @@GLOBAL.slow_query_log_file, "+
		"'output', @@GLOBAL.log_output, 'seconds', CAST(@@GLOBAL.long_query_time AS CHAR));")
	if err != nil {
		return fmt.Errorf("read the settings of MariaDB: %w", err)
	}
	if err := json.Unmarshal([]byte(text), &rec.Before); err != nil {
		return fmt.Errorf("read the settings of MariaDB: %w", err)
	}
	if rec.Before.File == mariadbSlowFile { // of a recording whose state was lost
		rec.Before.On, rec.Before.File = 0, "mariadb-slow.log"
	}
	if rec.Dir, err = m.query(ctx, "SELECT @@GLOBAL.datadir;"); err != nil {
		return fmt.Errorf("find the folder of MariaDB: %w", err)
	}
	rec.File = mariadbSlowFile
	return m.clean(ctx, *rec)
}

func (m mariadbSlow) start(ctx context.Context, rec slowRecording) error {
	_, err := m.query(ctx, `SET GLOBAL slow_query_log = OFF; SET GLOBAL slow_query_log_file = %s;
SET GLOBAL log_output = 'FILE'; SET GLOBAL long_query_time = %s; SET GLOBAL slow_query_log = ON;`,
		mariadbString(mariadbSlowFile), strconv.FormatFloat(float64(rec.SlowerMS)/1000, 'f', 3, 64))
	return err
}

func (m mariadbSlow) stop(ctx context.Context, rec slowRecording) error {
	ours, err := m.recording(ctx, rec) // what was set ends with the server
	if err != nil || !ours {
		return err
	}
	seconds, err := strconv.ParseFloat(rec.Before.Seconds, 64)
	if err != nil {
		return fmt.Errorf("the time that was set before: %w", err)
	}
	on := "OFF"
	if rec.Before.On != 0 {
		on = "ON"
	}
	_, err = m.query(ctx, `SET GLOBAL slow_query_log = OFF; SET GLOBAL long_query_time = %s;
SET GLOBAL log_output = %s; SET GLOBAL slow_query_log_file = %s; SET GLOBAL slow_query_log = %s;`,
		strconv.FormatFloat(seconds, 'f', 6, 64), mariadbString(rec.Before.Output), mariadbString(rec.Before.File), on)
	return err
}

func (mariadbSlow) active(ctx context.Context) (bool, error) {
	return unitActive(ctx, "mariadb.service")
}

func (m mariadbSlow) recording(ctx context.Context, _ slowRecording) (bool, error) {
	if on, err := m.active(ctx); err != nil || !on {
		return false, err
	}
	file, err := m.query(ctx, "SELECT @@GLOBAL.slow_query_log_file;")
	return file == mariadbSlowFile, err
}

// collect: the log keeps everything.
func (mariadbSlow) collect(context.Context, *slowRecording) (bool, error) { return false, nil }

func (mariadbSlow) read(_ context.Context, rec slowRecording, into *slowTable) error {
	dir, err := os.OpenRoot(rec.Dir)
	if errors.Is(err, fs.ErrNotExist) { // the database server is gone
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := openLog(dir, rec.File)
	if err != nil || f == nil {
		return err
	}
	defer f.Close()
	return into.readMariadb(f)
}

func (mariadbSlow) clean(_ context.Context, rec slowRecording) error {
	return removeIn(rec.Dir, mariadbSlowFile)
}
