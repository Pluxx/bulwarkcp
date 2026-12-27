package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
)

func (s *Server) fromGit(ctx context.Context, siteID int64) (bool, error) {
	_, err := s.Store.GetGitDeploy(ctx, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Server) GetComposer(ctx context.Context, in apigen.GetComposerRequestObject) (apigen.GetComposerResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	git, err := s.fromGit(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	row, err := s.Store.GetComposerProject(ctx, site.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return apigen.GetComposer200JSONResponse{
		Found: row.Folder != "", Git: git, CheckedAt: row.CheckedAt,
		Packages: mapAll(fromJSON[[]ops.ComposerPackage](row.Packages), func(p ops.ComposerPackage) apigen.ComposerPackage {
			return apigen.ComposerPackage{Name: p.Name, Current: p.Current, Newest: p.Newest, Latest: p.Latest}
		}),
	}, nil
}

func (s *Server) UpdateComposer(ctx context.Context, in apigen.UpdateComposerRequestObject) (apigen.UpdateComposerResponseObject, error) {
	site, err := s.appSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return nil, err
	}
	if c.Kind != "php" {
		return nil, problem(http.StatusConflict, "conflict", "Composer belongs to PHP sites.")
	}
	page := deref(in.Body.CheckPath)
	if page != "" && (strings.HasPrefix(page, "//") || errors.Join(validate.URLPath(page), validate.EscapedPaths([]string{page})) != nil) {
		return nil, badInput("check_path", "Use a path such as /shop.")
	}
	if in.Body.Install {
		git, err := s.fromGit(ctx, site.ID)
		if err != nil {
			return nil, err
		}
		if git {
			return nil, problem(http.StatusConflict, "conflict", "This site is deployed from Git. Update the packages in the repository, or the next deploy brings the old ones back.")
		}
	}
	note(ctx, "install", in.Body.Install)
	ref, err := s.enqueue(ctx, jobs.ComposerSpec(site, in.Body.Install, page))
	return apigen.UpdateComposer202JSONResponse(ref), err
}
