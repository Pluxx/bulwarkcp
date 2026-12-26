package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"runtime"
	"slices"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/dbmemory"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

func (s *Server) ClearPageCache(ctx context.Context, in apigen.ClearPageCacheRequestObject) (apigen.ClearPageCacheResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return nil, err
	}
	if c.PageCache == nil || !c.PageCache.Enabled {
		return nil, problem(http.StatusConflict, "conflict", "This site has no page cache.")
	}
	if _, err := s.Agent.SitePageCacheClear(agentCtx(ctx), ops.SitePageCacheClearIn{Name: site.Name}); err != nil {
		return nil, err
	}
	return apigen.ClearPageCache204Response{}, nil
}

// roomForPageCache: the limits of all page caches count as used storage of the account. Call it before the change is stored.
func roomForPageCache(ctx context.Context, q *db.Queries, old, next apigen.SiteConfig) error {
	customer := who(ctx).Customer
	more := int64(pageCacheMB(next) - pageCacheMB(old))
	if customer == nil || more <= 0 {
		return nil
	}
	return storageFor(ctx, q, customer, more<<20)
}

func pageCacheMB(c apigen.SiteConfig) int {
	if c.PageCache == nil || !c.PageCache.Enabled {
		return 0
	}
	return c.PageCache.DiskMb
}

// withoutPerformance is for copies of a site: what costs memory and disk is a decision for each site.
// A copy with the mail of the original would write to its visitors.
func withoutPerformance(c *apigen.SiteConfig) {
	c.Performance, c.PageCache, c.Mail = nil, nil, nil
}

func (s *Server) databaseServers(ctx context.Context) ([]string, error) {
	list, err := s.Agent.ServiceList(ctx, ops.ServiceListIn{})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, engine := range []string{"mariadb", "postgresql"} {
		for _, u := range list.Services {
			if u.Name == engine && u.Installed {
				out = append(out, engine)
			}
		}
	}
	return out, nil
}

func (s *Server) GetDatabaseMemory(ctx context.Context, _ apigen.GetDatabaseMemoryRequestObject) (apigen.GetDatabaseMemoryResponseObject, error) {
	servers, err := s.databaseServers(ctx)
	if err != nil {
		return nil, err
	}
	total, err := dbmemory.ServerMB()
	if err != nil {
		return nil, err
	}
	out := apigen.DatabaseMemory{ServerMb: total, Servers: []apigen.DatabaseMemoryServer{}}
	for _, engine := range servers {
		profile, err := s.Store.GetSetting(ctx, jobs.DatabaseMemorySetting(engine))
		if errors.Is(err, sql.ErrNoRows) {
			profile, err = dbmemory.Small, nil
		}
		if err != nil {
			return nil, err
		}
		server := apigen.DatabaseMemoryServer{Engine: engine, Profile: profile}
		for _, o := range dbmemory.Options(total) {
			server.Options = append(server.Options, apigen.DatabaseMemoryOption{Profile: o.Profile, Mb: o.MB})
		}
		out.Servers = append(out.Servers, server)
	}
	return apigen.GetDatabaseMemory200JSONResponse(out), nil
}

func (s *Server) SetDatabaseMemory(ctx context.Context, in apigen.SetDatabaseMemoryRequestObject) (apigen.SetDatabaseMemoryResponseObject, error) {
	engine, profile := string(in.Body.Engine), string(in.Body.Profile)
	if !in.Body.Engine.Valid() {
		return nil, badInput("engine", "Choose MariaDB or PostgreSQL.")
	}
	total, err := dbmemory.ServerMB()
	if err != nil {
		return nil, err
	}
	if _, ok := dbmemory.Find(total, profile); !ok {
		return nil, badInput("profile", "This server has too little memory for this profile.")
	}
	servers, err := s.databaseServers(ctx)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(servers, engine) {
		return nil, problem(http.StatusConflict, "conflict", "This database server isn't installed.")
	}
	note(ctx, "engine", engine)
	note(ctx, "profile", profile)
	ref, err := s.enqueue(ctx, jobs.DatabaseMemorySpec(jobs.DatabaseMemoryArgs{Engine: engine, Profile: profile}))
	return apigen.SetDatabaseMemory202JSONResponse(ref), err
}

// suggestedLimits are for one busy site that shares the server with others.
func suggestedLimits(serverMB, cores int) apigen.SuggestedLimits {
	memory := min(max(serverMB/8, 256), 2048)
	memory -= memory % 64
	return apigen.SuggestedLimits{
		MemoryMb: memory, CPUPercent: max(100, cores*50),
		MaxChildren: max(2, min(memory/64, cores*4)), // a PHP process takes about 64 MB
	}
}

func (s *Server) suggested() *apigen.SuggestedLimits {
	total, err := dbmemory.ServerMB()
	if err != nil {
		s.Log.Warn("suggest limits", "error", err) // the rest of the page works without them
		return nil
	}
	return ptr(suggestedLimits(total, runtime.NumCPU()))
}
