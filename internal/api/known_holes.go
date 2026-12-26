package api

import (
	"context"
	"net/http"
	"time"

	"bulwarkcp/internal/advisories"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// holesTooOld: the daily look has failed several times.
const holesTooOld = 3 * 24 * time.Hour

func (s *Server) looksForHoles(ctx context.Context) (bool, error) {
	on, err := s.Store.Setting(ctx, jobs.SettingKnownHoles)
	return on == "1", err
}

func (s *Server) knownHoles(ctx context.Context) ([]db.ListKnownHolesRow, error) {
	rows, err := s.Store.ListKnownHoles(ctx)
	if err != nil {
		return nil, err
	}
	mine := rows[:0]
	for _, row := range rows {
		if who(ctx).CanSite(row.SiteID) {
			mine = append(mine, row)
		}
	}
	return mine, nil
}

func (s *Server) GetKnownHoles(ctx context.Context, _ apigen.GetKnownHolesRequestObject) (apigen.GetKnownHolesResponseObject, error) {
	on, err := s.looksForHoles(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.knownHoles(ctx)
	return apigen.GetKnownHoles200JSONResponse{Enabled: on, Sites: mapAll(rows, func(row db.ListKnownHolesRow) apigen.SiteHoles {
		return apigen.SiteHoles{
			SiteID: row.SiteID, Name: row.Name, CheckedAt: row.CheckedAt, Packages: int(row.Packages),
			Holes: mapAll(fromJSON[[]advisories.Hole](row.Holes), func(h advisories.Hole) apigen.KnownHole {
				return apigen.KnownHole{Package: h.Package, Version: h.Version, FixedIn: h.FixedIn, Title: h.Title, Cve: h.CVE, Link: h.Link, Severity: apigen.KnownHoleSeverity(h.Severity)}
			}),
		}
	})}, err
}

func (s *Server) SetKnownHoles(ctx context.Context, in apigen.SetKnownHolesRequestObject) (apigen.SetKnownHolesResponseObject, error) {
	note(ctx, "enabled", in.Body.Enabled)
	was, err := s.looksForHoles(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Store.SetSetting(ctx, db.SetSettingParams{Key: jobs.SettingKnownHoles, Value: itoa(int(flag(in.Body.Enabled)))}); err != nil {
		return nil, err
	}
	switch {
	case !in.Body.Enabled:
		err = jobs.StopKnownHoles(ctx, s.deps())
	case !was:
		_, err = s.enqueue(ctx, jobs.KnownHolesSpec())
	}
	return apigen.SetKnownHoles204Response{}, err
}

func (s *Server) CheckKnownHoles(ctx context.Context, _ apigen.CheckKnownHolesRequestObject) (apigen.CheckKnownHolesResponseObject, error) {
	on, err := s.looksForHoles(ctx)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, problem(http.StatusConflict, "conflict", "Switch the check for known holes on first.")
	}
	ref, err := s.enqueue(ctx, jobs.KnownHolesSpec())
	return apigen.CheckKnownHoles202JSONResponse(ref), err
}

// holesCheck is nil when there is nothing to say: no site is known to have Composer packages.
func (s *Server) holesCheck(ctx context.Context, composer bool) (*securityCheck, error) {
	on, err := s.looksForHoles(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.knownHoles(ctx)
	if err != nil || !composer && len(rows) == 0 {
		return nil, err
	}
	c := newCheck("holes", "Known holes in PHP packages", "TYPO3, Symfony, Drupal and their extensions get security updates that somebody has to install with Composer.")
	oldest, packages := time.Now().Unix(), int64(0)
	var affected []string
	for _, row := range rows {
		oldest = min(oldest, row.CheckedAt)
		packages += row.Packages
		if len(fromJSON[[]advisories.Hole](row.Holes)) > 0 {
			affected = append(affected, row.Name)
		}
	}
	switch {
	case !on:
		c = c.is(stateWarning, "Nobody looks for them. An administrator can switch the daily check on below.")
	case len(affected) > 0:
		c = c.is(stateCritical, "Sites that use packages with known holes: %s. The list below names the versions that fix them.", shortList(affected))
	case len(rows) == 0:
		c = c.is(stateUnknown, "The first check hasn't finished yet.")
	case time.Since(time.Unix(oldest, 0)) > holesTooOld:
		c = c.is(stateWarning, "The check hasn't worked for days. The job names the reason.")
	case packages == 0:
		c = c.is(stateUnknown, "No package comes from packagist.org, so none could be checked.")
	default:
		c = c.is(stateOK, "No site uses a package with a known hole.")
	}
	return &c, nil
}
