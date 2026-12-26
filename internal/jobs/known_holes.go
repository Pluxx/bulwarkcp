package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"bulwarkcp/internal/advisories"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const (
	// SettingKnownHoles is "1" while the panel looks once a day for known holes in the PHP packages of the sites.
	SettingKnownHoles = "known_holes"
	// KnownHolesTopic is the first part of the keys of its alerts.
	KnownHolesTopic = "holes"

	settingHolesTried = "known_holes_tried" // Unix time
	holesKind         = "security.holes"
	holesEvery        = 24 * time.Hour
	maxPackageList    = 8 << 20
	packageListPart   = 512 << 10
	holesInAlert      = 5
)

func KnownHolesSpec() Spec {
	return Spec{Kind: holesKind, Title: "Look for known holes in PHP packages", Lock: "holes", Args: struct{}{}}
}

// packagist is a variable for the tests.
var packagist advisories.Client

type composerProject struct {
	site     db.Site
	packages []advisories.Package
}

func lookForHoles(ctx context.Context, r *Run, _ struct{}) (err error) {
	if on, err := r.Store.Setting(ctx, SettingKnownHoles); err != nil || on != "1" { // switched off while the job waited
		return err
	}
	if err := r.Store.SetSetting(ctx, db.SetSettingParams{Key: settingHolesTried, Value: strconv.FormatInt(time.Now().Unix(), 10)}); err != nil {
		return err
	}
	projects, failed, err := composerProjects(ctx, r)
	if err != nil {
		return err
	}
	var names []string
	for _, p := range projects {
		for _, installed := range p.packages {
			names = append(names, installed.Name)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	r.Printf("Asking packagist.org about %d packages", len(names))
	known, err := packagist.Ask(ctx, names)
	if err != nil {
		return err
	}
	if on, err := r.Store.Setting(ctx, SettingKnownHoles); err != nil || on != "1" { // switched off in the meantime
		return err
	}
	affected := 0
	defer func() { // when somebody switches it off during the last steps
		if on, settingErr := r.Store.Setting(context.WithoutCancel(ctx), SettingKnownHoles); settingErr == nil && on != "1" {
			err = errors.Join(err, StopKnownHoles(context.WithoutCancel(ctx), r.Deps))
		}
	}()
	for _, p := range projects {
		holes, unclear := advisories.Match(p.packages, known)
		r.Printf("%s: %d packages, %d known holes", p.site.Name, len(p.packages), len(holes))
		if unclear > 0 {
			r.Printf("%s: %d reports name no versions that can be compared", p.site.Name, unclear)
		}
		if len(holes) > 0 {
			affected++
		}
		if err := saveHoles(ctx, r.Deps, p, holes); err != nil {
			if _, gone := r.Store.GetSite(ctx, p.site.ID); errors.Is(gone, sql.ErrNoRows) {
				continue // deleted in the meantime
			}
			return err
		}
	}
	r.Result = fmt.Sprintf("Sites with known holes: %d of %d", affected, len(projects))
	if failed > 0 {
		return fmt.Errorf("the packages of %d sites could not be read. The log names them", failed)
	}
	return nil
}

// composerProjects skips what has no list of packages. It also notes sites that turn out to be WordPress, which then get its checks.
func composerProjects(ctx context.Context, r *Run) (out []composerProject, failed int, err error) {
	sites, err := r.Store.ListSites(ctx)
	if err != nil {
		return nil, 0, err
	}
	for _, site := range sites {
		c, err := siteconf.Parse(site)
		if err != nil {
			return nil, 0, err
		}
		if site.State != "active" && site.State != "failed" {
			if err := forgetHoles(ctx, r.Deps, site.ID); err != nil {
				return nil, 0, err
			}
			continue
		}
		var found bool
		var packages []advisories.Package
		if c.Kind == "php" {
			found, packages, err = readPackages(ctx, r, site.Name, c.Docroot)
		}
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if err != nil {
			failed++
			r.Printf("%s: %v", site.Name, err)
			continue
		}
		if !found {
			if err := forgetHoles(ctx, r.Deps, site.ID); err != nil {
				return nil, 0, err
			}
			if err := noteWordPress(ctx, r, site, c.Kind == "php", c.Docroot); err != nil {
				return nil, 0, err
			}
			continue
		}
		out = append(out, composerProject{site, packages})
	}
	return out, failed, nil
}

// readPackages looks in the public folder and in those above it. What is installed counts more than what the project asked for.
func readPackages(ctx context.Context, r *Run, site, docroot string) (found bool, packages []advisories.Package, err error) {
	for dir := docroot; ; dir = path.Dir(dir) {
		for _, name := range []string{"vendor/composer/installed.json", "composer.lock"} {
			raw, err := readSiteFile(ctx, r, site, path.Join(dir, name))
			if ops.ErrorCode(err) == "not_found" {
				continue
			}
			if err != nil {
				return false, nil, err
			}
			packages, err = advisories.Packages(raw)
			return true, packages, err
		}
		if dir == "." || dir == "/" {
			return false, nil, nil
		}
	}
}

// readSiteFile reads as the site user, like the file manager.
func readSiteFile(ctx context.Context, r *Run, site, name string) (all []byte, err error) {
	etag := ""
	for {
		part, err := r.Agent.FileRead(ctx, ops.FileReadIn{Site: site, Path: name, Offset: int64(len(all)), Length: packageListPart})
		switch {
		case err != nil:
			return nil, err
		case part.Size > maxPackageList:
			return nil, errors.New("its list of packages is too large")
		case etag != "" && part.ETag != etag:
			return nil, errors.New("its list of packages changed at the same time")
		}
		etag = part.ETag
		all = append(all, part.Data...)
		if len(part.Data) == 0 || int64(len(all)) >= part.Size {
			return all, nil
		}
	}
}

func noteWordPress(ctx context.Context, r *Run, site db.Site, php bool, docroot string) error {
	if !php || site.App != "" {
		return nil
	}
	_, err := r.Agent.FileRead(ctx, ops.FileReadIn{Site: site.Name, Path: path.Join(docroot, "wp-includes/version.php"), Length: 1})
	if err != nil {
		return ctx.Err()
	}
	return r.Store.SetSiteApp(ctx, db.SetSiteAppParams{App: "wordpress", ID: site.ID})
}

func holesKey(siteID int64) string { return fmt.Sprintf("%s:%d", KnownHolesTopic, siteID) }

func forgetHoles(ctx context.Context, d *Deps, siteID int64) error {
	return errors.Join(d.Store.DeleteKnownHoles(ctx, siteID), ClearAlert(ctx, d, holesKey(siteID)))
}

func saveHoles(ctx context.Context, d *Deps, p composerProject, holes []advisories.Hole) error {
	raw, err := json.Marshal(append([]advisories.Hole{}, holes...))
	if err != nil {
		return err
	}
	if err := d.Store.SetKnownHoles(ctx, db.SetKnownHolesParams{SiteID: p.site.ID, Packages: int64(len(p.packages)), Holes: string(raw), CheckedAt: time.Now().Unix()}); err != nil {
		return err
	}
	if len(holes) == 0 {
		return ClearAlert(ctx, d, holesKey(p.site.ID))
	}
	return RaiseAlert(ctx, d, holesAlert(p.site, holes))
}

// holesAlert is sent again when the holes are others than before.
func holesAlert(site db.Site, holes []advisories.Hole) Alert {
	severity := "warning"
	var ids, packages []string
	for _, h := range holes {
		if h.Severity == "critical" || h.Severity == "high" {
			severity = "critical"
		}
		ids = append(ids, h.ID)
		packages = append(packages, h.Package)
	}
	slices.Sort(ids)
	slices.Sort(packages)
	packages = slices.Compact(packages)
	list := strings.Join(packages[:min(len(packages), holesInAlert)], ", ")
	if more := len(packages) - holesInAlert; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	return Alert{
		Key: holesKey(site.ID), SiteID: &site.ID, Severity: severity, Title: "The site " + site.Name + " uses packages with known security holes",
		Detail: fmt.Sprintf("Known holes: %d, in %s. Update them with Composer. The page Security names the versions that fix them.", len(holes), list), Cause: strings.Join(slices.Compact(ids), " "),
	}
}

// StopKnownHoles forgets the results: old ones would look like an answer.
func StopKnownHoles(ctx context.Context, d *Deps) error {
	return errors.Join(d.Store.DeleteAllKnownHoles(ctx), clearStaleAlerts(ctx, d, KnownHolesTopic+":", func(string) bool { return false }))
}

func init() {
	Handle(holesKind, lookForHoles)
	Every("known holes", time.Hour, func(ctx context.Context, d *Deps) error {
		on, err := d.Store.Setting(ctx, SettingKnownHoles)
		if err != nil {
			return err
		}
		if on != "1" {
			return nil
		}
		tried, err := d.Store.Setting(ctx, settingHolesTried)
		if err != nil {
			return err
		}
		if at, _ := strconv.ParseInt(tried, 10, 64); time.Since(time.Unix(at, 0)) < holesEvery {
			return nil
		}
		spec := KnownHolesSpec()
		spec.Actor = "system"
		return enqueueAndWake(ctx, d, spec)
	})
}
