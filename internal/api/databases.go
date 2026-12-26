package api

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/ldb"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

var ldbSecretFile = ldb.SecretFile // tests replace it

var engineTitles = map[string]string{"mariadb": "MariaDB", "postgresql": "PostgreSQL"}

func canDatabase(ctx context.Context, d db.Database) bool {
	if d.SiteID == nil {
		return who(ctx).AllSites()
	}
	return who(ctx).CanSite(*d.SiteID)
}

// database loads a database the caller may use.
func (s *Server) database(ctx context.Context, id int64) (db.Database, error) {
	d, err := s.Store.GetDatabase(ctx, id)
	if err != nil {
		return d, notFoundOr(err)
	}
	if !canDatabase(ctx, d) {
		return d, errNotFound
	}
	from(ctx).siteID = d.SiteID
	note(ctx, "database", d.Name)
	return d, nil
}

// databaseJob enqueues work on a database, in order with everything else that changes its site.
func (s *Server) databaseJob(ctx context.Context, id int64, kind, title string, args jobs.DatabaseArgs) (apigen.JobRef, error) {
	d, err := s.database(ctx, id)
	if err != nil {
		return apigen.JobRef{}, err
	}
	if d.State != jobs.DatabaseActive && kind != "database.drop" {
		return apigen.JobRef{}, problem(http.StatusConflict, "conflict", "This database isn't ready. Wait for its job, or drop it and create it again.")
	}
	lock := "system"
	if d.SiteID != nil {
		site, err := s.Store.GetSite(ctx, *d.SiteID)
		if err != nil {
			return apigen.JobRef{}, err
		}
		if site.State == "trashed" {
			return apigen.JobRef{}, problem(http.StatusConflict, "conflict", "The site of this database is in the trash. Restore the site first.")
		}
		lock = jobs.SiteLock(site.ID)
	} else if kind == "database.dump" || kind == "database.import" {
		return apigen.JobRef{}, problem(http.StatusConflict, "conflict", "This database belongs to no site, so there is no folder for dumps.")
	}
	args.DatabaseID = d.ID
	return s.enqueue(ctx, jobs.Spec{Kind: kind, Title: title + " " + d.Name, Lock: lock, SiteID: d.SiteID, Args: args})
}

func (s *Server) ListDatabases(ctx context.Context, in apigen.ListDatabasesRequestObject) (apigen.ListDatabasesResponseObject, error) {
	rows, err := s.Store.ListDatabases(ctx)
	out := apigen.ListDatabases200JSONResponse{}
	for _, d := range rows {
		if !canDatabase(ctx, d) || (in.Params.SiteID != nil && (d.SiteID == nil || *d.SiteID != *in.Params.SiteID)) {
			continue
		}
		out = append(out, apigen.Database{
			ID: d.ID, Engine: apigen.DatabaseEngine(d.Engine), Name: d.Name, Username: d.Username, Size: d.Size, State: d.State, CreatedAt: d.CreatedAt, SiteID: d.SiteID,
		})
	}
	return out, err
}

func (s *Server) engineInstalled(ctx context.Context, engine string) error {
	_, err := s.Agent.DBList(ctx, ops.DBListIn{Engine: engine})
	if ops.ErrorCode(err) == "not_found" {
		return problem(http.StatusConflict, "engine_missing", "%s isn't installed. An admin can install it under Server, Components.", engineTitles[engine])
	}
	return err
}

func (s *Server) CreateDatabase(ctx context.Context, in apigen.CreateDatabaseRequestObject) (apigen.CreateDatabaseResponseObject, error) {
	engine, name := string(in.Body.Engine), in.Body.Name
	if engineTitles[engine] == "" {
		return nil, badInput("engine", "Choose MariaDB or PostgreSQL.")
	}
	if err := validate.DBName(name); err != nil {
		return nil, badInput("name", "%s", sentence(err))
	}
	if in.Body.SiteID == nil {
		return nil, badInput("site_id", "Choose the site that uses the database. Its dumps and backups are stored there.")
	}
	if !who(ctx).CanSite(*in.Body.SiteID) {
		return nil, errNotFound
	}
	site, err := s.site(ctx, *in.Body.SiteID, false)
	if err != nil {
		return nil, err
	}
	from(ctx).siteID = &site.ID
	note(ctx, "database", name)
	if err := s.engineInstalled(ctx, engine); err != nil {
		return nil, err
	}
	var jobID int64
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		if customer := who(ctx).Customer; customer != nil {
			if err := roomForDatabase(ctx, q, *customer); err != nil {
				return err
			}
		}
		d, err := jobs.AddDatabase(ctx, q, s.Box, site.ID, engine, name)
		if errors.Is(err, jobs.ErrDatabaseName) {
			return badInput("name", "A database with this name exists already.")
		}
		if err != nil {
			return err
		}
		jobID, err = s.enqueueIn(ctx, q, jobs.Spec{
			Kind: "database.create", Title: "Create database " + name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID, Args: jobs.DatabaseArgs{DatabaseID: d.ID},
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	s.announce(ctx, jobID)
	return apigen.CreateDatabase202JSONResponse{JobID: jobID}, nil
}

func (s *Server) DropDatabase(ctx context.Context, in apigen.DropDatabaseRequestObject) (apigen.DropDatabaseResponseObject, error) {
	ref, err := s.databaseJob(ctx, in.ID, "database.drop", "Drop database", jobs.DatabaseArgs{})
	return apigen.DropDatabase202JSONResponse(ref), err
}

func (s *Server) DumpDatabase(ctx context.Context, in apigen.DumpDatabaseRequestObject) (apigen.DumpDatabaseResponseObject, error) {
	ref, err := s.databaseJob(ctx, in.ID, "database.dump", "Dump database", jobs.DatabaseArgs{})
	return apigen.DumpDatabase202JSONResponse(ref), err
}

const dumpFolder = "backups/"

func (s *Server) ListDumps(ctx context.Context, in apigen.ListDumpsRequestObject) (apigen.ListDumpsResponseObject, error) {
	site, err := s.files(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	res, err := s.Agent.DBDumps(agentCtx(ctx), ops.DBDumpsIn{Site: site})
	if err != nil {
		return nil, err
	}
	return apigen.ListDumps200JSONResponse{Truncated: res.Truncated, Dumps: mapAll(res.Entries, func(e ops.FileEntry) apigen.Dump {
		return apigen.Dump{Path: dumpFolder + e.Name, Size: e.Size, ModifiedAt: e.Modified}
	})}, nil
}

func (s *Server) DownloadDump(ctx context.Context, in apigen.DownloadDumpRequestObject) (apigen.DownloadDumpResponseObject, error) {
	site, err := s.files(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	name, ok := strings.CutPrefix(in.Params.Path, dumpFolder)
	if !ok || validate.FilePath(name) != nil || strings.Contains(name, "/") {
		return nil, badInput("path", "Choose one of the dumps of this site.")
	}
	note(ctx, "path", in.Params.Path)
	body, err := newDownload(func(offset int64) (ops.FileReadOut, error) {
		out, err := s.Agent.DBDumpRead(agentCtx(ctx), ops.DBDumpReadIn{Site: site, Name: name, Offset: offset, Length: chunkSize})
		return ops.FileReadOut{Data: out.Data, Size: out.Size, ETag: out.ETag}, err
	})
	if err != nil {
		return nil, err
	}
	return attachment{name: name, body: body}, nil
}

func (s *Server) ImportDatabase(ctx context.Context, in apigen.ImportDatabaseRequestObject) (apigen.ImportDatabaseResponseObject, error) {
	path := strings.TrimPrefix(in.Body.Path, "/")
	if err := validate.RelPath(path); err != nil {
		return nil, badInput("path", "%s", sentence(err))
	}
	if !strings.HasPrefix(path, "app/") && !strings.HasPrefix(path, "backups/") {
		return nil, badInput("path", "Choose a file below app/ or backups/ of the site.")
	}
	note(ctx, "path", path)
	ref, err := s.databaseJob(ctx, in.ID, "database.import", "Import into database", jobs.DatabaseArgs{Path: path})
	return apigen.ImportDatabase202JSONResponse(ref), err
}

func (s *Server) ShowDatabasePassword(ctx context.Context, in apigen.ShowDatabasePasswordRequestObject) (apigen.ShowDatabasePasswordResponseObject, error) {
	d, err := s.database(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	password, err := jobs.DatabasePassword(s.Box, d)
	return apigen.ShowDatabasePassword200JSONResponse{Password: password}, err
}

func (s *Server) ResetDatabasePassword(ctx context.Context, in apigen.ResetDatabasePasswordRequestObject) (apigen.ResetDatabasePasswordResponseObject, error) {
	ref, err := s.databaseJob(ctx, in.ID, "database.password", "New password for database", jobs.DatabaseArgs{Password: secrets.Token()})
	return apigen.ResetDatabasePassword202JSONResponse(ref), err
}

// OpenLdb signs in as the database's own user. The browser posts the token, so the password stays out of every URL and log.
func (s *Server) OpenLdb(ctx context.Context, in apigen.OpenLdbRequestObject) (apigen.OpenLdbResponseObject, error) {
	d, err := s.database(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if d.State != jobs.DatabaseActive {
		return nil, problem(http.StatusConflict, "conflict", "This database isn't ready.")
	}
	if req := from(ctx); req.https && strings.Contains(req.host, ":") { // the page's policy can't name such an address as a target of forms
		return nil, problem(http.StatusConflict, "ldb_unavailable", "Signing in to LDB with one click doesn't work at an IPv6 address. Open the panel by a domain, an IPv4 address or an SSH tunnel, or open LDB on port %s and enter the password of the database.", ldb.Port)
	}
	secret, err := ldb.ReadSecret(ldbSecretFile)
	if errors.Is(err, ldb.ErrNotSetUp) {
		return nil, problem(http.StatusConflict, "ldb_missing", "LDB isn't set up on this server. An admin can install it under Server, Components.")
	}
	if err != nil {
		return nil, err
	}
	password, err := jobs.DatabasePassword(s.Box, d)
	if err != nil {
		return nil, err
	}
	token, err := ldb.Token(secret, ldb.Login{Preset: d.Engine, User: d.Username, Password: password, Database: d.Name}, time.Now())
	return apigen.OpenLdb200JSONResponse{URL: ldbURL(from(ctx)), Token: token}, err
}

// ldbURL: LDB answers on its own port, under the panel's name or on IPv4 loopback for SSH tunnels.
func ldbURL(r *request) string {
	if r.https {
		return "https://" + r.host + ":" + ldb.Port + "/sso.php"
	}
	host := r.host
	if ip, err := netip.ParseAddr(host); host != "localhost" && (err != nil || !ip.Is4() || !ip.IsLoopback()) { // tunnels to two servers have an address each
		host = "127.0.0.1"
	}
	return "http://" + host + ":" + ldb.TunnelPort + "/sso.php"
}
