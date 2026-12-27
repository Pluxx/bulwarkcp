package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"bulwarkcp/internal/advisories"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/wordfence"
)

func (s *Server) ListWordPressExtensions(ctx context.Context, in apigen.ListWordPressExtensionsRequestObject) (apigen.ListWordPressExtensionsResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, false); err != nil {
		return nil, err
	}
	row, err := s.Store.GetWordPress(ctx, in.SiteID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	holes := map[[2]string]int{}
	for _, h := range fromJSON[[]advisories.Hole](row.Holes) {
		holes[[2]string{h.Package, h.Version}]++
	}
	return apigen.ListWordPressExtensions200JSONResponse{
		Version: row.Version, CheckedAt: row.ExtensionsAt,
		Extensions: mapAll(fromJSON[[]ops.WordPressExtension](row.Extensions), func(e ops.WordPressExtension) apigen.WordPressExtension {
			name := wordfence.Software{Kind: e.Kind, Slug: e.Slug}.Name()
			return apigen.WordPressExtension{
				Kind: apigen.WordPressExtensionKind(e.Kind), Slug: e.Slug, Name: e.Name, Version: e.Version, Active: e.Active, Update: e.Update, Holes: holes[[2]string{name, e.Version}],
			}
		}),
	}, nil
}

func (s *Server) ChangeWordPressExtension(ctx context.Context, in apigen.ChangeWordPressExtensionRequestObject) (apigen.ChangeWordPressExtensionResponseObject, error) {
	change, err := extensionChange(*in.Body)
	if err != nil {
		return nil, err
	}
	site, err := s.appSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return nil, err
	}
	if c.Kind != "php" {
		return nil, problem(http.StatusConflict, "conflict", "WordPress needs a PHP site.")
	}
	if change.Action == "delete" {
		if err := s.recentlyConfirmed(ctx, who(ctx)); err != nil {
			return nil, err
		}
	}
	note(ctx, "action", change.Action)
	if change.Action != "look" {
		note(ctx, "extension", change.Kind+"/"+change.Slug)
	}
	ref, err := s.enqueue(ctx, jobs.WordPressExtensionSpec(site, change))
	return apigen.ChangeWordPressExtension202JSONResponse(ref), err
}

func extensionChange(in apigen.WordPressExtensionChange) (jobs.WordPressExtensionArgs, error) {
	out := jobs.WordPressExtensionArgs{Action: string(in.Action)}
	if !in.Action.Valid() {
		return out, badInput("action", "Choose look, activate, deactivate or delete.")
	}
	if out.Action == "look" {
		return out, nil
	}
	out.Kind, out.Slug = string(deref(in.Kind)), deref(in.Slug)
	switch {
	case in.Kind == nil || !in.Kind.Valid():
		return out, badInput("kind", "Choose plugin or theme.")
	case out.Kind == "theme" && out.Action != "delete":
		return out, badInput("action", "A theme can only be deleted here. Choose another one in WordPress.")
	case validate.WordPressSlug(out.Slug) != nil:
		return out, badInput("slug", "Name a plugin or theme from the list.")
	}
	return out, nil
}

func (s *Server) looksForWordPressHoles(ctx context.Context) (bool, error) {
	on, err := s.Store.Setting(ctx, jobs.SettingWordPressHoles)
	return on == "1", err
}

// wordPressHolesCheck is nil while the check is off: it needs a key of the owner, so its absence is no fault.
func (s *Server) wordPressHolesCheck(ctx context.Context) (*securityCheck, error) {
	if on, err := s.looksForWordPressHoles(ctx); err != nil || !on {
		return nil, err
	}
	checked, err := jobs.WordPressHolesChecked(ctx, s.deps())
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListWordPress(ctx)
	if err != nil {
		return nil, err
	}
	var affected []string
	for _, row := range rows {
		if who(ctx).CanSite(row.SiteID) && len(fromJSON[[]advisories.Hole](row.Holes)) > 0 {
			affected = append(affected, row.Name)
		}
	}
	c := newCheck("wordpress-holes", "Known holes in WordPress", "Attackers try a published hole in a plugin on every site within hours.")
	switch {
	case len(affected) > 0:
		c = c.is(stateCritical, "Sites with known holes in WordPress, a plugin or a theme: %s. The list below names the versions that fix them.", shortList(affected))
	case checked == 0:
		c = c.is(stateUnknown, "The first check hasn't finished yet.")
	case time.Since(time.Unix(checked, 0)) > holesTooOld:
		c = c.is(stateWarning, "The check hasn't worked for days. The job names the reason.")
	default:
		c = c.is(stateOK, "No WordPress site has a known hole.")
	}
	return &c, nil
}

func (s *Server) GetWordPressHoles(ctx context.Context, _ apigen.GetWordPressHolesRequestObject) (apigen.GetWordPressHolesResponseObject, error) {
	on, err := s.looksForWordPressHoles(ctx)
	if err != nil {
		return nil, err
	}
	hasKey, err := jobs.HasWordfenceKey(ctx, s.deps())
	if err != nil {
		return nil, err
	}
	checked, err := jobs.WordPressHolesChecked(ctx, s.deps())
	if err != nil {
		return nil, err
	}
	notices, err := jobs.WordPressHolesNotices(ctx, s.deps())
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListWordPress(ctx)
	if err != nil {
		return nil, err
	}
	sites := []apigen.SiteHoles{}
	for _, row := range rows {
		if row.HolesAt == 0 || !who(ctx).CanSite(row.SiteID) {
			continue
		}
		sites = append(sites, apigen.SiteHoles{
			SiteID: row.SiteID, Name: row.Name, CheckedAt: row.HolesAt, Packages: 1 + len(fromJSON[[]ops.WordPressExtension](row.Extensions)), // and WordPress itself
			Holes: mapAll(fromJSON[[]advisories.Hole](row.Holes), func(h advisories.Hole) apigen.KnownHole {
				return apigen.KnownHole{Package: h.Package, Version: h.Version, FixedIn: h.FixedIn, Title: h.Title, Cve: h.CVE, Link: h.Link, Severity: apigen.KnownHoleSeverity(h.Severity)}
			}),
		})
	}
	return apigen.GetWordPressHoles200JSONResponse{Enabled: on, KeySet: hasKey, CheckedAt: checked, Sites: sites, Notices: new(mapAll(notices, func(n wordfence.Notice) apigen.SourceNotice {
		return apigen.SourceNotice{Notice: n.Notice, License: n.License, Link: n.Link}
	}))}, nil
}

// SetWordPressHoles: a missing key keeps the stored one, an empty one removes it. Nobody can look without a key.
func (s *Server) SetWordPressHoles(ctx context.Context, in apigen.SetWordPressHolesRequestObject) (apigen.SetWordPressHolesResponseObject, error) {
	enabled, renewed := in.Body.Enabled, in.Body.Key != nil
	note(ctx, "enabled", enabled)
	note(ctx, "key_changed", renewed)
	key := strings.TrimSpace(deref(in.Body.Key))
	if strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) || len(key) > 500 {
		return nil, badInput("key", "This is no key of Wordfence.")
	}
	hasKey, err := jobs.HasWordfenceKey(ctx, s.deps())
	if err != nil {
		return nil, err
	}
	if renewed {
		hasKey = key != ""
	}
	if enabled && !hasKey {
		return nil, badInput("key", "Enter the key of Wordfence first. It is free, and nobody can look without it.")
	}
	was, err := s.looksForWordPressHoles(ctx)
	if err != nil {
		return nil, err
	}
	if renewed {
		if err := jobs.SetWordfenceKey(ctx, s.deps(), key); err != nil {
			return nil, err
		}
	}
	if err := s.Store.SetSetting(ctx, db.SetSettingParams{Key: jobs.SettingWordPressHoles, Value: itoa(int(flag(enabled)))}); err != nil {
		return nil, err
	}
	switch {
	case !enabled:
		err = jobs.StopWordPressHoles(ctx, s.deps())
	case !was || renewed:
		_, err = s.enqueue(ctx, jobs.WordPressHolesSpec())
	}
	return apigen.SetWordPressHoles204Response{}, err
}

func (s *Server) CheckWordPressHoles(ctx context.Context, _ apigen.CheckWordPressHolesRequestObject) (apigen.CheckWordPressHolesResponseObject, error) {
	on, err := s.looksForWordPressHoles(ctx)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, problem(http.StatusConflict, "conflict", "Switch the check for known holes in WordPress on first.")
	}
	ref, err := s.enqueue(ctx, jobs.WordPressHolesSpec())
	return apigen.CheckWordPressHoles202JSONResponse(ref), err
}
