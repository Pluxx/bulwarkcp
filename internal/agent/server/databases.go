package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

// dbEngine is what the operations need from a database server. Names and passwords arrive validated.
type dbEngine interface {
	system() []string
	query(ctx context.Context, format string, args ...any) (string, error)
	list(ctx context.Context) ([]ops.DBInfo, error)
	hasDatabase(ctx context.Context, name string) (bool, error)
	// userState reports whether a user exists and whether it is one of ours: without any right beyond its database.
	userState(ctx context.Context, user string) (exists, managed bool, err error)
	// strangers counts links between the database and other users, or the user and other databases.
	strangers(ctx context.Context, name, user string) (int, error)
	create(ctx context.Context, name, user, password string) error
	password(ctx context.Context, user, password string) error
	drop(ctx context.Context, name, user string) error
	dump(name string) exec.Cmd
}

func engine(name string) dbEngine {
	if name == "postgresql" {
		return postgres{}
	}
	return mariadb{}
}

func (a *Agent) DBList(ctx context.Context, in ops.DBListIn) (out ops.DBListOut, err error) {
	e := engine(in.Engine)
	all, err := e.list(ctx)
	out.Databases = slices.DeleteFunc(all, func(d ops.DBInfo) bool { return slices.Contains(e.system(), d.Name) })
	return out, installed(in.Engine, err)
}

func databaseBytes(ctx context.Context, e dbEngine, name string) (int64, error) {
	all, err := e.list(ctx)
	if i := slices.IndexFunc(all, func(d ops.DBInfo) bool { return d.Name == name }); i >= 0 {
		return all[i].Size, err
	}
	return 0, err
}

// installed turns "no such program" into a clear message.
func installed(engine string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return proto.Errorf("not_found", "%s is not installed", engine)
	}
	return err
}

func (a *Agent) DBCreate(ctx context.Context, in ops.DBCreateIn) (out ops.DBCreateOut, err error) {
	unlock, err := a.locks.lock(ctx, "db:"+in.Engine)
	if err != nil {
		return out, err
	}
	defer unlock()
	e := engine(in.Engine)
	found, err := e.hasDatabase(ctx, in.Name)
	if err != nil {
		return out, installed(in.Engine, err)
	}
	if found || slices.Contains(e.system(), in.Name) {
		return out, proto.Errorf("conflict", "a database named %s exists already", in.Name)
	}
	if found, _, err = e.userState(ctx, in.User); err != nil {
		return out, err
	}
	if found {
		return out, proto.Errorf("conflict", "a database user named %s exists already", in.User)
	}
	if err := e.create(ctx, in.Name, in.User, in.Password); err != nil {
		// Neither existed a moment ago, so both are ours. The caller may be gone, which must not stop the cleanup.
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		return out, errors.Join(err, e.drop(undo, in.Name, in.User))
	}
	return out, nil
}

func (a *Agent) DBPassword(ctx context.Context, in ops.DBPasswordIn) (out ops.DBPasswordOut, err error) {
	unlock, err := a.locks.lock(ctx, "db:"+in.Engine)
	if err != nil {
		return out, err
	}
	defer unlock()
	e := engine(in.Engine)
	found, managed, err := e.userState(ctx, in.User)
	if err != nil {
		return out, installed(in.Engine, err)
	}
	if !found {
		return out, proto.Errorf("not_found", "there is no database user named %s", in.User)
	}
	if !managed {
		return out, notManaged(in.User)
	}
	return out, e.password(ctx, in.User, in.Password)
}

func notManaged(user string) error {
	return proto.Errorf("denied", "%s has administrative rights and can't be changed here", user)
}

// DBDrop succeeds when nothing is left to drop, so a job can repeat it.
func (a *Agent) DBDrop(ctx context.Context, in ops.DBDropIn) (out ops.DBDropOut, err error) {
	unlock, err := a.locks.lock(ctx, "db:"+in.Engine)
	if err != nil {
		return out, err
	}
	defer unlock()
	e := engine(in.Engine)
	if slices.Contains(e.system(), in.Name) {
		return out, proto.Errorf("denied", "%s is a system database", in.Name)
	}
	found, managed, err := e.userState(ctx, in.User)
	if err != nil {
		return out, installed(in.Engine, err)
	}
	if found && !managed {
		return out, notManaged(in.User)
	}
	others, err := e.strangers(ctx, in.Name, in.User)
	if err != nil {
		return out, err
	}
	if others > 0 {
		return out, proto.Errorf("conflict", "database %s and user %s do not belong together", in.Name, in.User)
	}
	return out, e.drop(ctx, in.Name, in.User)
}

func (a *Agent) DBDump(ctx context.Context, in ops.DBDumpIn) (out ops.DBDumpOut, err error) {
	e := engine(in.Engine)
	if slices.Contains(e.system(), in.Name) {
		return out, proto.Errorf("denied", "%s is a system database", in.Name)
	}
	if err := checkSite(in.Site); err != nil {
		return out, err
	}
	found, err := e.hasDatabase(ctx, in.Name)
	if err != nil {
		return out, installed(in.Engine, err)
	}
	if !found {
		return out, proto.Errorf("not_found", "there is no database named %s", in.Name)
	}
	out.File = fmt.Sprintf("backups/%s-%s.sql.gz", in.Name, time.Now().UTC().Format("20060102T150405Z"))
	// The dump belongs to the site until it is in the backup, and is smaller than the database.
	done, err := giveRoom(ctx, in.Site, func(int64) (int64, error) { return databaseBytes(ctx, e, in.Name) })
	if err != nil {
		return out, err
	}
	defer done()
	return out, writeDump(ctx, in.Site, sitePath(in.Site)+"/"+out.File, e.dump(in.Name))
}

func (a *Agent) DBDumps(ctx context.Context, in ops.DBDumpsIn) (ops.DBDumpsOut, error) {
	return asSite[ops.DBDumpsOut](ctx, in.Site, opDumps, in)
}

func (a *Agent) DBDumpRead(ctx context.Context, in ops.DBDumpReadIn) (ops.DBDumpReadOut, error) {
	return asSite[ops.DBDumpReadOut](ctx, in.Site, opDumpRead, in)
}

func (a *Agent) DBImport(ctx context.Context, in ops.DBImportIn) (out ops.DBImportOut, err error) {
	if folder, _, _ := strings.Cut(in.Path, "/"); folder != "app" && folder != "backups" {
		return out, proto.Errorf("invalid", "path: use a file below app/ or backups/")
	}
	if err := checkSite(in.Site); err != nil {
		return out, err
	}
	if site, err := readSite(in.Site); err == nil {
		defer pagesChanged(ctx, site)
	}
	return out, importDump(ctx, in)
}
