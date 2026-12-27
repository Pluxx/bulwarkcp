package server

import (
	"bufio"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/lazyre"
)

func init() { Helpers["stack-dump"] = stackDumpHelper }

const (
	// dumpsDir lies in the hidden folder of the panel, which no container can mount.
	dumpsDir = panelFolder + "/dumps"
	// The names of the databases while a dump is loaded. They belong to the panel.
	loadedDatabase   = "bcp_loading"
	replacedDatabase = "bcp_replaced"
	maxClientOutput  = 8 << 10
	unfinishedDump   = dumpsDir + "/part"
)

var dumpName = lazyre.New(`\Ar([1-9][0-9]{0,6})\.dump\z`)

type dumpCall struct {
	Action           string // dump or load
	Project, Service string
	Number, Keep     int
}

func (a *Agent) StackDump(ctx context.Context, in ops.StackDumpIn) (out ops.StackDumpOut, err error) {
	call := dumpCall{Action: "dump", Service: in.Service, Number: in.Number, Keep: in.Keep}
	return out, a.callDump(ctx, in.Name, call, &out)
}

func (a *Agent) StackLoadDump(ctx context.Context, in ops.StackLoadDumpIn) (out ops.StackLoadDumpOut, err error) {
	return out, a.callDump(ctx, in.Name, dumpCall{Action: "load", Service: in.Service, Number: in.Number}, &out)
}

func (a *Agent) callDump(ctx context.Context, name string, call dumpCall, out any) error {
	s, unlock, err := a.runningStack(ctx, name)
	if err != nil {
		return err
	}
	defer unlock()
	call.Project = s.name
	c, err := helperCall("stack-dump", call)
	if err != nil {
		return err
	}
	return s.askHelper(ctx, c, out)
}

func stackDumpHelper([]string) error {
	if os.Geteuid() == 0 {
		return errors.New("usage, as a stack user: stack-dump, with a call on stdin")
	}
	var call dumpCall
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		return fmt.Errorf("read the call: %w", err)
	}
	home, err := os.OpenRoot(os.Getenv("HOME"))
	if err != nil {
		return err
	}
	defer home.Close()
	ctx, cancel := helperContext()
	defer cancel()
	db, err := findPostgres(ctx, call.Project, call.Service)
	if err != nil {
		return answer(nil, err)
	}
	switch call.Action {
	case "dump":
		size, err := db.dump(ctx, home, call.Number, call.Keep)
		return answer(ops.StackDumpOut{Size: size}, err)
	case "load":
		return answer(ops.StackLoadDumpOut{}, db.load(ctx, home, call.Number))
	}
	return errors.New("unknown action")
}

// appDatabase is a container with the official image. Its variables say who may do everything in it.
type appDatabase struct{ container, user, password, database string }

func findPostgres(ctx context.Context, project, service string) (db appDatabase, err error) {
	list, err := dockerContainers(ctx, []string{
		"com.docker.compose.project=" + project, "com.docker.compose.service=" + service, "com.docker.compose.oneoff=False",
	})
	if err != nil {
		return db, fmt.Errorf("look for the database: %w", err)
	}
	if len(list) == 0 {
		return db, proto.Errorf("conflict", "the database (service %s) is not running", service)
	}
	var found struct{ Config struct{ Env []string } }
	if err := dockerJSON(ctx, "GET", "/containers/"+list[0].ID+"/json", nil, &found); err != nil {
		return db, fmt.Errorf("look at the database: %w", err)
	}
	return postgresFrom(list[0].ID, found.Config.Env), nil
}

// postgresFrom has the same defaults as the image.
func postgresFrom(container string, env []string) appDatabase {
	values := map[string]string{}
	for _, e := range env {
		name, value, _ := strings.Cut(e, "=")
		values[name] = value
	}
	user := cmp.Or(values["POSTGRES_USER"], "postgres")
	return appDatabase{container: container, user: user, password: values["POSTGRES_PASSWORD"], database: cmp.Or(values["POSTGRES_DB"], user)}
}

// run starts a client inside the container, where it talks to the server over its socket. No shell and no secret in the arguments.
func (db appDatabase) run(ctx context.Context, stdin io.Reader, stdout io.Writer, command ...string) error {
	var created struct {
		ID string `json:"Id"`
	}
	err := dockerJSON(ctx, "POST", "/containers/"+db.container+"/exec", map[string]any{
		"AttachStdin": stdin != nil, "AttachStdout": true, "AttachStderr": true, "Cmd": command,
		"Env": []string{"PGPASSWORD=" + db.password, "PGUSER=" + db.user, "PGCONNECT_TIMEOUT=20"},
	}, &created)
	if err != nil {
		return err
	}
	conn, resp, err := dockerRequest(ctx, "POST", "/exec/"+created.ID+"/start", map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		return err
	}
	defer conn.Close()
	sent := make(chan error, 1)
	go func() {
		var err error
		if stdin != nil {
			_, err = io.Copy(conn, stdin)
		}
		sent <- errors.Join(err, conn.CloseWrite())
	}()
	messages := &tailBuffer{max: maxClientOutput}
	if err := splitFrames(stdout, messages, resp); err != nil {
		return fmt.Errorf("talk to %s: %w", command[0], err)
	}
	var done struct {
		ExitCode int
		Running  bool
	}
	if err := dockerJSON(ctx, "GET", "/exec/"+created.ID+"/json", nil, &done); err != nil {
		return err
	}
	if done.ExitCode != 0 || done.Running {
		return proto.Errorf("failed", "%s failed (exit %d): %s", command[0], done.ExitCode, clamped(strings.TrimSpace(messages.String())))
	}
	if stdin == nil {
		return nil
	}
	return <-sent // the client was content, so it has read everything
}

// splitFrames keeps apart what copyFrames joins.
func splitFrames(stdout, stderr io.Writer, in io.Reader) error {
	const errorStream = 2
	var header [8]byte
	for {
		if _, err := io.ReadFull(in, header[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		out := stdout
		if header[0] == errorStream {
			out = stderr
		}
		if _, err := io.CopyN(out, in, int64(binary.BigEndian.Uint32(header[4:]))); err != nil {
			return err
		}
	}
}

func dumpFile(number int) string { return dumpsDir + "/r" + strconv.Itoa(number) + ".dump" }

// dump replaces the file of a release only by a complete one.
func (db appDatabase) dump(ctx context.Context, home *os.Root, number, keep int) (size int64, err error) {
	if err := home.MkdirAll(dumpsDir, 0o700); err != nil {
		return 0, err
	}
	if err := removeUnfinished(home); err != nil {
		return 0, err
	}
	file, err := home.OpenFile(unfinishedDump, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	bound := &roomWriter{Writer: file, folder: home.Name()}
	err = db.run(ctx, nil, bound, "pg_dump", "--format=custom", "--dbname="+db.database)
	if err == nil {
		err = file.Sync()
	}
	if err != nil {
		return 0, errors.Join(fmt.Errorf("save the database: %w", err), home.Remove(unfinishedDump))
	}
	st, err := file.Stat()
	if err != nil {
		return 0, err
	}
	if err := home.Rename(unfinishedDump, dumpFile(number)); err != nil {
		return 0, err
	}
	newest, err := newestDumps(home, number, keep)
	if err != nil {
		return 0, err
	}
	_, err = removeDumps(home, func(n int) bool { return slices.Contains(newest, n) })
	return st.Size(), err
}

// newestDumps always has the one that was just made, even if older releases have higher numbers.
func newestDumps(home *os.Root, made, keep int) ([]int, error) {
	numbers, err := listDumps(home)
	if err != nil {
		return nil, err
	}
	numbers = slices.DeleteFunc(numbers, func(n int) bool { return n == made })
	slices.SortFunc(numbers, func(a, b int) int { return b - a })
	return append([]int{made}, numbers[:min(max(keep-1, 0), len(numbers))]...), nil
}

func listDumps(home *os.Root) (numbers []int, err error) {
	entries, err := fs.ReadDir(home.FS(), dumpsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the saved databases: %w", err)
	}
	for _, e := range entries {
		if m := dumpName.FindStringSubmatch(e.Name()); m != nil {
			number, _ := strconv.Atoi(m[1]) // only digits
			numbers = append(numbers, number)
		}
	}
	return numbers, nil
}

func pruneDumps(home string, keep func(number int) bool) (freed int64, err error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	if err := removeUnfinished(root); err != nil {
		return 0, err
	}
	return removeDumps(root, keep)
}

// removeUnfinished deletes what a helper that was killed has left. The lock of the stack keeps a dump that still runs out of this.
func removeUnfinished(home *os.Root) error {
	if err := home.Remove(unfinishedDump); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete an unfinished dump: %w", err)
	}
	return nil
}

func removeDumps(home *os.Root, keep func(number int) bool) (freed int64, err error) {
	numbers, err := listDumps(home)
	if err != nil {
		return 0, err
	}
	for _, n := range numbers {
		if keep(n) {
			continue
		}
		st, err := home.Lstat(dumpFile(n))
		if err == nil {
			err = home.Remove(dumpFile(n))
		}
		if err != nil {
			return freed, fmt.Errorf("delete the saved database of release %d: %w", n, err)
		}
		freed += st.Size()
	}
	return freed, nil
}

// roomWriter stops before the disk of the server is full, because the live databases stop then.
type roomWriter struct {
	io.Writer
	folder string
	since  int64
}

const dumpStep = 32 << 20

func (w *roomWriter) Write(p []byte) (int, error) {
	if w.since == 0 || w.since >= dumpStep {
		free, err := space(w.folder)
		if err != nil {
			return 0, err
		}
		if free < diskReserve {
			return 0, proto.Errorf("failed", "less than %d MB are free on the disk of the server", diskReserve>>20)
		}
		w.since = 0
	}
	w.since += int64(len(p))
	return w.Writer.Write(p)
}

// loadScript* get the names as variables of psql, which quotes them. template0 has the encoding and the order of the cluster, like the
// database that the image makes.
const (
	loadScriptPrepare = `DROP DATABASE IF EXISTS :"loading";
CREATE DATABASE :"loading" TEMPLATE template0;
`
	// The two names change together or not at all.
	loadScriptSwap = `SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity WHERE datname = :'live' AND pid <> pg_backend_pid();
DROP DATABASE IF EXISTS :"replaced";
BEGIN;
ALTER DATABASE :"live" RENAME TO :"replaced";
ALTER DATABASE :"loading" RENAME TO :"live";
COMMIT;
`
	loadScriptEnd = `DROP DATABASE IF EXISTS :"loading";
DROP DATABASE IF EXISTS :"replaced";
`
	swapTries = 5
)

// load fills a new database and only then puts it in the place of the live one.
func (db appDatabase) load(ctx context.Context, home *os.Root, number int) error {
	file, err := home.Open(dumpFile(number))
	if errors.Is(err, fs.ErrNotExist) {
		return proto.Errorf("not_found", "there is no saved database of release %d", number)
	}
	if err != nil {
		return err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return err
	}
	if db.database == loadedDatabase || db.database == replacedDatabase {
		return proto.Errorf("conflict", "the database %q can't be replaced", clamped(db.database))
	}
	if free, err := space(home.Name()); err != nil {
		return err
	} else if free-diskReserve < st.Size() {
		return proto.Errorf("conflict", "there is not enough free disk space for a second copy of the database")
	}
	if err := db.sql(ctx, loadScriptPrepare); err != nil {
		return fmt.Errorf("make a new database: %w", err)
	}
	err = db.run(ctx, bufio.NewReaderSize(file, 256<<10), io.Discard, "pg_restore", "--exit-on-error", "--no-password", "--dbname="+loadedDatabase)
	if err == nil {
		err = db.swap(ctx)
	}
	if err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), runEndTime)
		defer cancel()
		if undoErr := db.sql(undo, `DROP DATABASE IF EXISTS :"loading";`); undoErr != nil {
			note("The half loaded database could not be deleted; the next time it will be: %v", undoErr)
		}
		return proto.Errorf("failed", "the saved database could not be loaded, the live one is unchanged: %v", err)
	}
	if err := db.sql(ctx, loadScriptEnd); err != nil {
		note("The old database could not be deleted; the next time it will be: %v", err)
	}
	return nil
}

// swap tries again when a program connects at the wrong moment.
func (db appDatabase) swap(ctx context.Context) (err error) {
	for range swapTries {
		if err = db.sql(ctx, loadScriptSwap); err == nil || ctx.Err() != nil {
			return err
		}
	}
	return err
}

// maintenance is a database that is always there and is not the live one.
func (db appDatabase) maintenance() string {
	if db.database == "postgres" {
		return "template1"
	}
	return "postgres"
}

func (db appDatabase) sql(ctx context.Context, script string) error {
	return db.run(ctx, strings.NewReader(script), io.Discard, "psql", "--no-psqlrc", "--quiet", "--no-password", "--set=ON_ERROR_STOP=1",
		"--set=live="+db.database, "--set=loading="+loadedDatabase, "--set=replaced="+replacedDatabase, "--dbname="+db.maintenance(), "--file=-")
}
