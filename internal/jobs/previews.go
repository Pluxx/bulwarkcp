package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/acme"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const (
	PreviewKind = "site.preview"
	// PreviewUser signs in to all previews, each with a password of its own.
	PreviewUser = "preview"
)

// PreviewArgs fills the site of a new preview. The API has stored its settings, variables and databases already.
type PreviewArgs struct {
	SiteID    int64          `json:"site_id"`
	FromID    int64          `json:"from_id"`
	Databases []DatabaseCopy `json:"databases,omitempty"`
	// LeftOut names variables and build steps that the preview doesn't get, for the log.
	LeftOut []string `json:"left_out,omitempty"`
}

func PreviewLabel(siteID int64) string { return fmt.Sprintf("previews:%d:password", siteID) }

// PreviewAlertKey is the key of the alert about pushes that got no preview.
func PreviewAlertKey(siteID int64) string { return fmt.Sprintf("preview:%d", siteID) }

// PreviewLimitAlertKey is for the limits. A push to a preview that exists doesn't end this alert, or it would come again and again.
func PreviewLimitAlertKey(siteID int64) string { return fmt.Sprintf("preview-limit:%d", siteID) }

// PreviewSettings reads the settings of a site, or the defaults.
func PreviewSettings(d db.GitDeploy) (apigen.PreviewSettings, error) {
	s := apigen.PreviewSettings{KeepDays: 14, Max: 5}
	if d.Previews == "" {
		return s, nil
	}
	if err := json.Unmarshal([]byte(d.Previews), &s); err != nil {
		return s, fmt.Errorf("read the settings for previews: %w", err)
	}
	return s, nil
}

// PreviewEnd is when a preview is deleted.
func PreviewEnd(pushedAt int64, s apigen.PreviewSettings) int64 {
	return time.Unix(pushedAt, 0).AddDate(0, 0, s.KeepDays).Unix()
}

// KeySite names the site whose deploy key fetches the code of a preview: that of the original, as long as both use the same repository.
// Empty: the site uses its own key. Nothing but the table of previews decides that.
func KeySite(ctx context.Context, q *db.Queries, d db.GitDeploy) (string, error) {
	p, err := q.GetPreview(ctx, d.SiteID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("look for the original of a preview: %w", err)
	}
	from, err := q.GetGitDeploy(ctx, p.ParentID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && from.Repository != d.Repository {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load the Git settings of the original: %w", err)
	}
	parent, err := q.GetSite(ctx, p.ParentID)
	if err != nil {
		return "", fmt.Errorf("load the original of a preview: %w", err)
	}
	return parent.Name, nil
}

// fullRef names the branch of a preview in full, so that a tag of the same name never takes its place.
func fullRef(ctx context.Context, q *db.Queries, d db.GitDeploy) (string, error) {
	p, err := q.GetPreview(ctx, d.SiteID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && p.Branch != d.Ref { // somebody chose something else for it
		return d.Ref, nil
	}
	if err != nil {
		return "", fmt.Errorf("look for the branch of the preview: %w", err)
	}
	return "refs/heads/" + d.Ref, nil
}

const (
	week = 7 * 24 * time.Hour
	// previewsPerSlot times the most previews at a time is what pushes may create in a week.
	previewsPerSlot = 3
	// previewCertificates is for a week and one site. The authority allows 50 for a whole domain, and the live sites need theirs.
	previewCertificates = 10
)

func previewMarksKey(siteID int64) string     { return fmt.Sprintf("previews.made:%d", siteID) }
func certificateMarksKey(siteID int64) string { return fmt.Sprintf("previews.certificates:%d", siteID) }

func previewCertificateAlertKey(siteID int64) string {
	return fmt.Sprintf("preview-certificate:%d", siteID)
}

// RoomForNewPreview counts a preview that a push creates. Pushing and deleting branches in turn would otherwise copy databases and order
// certificates without an end. Call it in the transaction that adds the preview.
func RoomForNewPreview(ctx context.Context, q *db.Queries, parentID int64, most int, now time.Time) (bool, error) {
	return markOfWeek(ctx, q, previewMarksKey(parentID), previewsPerSlot*most, now)
}

// markOfWeek stores one more use unless there were enough within a week. The times stay when the previews and their jobs go.
func markOfWeek(ctx context.Context, q *db.Queries, key string, most int, now time.Time) (bool, error) {
	stored, err := q.GetSetting(ctx, key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var times []int64
	if stored != "" {
		if err := json.Unmarshal([]byte(stored), &times); err != nil {
			return false, fmt.Errorf("read %s: %w", key, err)
		}
	}
	times = slices.DeleteFunc(times, func(at int64) bool { return at <= now.Add(-week).Unix() })
	if len(times) >= most {
		return false, nil
	}
	raw, err := json.Marshal(append(times, now.Unix()))
	if err != nil {
		return false, err
	}
	return true, q.SetSetting(ctx, db.SetSettingParams{Key: key, Value: string(raw)})
}

func createPreview(ctx context.Context, r *Run, a PreviewArgs) error {
	err := fillPreview(ctx, r, a)
	if err != nil {
		failSite(context.WithoutCancel(ctx), r.Deps, a.SiteID, err)
	} else if err = deploy(ctx, r, SiteArgs{SiteID: a.SiteID}); err == nil {
		err = previewCertificate(ctx, r, a.SiteID)
	}
	if ctx.Err() != nil {
		return err
	}
	return errors.Join(err, reportDeploy(ctx, r, a.SiteID, err))
}

// fillPreview does everything before the code comes: build steps may need the databases and config files. The site counts as pending until
// it is through, so that one that was interrupted is noticed and made anew.
func fillPreview(ctx context.Context, r *Run, a PreviewArgs) error {
	from, err := liveSite(ctx, r, a.FromID)
	if err != nil {
		return err
	}
	site, err := liveSite(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	for _, name := range a.LeftOut {
		r.Printf("Left out, because it could lead to the database of %s: %s", from.Name, name)
	}
	if err := ApplySite(ctx, r, site.ID); err != nil {
		return err
	}
	if err := SetSiteState(ctx, r.Deps, site.ID, "pending", ""); err != nil {
		return err
	}
	pairs, swaps, err := clonePairs(ctx, r, a.Databases)
	if err != nil {
		return err
	}
	var left CleanupArgs
	defer func() { scheduleCleanup(context.WithoutCancel(ctx), r, site, left) }()
	for _, p := range pairs {
		if err := copyDatabase(ctx, r, p, site.Name, &left); err != nil {
			return err
		}
	}
	if len(pairs) == 0 {
		if swaps, err = withoutDatabase(ctx, r, from.ID); err != nil {
			return err
		}
	}
	if err := copyShared(ctx, r, from, site, swaps, len(pairs) > 0); err != nil {
		return err
	}
	return SetSiteState(ctx, r.Deps, site.ID, "active", "")
}

// withoutDatabase blanks the access to the databases of a site.
func withoutDatabase(ctx context.Context, r *Run, siteID int64) (swaps []DatabaseSwap, err error) {
	rows, err := r.Store.DatabasesOfSite(ctx, &siteID)
	if err != nil {
		return nil, err
	}
	for _, d := range rows {
		password, err := DatabasePassword(r.Box, d)
		if err != nil {
			return nil, err
		}
		swaps = append(swaps, DatabaseSwap{From: DatabaseAccess{Name: d.Name, User: d.Username, Password: password}})
	}
	return swaps, nil
}

// copyShared gives the preview the config files that the releases of the original share, such as .env. Uploads and other shared folders
// stay behind: they can be large, and they hold what visitors sent.
func copyShared(ctx context.Context, r *Run, from, site db.Site, swaps []DatabaseSwap, own bool) error {
	d, err := r.Store.GetGitDeploy(ctx, site.ID)
	if err != nil {
		return fmt.Errorf("load the Git settings of the preview: %w", err)
	}
	var shared []string
	if err := json.Unmarshal([]byte(d.Shared), &shared); err != nil {
		return fmt.Errorf("read the shared paths: %w", err)
	}
	if len(shared) == 0 {
		return nil
	}
	files, err := configFiles(ctx, r, from, false)
	if err != nil {
		return fmt.Errorf("look for config files of %s: %w", from.Name, err)
	}
	empty := slices.Clone(shared)
	for _, f := range files {
		name, ok := strings.CutPrefix(f.Path, "shared/")
		if !ok || !slices.ContainsFunc(shared, func(s string) bool { return strings.HasPrefix(name+"/", s+"/") }) {
			continue
		}
		if err := copyConfig(ctx, r, from, site, f.Path, swaps, own); err != nil {
			return err
		}
		empty = slices.DeleteFunc(empty, func(s string) bool { return s == name })
	}
	if len(empty) > 0 {
		r.Printf("Shared paths that start empty: %s", strings.Join(empty, ", "))
	}
	return nil
}

func copyConfig(ctx context.Context, r *Run, from, site db.Site, file string, swaps []DatabaseSwap, own bool) error {
	data, _, found, err := readConfig(ctx, r, from.Name, file)
	if err != nil || !found {
		return err
	}
	text, dropped, ok := previewConfig(file, string(data), swaps, own)
	if !ok {
		r.Printf("%s was not copied: it may lead to a database that the panel doesn't know", file)
		return nil
	}
	if len(dropped) > 0 {
		r.Printf("Left out of %s: %s", file, strings.Join(dropped, ", "))
	}
	if _, err := r.Agent.FileMkdir(ctx, ops.FileMkdirIn{Site: site.Name, Path: path.Dir(file)}); err != nil {
		return err
	}
	if err := writeConfig(ctx, r, site.Name, file, "", []byte(text)); err != nil {
		return fmt.Errorf("copy %s: %w", file, err)
	}
	r.Printf("Copied %s", file)
	return nil
}

// previewCertificate runs once for each preview, not with every push: the certificate authority limits new certificates for a domain.
func previewCertificate(ctx context.Context, r *Run, siteID int64) error {
	site, err := r.Store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return err
	}
	name := c.Domains[0]
	wildcard, err := wildcardFor(ctx, r.Store.Queries, name, time.Now())
	if err != nil {
		return fmt.Errorf("look for a certificate: %w", err)
	}
	if wildcard != nil {
		if err := r.Store.SetSiteCertificate(ctx, db.SetSiteCertificateParams{CertificateID: &wildcard.ID, ID: site.ID}); err != nil {
			return err
		}
		r.Printf("Using the certificate %s", wildcard.Name)
		err := ApplySite(ctx, r, site.ID)
		if err == nil || ctx.Err() != nil {
			return err
		}
		r.Printf("The preview works without HTTPS, because this certificate could not be used: %v", err)
		if err := r.Store.SetSiteCertificate(ctx, db.SetSiteCertificateParams{ID: site.ID}); err != nil {
			return err
		}
		return ApplySite(ctx, r, site.ID)
	}
	if acme.PrivateName(c.Domains) == "" {
		if err := checkDNS(ctx, r, c.Domains); err != nil {
			r.Printf("No certificate was requested, so the preview works without HTTPS: %v A wildcard certificate for the domain of the previews serves all of them.", err)
			return ctx.Err()
		}
	}
	return orderPreviewCertificate(ctx, r, site)
}

func orderPreviewCertificate(ctx context.Context, r *Run, site db.Site) error {
	if site.ParentID == nil {
		return errors.New("the original of the preview is gone")
	}
	parent, err := r.Store.GetSite(ctx, *site.ParentID)
	if err != nil {
		return fmt.Errorf("load the original of the preview: %w", err)
	}
	if off, err := r.Store.Setting(ctx, SettingCertificatesOff); err != nil {
		return err
	} else if off != "1" {
		room := false
		err := r.Store.Tx(ctx, func(q *db.Queries) (err error) {
			room, err = markOfWeek(ctx, q, certificateMarksKey(parent.ID), previewCertificates, time.Now())
			return err
		})
		if err != nil {
			return fmt.Errorf("count the certificates of previews: %w", err)
		}
		if !room {
			detail := fmt.Sprintf("Previews of this site requested %d certificates within a week, as many as they may. New ones work without HTTPS. A wildcard certificate for the domain of the previews serves all of them.", previewCertificates)
			r.Printf("No certificate was requested. %s", detail)
			return RaiseAlert(ctx, r.Deps, Alert{Key: previewCertificateAlertKey(parent.ID), Severity: "warning", Title: "A preview of " + parent.Name + " got no certificate", Detail: detail, SiteID: &parent.ID})
		}
	}
	return errors.Join(certificateForNewSite(ctx, r, site, SiteCreateArgs{SiteID: site.ID, Certificate: true}), ClearAlert(ctx, r.Deps, previewCertificateAlertKey(parent.ID)))
}

// wildcardFor finds an installed wildcard certificate that covers a name.
func wildcardFor(ctx context.Context, q *db.Queries, name string, now time.Time) (*db.Certificate, error) {
	certs, err := q.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	var best *db.Certificate
	for i, c := range certs {
		names := slices.DeleteFunc(certificateDomains(c), func(d string) bool { return !strings.HasPrefix(d, "*.") })
		if c.NotAfter > now.Unix() && acme.Covers(names, name) && (best == nil || c.NotAfter > best.NotAfter) {
			best = &certs[i]
		}
	}
	return best, nil
}

// borrowsWildcard tells whether a site is a preview with a wildcard certificate. Previews never request one, so it outlives them.
func borrowsWildcard(ctx context.Context, q *db.Queries, siteID int64, cert db.Certificate) (bool, error) {
	if !slices.ContainsFunc(certificateDomains(cert), func(d string) bool { return strings.HasPrefix(d, "*.") }) {
		return false, nil
	}
	_, err := q.GetPreview(ctx, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// returnWildcard has to run before the row of a preview goes, or the purge of its site would delete the certificate of all previews.
func returnWildcard(ctx context.Context, q *db.Queries, site db.Site) error {
	if site.CertificateID == nil {
		return nil
	}
	cert, err := q.GetCertificate(ctx, *site.CertificateID)
	if err != nil {
		return err
	}
	if borrowed, err := borrowsWildcard(ctx, q, site.ID, cert); err != nil || !borrowed {
		return err
	}
	return q.SetSiteCertificate(ctx, db.SetSiteCertificateParams{ID: site.ID})
}

// ForgetPreview frees the branch for a new preview while the old site is on its way out.
func ForgetPreview(ctx context.Context, q *db.Queries, siteID int64) error {
	site, err := q.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	if err := returnWildcard(ctx, q, site); err != nil {
		return fmt.Errorf("keep the certificate of the previews: %w", err)
	}
	return q.DeletePreview(ctx, siteID)
}

// RemovePreview deletes the site of a preview with its databases. It skips the days in the trash: everything in it comes from the
// repository and the original. Call Wake after the commit.
func RemovePreview(ctx context.Context, q *db.Queries, box *secrets.Box, siteID int64, actor string) error {
	site, err := q.GetSite(ctx, siteID)
	if err != nil {
		return fmt.Errorf("load the preview to delete: %w", err)
	}
	if err := returnWildcard(ctx, q, site); err != nil {
		return fmt.Errorf("keep the certificate of the previews: %w", err)
	}
	open, err := q.OpenJobsOfSite(ctx, &siteID)
	if err != nil {
		return err
	}
	if site.State == "trashed" || slices.ContainsFunc(open, func(j db.Job) bool { return j.Kind == "site.trash" || j.Kind == "site.purge" }) {
		return nil
	}
	if err := cancelAll(ctx, q, open); err != nil {
		return err
	}
	for _, step := range []struct{ kind, title string }{{"site.trash", "Delete the preview "}, {"site.purge", "Delete for good: "}} {
		_, err := Enqueue(ctx, q, box, Spec{Kind: step.kind, Title: step.title + site.Name, Lock: SiteLock(siteID), Actor: actor, SiteID: &siteID, Args: SiteArgs{SiteID: siteID}})
		if err != nil {
			return err
		}
	}
	return nil
}

func expirePreviews(ctx context.Context, d *Deps) error {
	rows, err := d.Store.AllPreviews(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, p := range rows {
		due, err := previewDue(ctx, d.Store.Queries, p, time.Now())
		if err == nil && due {
			err = d.Store.Tx(ctx, func(q *db.Queries) error { return RemovePreview(ctx, q, d.Box, p.SiteID, "system") })
			Wake()
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("preview %d: %w", p.SiteID, err))
		}
	}
	return errors.Join(failed...)
}

func previewDue(ctx context.Context, q *db.Queries, p db.Preview, now time.Time) (bool, error) {
	parent, err := q.GetSite(ctx, p.ParentID)
	if err != nil || parent.State == "trashed" {
		return err == nil, err
	}
	d, err := q.GetGitDeploy(ctx, p.ParentID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) { // without settings the defaults count
		return false, err
	}
	s, err := PreviewSettings(d)
	return err == nil && PreviewEnd(p.PushedAt, s) <= now.Unix(), err
}

// takeBackPreview: the next push finds a failed site without code and makes a new one.
func takeBackPreview(ctx context.Context, r *Run, a PreviewArgs) error {
	failSite(ctx, r.Deps, a.SiteID, errors.New("the preview was canceled before it started. Push again, or create it again"))
	return nil
}

func init() {
	Handle(PreviewKind, createPreview)
	wayBack[PreviewKind] = decoded(takeBackPreview)
	grows[PreviewKind] = true
	Every("previews", 24*time.Hour, expirePreviews)
	// The table forgets the previews together with the original, so this is the last moment to find them.
	duringPurge = append(duringPurge, func(ctx context.Context, r *Run, site db.Site) error {
		if err := errors.Join(r.Store.DeleteSetting(ctx, previewMarksKey(site.ID)), r.Store.DeleteSetting(ctx, certificateMarksKey(site.ID))); err != nil {
			return err
		}
		rows, err := r.Store.AllPreviews(ctx)
		if err != nil {
			return err
		}
		for _, p := range rows {
			if p.ParentID != site.ID {
				continue
			}
			if err := r.Store.Tx(ctx, func(q *db.Queries) error { return RemovePreview(ctx, q, r.Box, p.SiteID, r.Job.Actor) }); err != nil {
				return fmt.Errorf("delete the previews of the site: %w", err)
			}
		}
		Wake()
		return nil
	})
	afterRestore = append(afterRestore, func(ctx context.Context, r *Run, site db.Site) error { // or it is deleted again the same day
		return r.Store.TouchPreview(ctx, db.TouchPreviewParams{PushedAt: time.Now().Unix(), SiteID: site.ID})
	})
}
