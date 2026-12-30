package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/dbmemory"
	"bulwarkcp/internal/lazyre"
)

const (
	mariadbMemoryFile  = "/etc/mysql/mariadb.conf.d/90-bulwarkcp.cnf"
	postgresMemoryFile = "90-bulwarkcp.conf"
	databaseRestart    = 5 * time.Minute
	databaseAnswer     = 30 * time.Second
)

func init() { Helpers["postgres-memory"] = postgresMemoryHelper }

// memoryChange writes the size and returns the way back. changed: false when it was there already.
type memoryChange struct {
	unit  string
	write func(ctx context.Context, mb int) (changed bool, undo func(context.Context) error, err error)
	bytes string // the query for the size in use
}

func (a *Agent) DBMemory(ctx context.Context, in ops.DBMemoryIn) (out ops.DBMemoryOut, err error) {
	unlock, err := a.locks.lock(ctx, "db:"+in.Engine)
	if err != nil {
		return out, err
	}
	defer unlock()
	server, err := dbmemory.ServerMB()
	if err != nil {
		return out, err
	}
	mb, ok := dbmemory.Find(server, in.Profile)
	if !ok {
		return out, proto.Errorf("invalid", "this server has too little memory for the profile %s", in.Profile)
	}
	change, err := memoryChangeOf(in.Engine)
	if err != nil {
		return out, err
	}
	states, err := unitStates(ctx, change.unit)
	if err != nil {
		return out, err
	}
	if !states[change.unit].active {
		return out, proto.Errorf("conflict", "%s is not running", in.Engine)
	}
	written := mb
	if in.Profile == dbmemory.Small {
		written = 0 // no file
	}
	return ops.DBMemoryOut{MB: mb}, change.apply(ctx, engine(in.Engine), written)
}

// FitDatabaseMemory runs when the agent starts. A profile is a quarter of the memory at most, so more than half means that the server
// has become smaller, and the database server might not start anymore.
func (a *Agent) FitDatabaseMemory(ctx context.Context) error {
	server, err := dbmemory.ServerMB()
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range []string{"mariadb", "postgresql"} {
		if writtenMemory(name) > server/2 {
			errs = append(errs, a.dropDatabaseMemory(ctx, name))
		}
	}
	return errors.Join(errs...)
}

func (a *Agent) dropDatabaseMemory(ctx context.Context, name string) error {
	unlock, err := a.locks.lock(ctx, "db:"+name)
	if err != nil {
		return err
	}
	defer unlock()
	change, err := memoryChangeOf(name)
	if err != nil {
		return err
	}
	service := name + ".service"
	states, err := unitStates(ctx, service)
	if err != nil {
		return err
	}
	if !states[service].enabled { // switched off; it must not come back through this
		_, _, err = change.write(ctx, 0)
		return err
	}
	return change.apply(ctx, engine(name), 0)
}

// writtenMemory is the size in the panel's config file, or 0 without one.
func writtenMemory(name string) int {
	file, size := mariadbMemoryFile, mariadbBuffers
	if name == "postgresql" {
		cluster, err := postgresCluster("/etc/postgresql")
		if err != nil {
			return 0
		}
		file, size = cluster.confDir()+"/"+postgresMemoryFile, sharedBuffers
	}
	dir, err := os.OpenRoot(filepath.Dir(file))
	if err != nil {
		return 0
	}
	defer dir.Close()
	f, err := openLog(dir, filepath.Base(file)) // postgres owns the folder of its file
	if err != nil || f == nil {
		return 0
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return 0
	}
	return sizeIn(size, content)
}

func memoryChangeOf(engine string) (memoryChange, error) {
	if engine == "mariadb" {
		return memoryChange{unit: "mariadb.service", write: writeMariadbMemory, bytes: "SELECT @@innodb_buffer_pool_size;"}, nil
	}
	cluster, err := postgresCluster("/etc/postgresql")
	return memoryChange{
		unit: "postgresql@" + cluster.version + "-" + cluster.name + ".service", write: cluster.writeMemory,
		bytes: "SELECT setting::bigint * 8192 FROM pg_settings WHERE name = 'shared_buffers';",
	}, err
}

func (c memoryChange) apply(ctx context.Context, e dbEngine, mb int) error {
	changed, undo, err := c.write(ctx, mb)
	if err != nil {
		return fmt.Errorf("write the memory of %s: %w", c.unit, err)
	}
	if !changed {
		return nil
	}
	progress(ctx, "Restarting %s", c.unit)
	if err = c.restart(ctx, e, mb); err == nil {
		return nil
	}
	progress(ctx, "Going back to the previous memory")
	back, cancel := context.WithTimeout(context.WithoutCancel(ctx), databaseRestart)
	defer cancel()
	if undoErr := undo(back); undoErr != nil {
		return errors.Join(err, fmt.Errorf("going back: %w", undoErr))
	}
	if undoErr := c.restart(back, e, 0); undoErr != nil {
		return errors.Join(err, fmt.Errorf("going back: %w", undoErr))
	}
	return err
}

// restart proves that the server answers and really uses the size. mb 0 accepts any.
func (c memoryChange) restart(ctx context.Context, e dbEngine, mb int) error {
	_ = systemctl(ctx, "reset-failed", c.unit)
	if err := systemctl(ctx, "restart", c.unit); err != nil {
		return unitError(ctx, c.unit, "The database server did not start")
	}
	var size int
	var err error
	for deadline := time.Now().Add(databaseAnswer); ; {
		if size, err = databaseNumber(ctx, e, c.bytes); err == nil {
			break
		}
		if time.Now().After(deadline) {
			return errors.Join(unitError(ctx, c.unit, "The database server does not answer"), err)
		}
		if err := sleep(ctx, startPoll); err != nil {
			return err
		}
	}
	if mb > 0 && size>>20 != mb {
		return proto.Errorf("conflict", "the database server uses %d MB instead of %d MB, so another config file decides about it", size>>20, mb)
	}
	return nil
}

func databaseNumber(ctx context.Context, e dbEngine, sql string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, databaseAnswer)
	defer cancel()
	return sqlCount(e.query(ctx, "%s", sql))
}

func writeMariadbMemory(_ context.Context, mb int) (changed bool, undo func(context.Context) error, err error) {
	var tx fsx.Txn
	if mb == 0 {
		changed, err = tx.Remove(mariadbMemoryFile)
	} else {
		content := fmt.Sprintf("# Managed by BulwarkCP; changes are overwritten.\n[mariadbd]\ninnodb_buffer_pool_size = %dM\n", mb)
		changed, err = tx.Write(mariadbMemoryFile, []byte(content), 0o644, 0)
	}
	return changed, func(context.Context) error { return tx.Rollback() }, err
}

type cluster struct{ version, name string }

func (c cluster) confDir() string { return "/etc/postgresql/" + c.version + "/" + c.name + "/conf.d" }

var clusterPath = lazyre.New(`/([0-9]{1,2})/([a-z][a-z0-9_]{0,31})/postgresql\.conf\z`)

// postgresCluster finds the one that Debian creates. With several, nobody can say which one is meant.
func postgresCluster(dir string) (cluster, error) {
	files, err := filepath.Glob(dir + "/*/*/postgresql.conf")
	if err != nil {
		return cluster{}, err
	}
	if len(files) == 0 {
		return cluster{}, proto.Errorf("not_found", "postgresql is not installed")
	}
	m := clusterPath.FindStringSubmatch(files[0])
	if len(files) > 1 || m == nil {
		return cluster{}, proto.Errorf("conflict", "this server has several PostgreSQL clusters or one with another name, so its memory has to be set by hand")
	}
	return cluster{version: m[1], name: m[2]}, nil
}

// writeMemory works as postgres, because the folder belongs to that user.
func (c cluster) writeMemory(ctx context.Context, mb int) (changed bool, undo func(context.Context) error, err error) {
	write := func(ctx context.Context, mb int) (int, error) {
		text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"postgres-memory", c.version, c.name, strconv.Itoa(mb)}, User: "postgres"})
		return firstNumber(text), err
	}
	before, err := write(ctx, mb)
	return before != mb, func(ctx context.Context) error { _, err := write(ctx, before); return err }, err
}

var number = lazyre.New(`[0-9]+`)

func firstNumber(text string) int {
	n, _ := strconv.Atoi(number.FindString(text))
	return n
}

var (
	sharedBuffers  = lazyre.New(`(?m)^shared_buffers = ([0-9]{1,6})MB$`)
	mariadbBuffers = lazyre.New(`(?m)^innodb_buffer_pool_size = ([0-9]{1,6})M$`)
)

func sizeIn(line *lazyre.Regexp, content []byte) int {
	m := line.FindSubmatch(content)
	if m == nil {
		return 0
	}
	mb, _ := strconv.Atoi(string(m[1]))
	return mb
}

func isCluster(version, name string) bool {
	path := "/" + version + "/" + name + "/postgresql.conf"
	return clusterPath.FindString(path) == path
}

// postgresMemoryHelper replaces the panel's config file and prints the size that it had, or 0 without a file.
func postgresMemoryHelper(args []string) error {
	if len(args) != 3 || !isCluster(args[0], args[1]) {
		return errors.New("usage: postgres-memory <version> <cluster> <mb>")
	}
	mb, err := strconv.Atoi(args[2])
	if err != nil || mb < 0 {
		return errors.New("not a size")
	}
	if os.Geteuid() == 0 {
		return errors.New("refusing to run as root")
	}
	before, err := replacePostgresMemory(cluster{args[0], args[1]}.confDir(), mb)
	if err != nil {
		return err
	}
	fmt.Println(before)
	return nil
}

func replacePostgresMemory(dir string, mb int) (before int, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	old, err := root.ReadFile(postgresMemoryFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	before = sizeIn(sharedBuffers, old)
	if mb == 0 {
		if err := root.Remove(postgresMemoryFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
		return before, nil
	}
	const next = "." + postgresMemoryFile + ".tmp" // PostgreSQL skips names that start with a dot
	content := fmt.Sprintf("# Managed by BulwarkCP; changes are overwritten.\nshared_buffers = %dMB\n", mb)
	if err := root.WriteFile(next, []byte(content), 0o644); err != nil {
		return 0, err
	}
	return before, root.Rename(next, postgresMemoryFile)
}
