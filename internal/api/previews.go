package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const (
	maxPreviewLabel = 40
	maxSiteName     = 24
	maxBranch       = 189 // the server gets it with refs/heads/ in front, 200 in all
	previewLimit    = "limit"
)

func (s *Server) ListPreviews(ctx context.Context, in apigen.ListPreviewsRequestObject) (apigen.ListPreviewsResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	deploy, err := s.Store.GetGitDeploy(ctx, site.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	settings, err := jobs.PreviewSettings(deploy)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListPreviews(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListPreviews200JSONResponse{}
	for _, row := range rows {
		c, err := siteconf.Parse(db.Site{Config: row.Config})
		if err != nil {
			return nil, err
		}
		p := apigen.Preview{SiteID: row.SiteID, Name: row.Name, Branch: row.Branch, State: row.State, PushedAt: row.PushedAt, DeletedAt: jobs.PreviewEnd(row.PushedAt, settings)}
		if len(c.Domains) > 0 {
			p.Domain = c.Domains[0]
		}
		secure, err := s.hasCertificate(ctx, row.SiteID)
		if err != nil {
			return nil, err
		}
		p.HTTPS = &secure
		if mayChangeSites(ctx) {
			password, err := s.Box.Open(jobs.PreviewLabel(row.SiteID), row.PasswordEnc)
			if err != nil {
				return nil, fmt.Errorf("open the password of a preview: %w", err)
			}
			p.Password = new(string(password))
		}
		out = append(out, p)
	}
	return out, nil
}

// hasCertificate is false while the first one is only requested: nginx answers without HTTPS until then.
func (s *Server) hasCertificate(ctx context.Context, siteID int64) (bool, error) {
	site, err := s.Store.GetSite(ctx, siteID)
	if err != nil || site.CertificateID == nil {
		return false, err
	}
	cert, err := s.Store.GetCertificate(ctx, *site.CertificateID)
	return cert.NotAfter > 0, err
}

// mayChangeSites tells whether the person could change the sites within their reach.
func mayChangeSites(ctx context.Context) bool {
	p := who(ctx)
	return p.Role().Has(auth.RoleDeveloper) && (p.Token == nil || p.Token.ReadOnly == 0)
}

func (s *Server) CreatePreview(ctx context.Context, in apigen.CreatePreviewRequestObject) (apigen.CreatePreviewResponseObject, error) {
	site, err := s.codeSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	ref, _, err := s.deployPreview(ctx, site.ID, strings.TrimSpace(in.Body.Branch), "")
	return apigen.CreatePreview202JSONResponse(ref), err
}

// cleanPreviews checks the settings that a person entered.
func cleanPreviews(ctx context.Context, q *db.Queries, site db.Site, p apigen.PreviewSettings) (apigen.PreviewSettings, error) {
	switch {
	case p.KeepDays < 1 || p.KeepDays > 90:
		return p, badInput("previews.keep_days", "Keep previews for 1 to 90 days.")
	case p.Max < 1 || p.Max > 20:
		return p, badInput("previews.max", "Allow 1 to 20 previews.")
	case p.Enabled && site.ParentID != nil:
		return p, badInput("previews.enabled", "A copy of a site has no previews of its own.")
	case !p.Enabled && p.Domain == "":
		return p, nil
	}
	names, err := cleanDomains([]string{p.Domain})
	if err != nil || strings.HasPrefix(names[0], "*.") || len(names[0]) > 200 {
		return p, badInput("previews.domain", "Enter a domain without *, such as preview.example.com.")
	}
	p.Domain = names[0]
	_, err = q.SiteOfDomain(ctx, p.Domain)
	if err == nil { // a branch named www or mail could take over a name that belongs to the site
		return p, badInput("previews.domain", "%s is the domain of a site. Use a name only for previews, such as preview.example.com.", p.Domain)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return p, err
	}
	return p, nil
}

// pushed handles the branches of a push event that the site itself doesn't follow. A refusal becomes an alert, because nobody reads the
// answer to a webhook.
func (s *Server) pushed(ctx context.Context, site db.Site, deploy db.GitDeploy, refs []pushedRef) error {
	settings, err := jobs.PreviewSettings(deploy)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		branch, ok := strings.CutPrefix(ref.name, "refs/heads/")
		if !ok {
			continue
		}
		if ref.gone {
			if err := s.branchGone(ctx, site.ID, branch); err != nil {
				return err
			}
			continue
		}
		if !settings.Enabled || branch == deploy.Ref || ofBot(branch) {
			continue
		}
		_, created, err := s.deployPreview(ctx, site.ID, branch, "webhook")
		if refusal, ok := errors.AsType[*Problem](err); ok {
			key := jobs.PreviewAlertKey(site.ID)
			if refusal.Code == previewLimit {
				key = jobs.PreviewLimitAlertKey(site.ID)
			}
			err = jobs.RaiseAlert(ctx, s.deps(), jobs.Alert{
				Key: key, Severity: "warning", Title: "A branch of " + site.Name + " got no preview", SiteID: &site.ID,
				Detail: fmt.Sprintf("Branch %q: %s", branch, refusal.Message), Cause: refusal.Message,
			})
		} else if err == nil {
			err = jobs.ClearAlert(ctx, s.deps(), jobs.PreviewAlertKey(site.ID))
			if created {
				err = errors.Join(err, jobs.ClearAlert(ctx, s.deps(), jobs.PreviewLimitAlertKey(site.ID)))
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ofBot finds branches with new versions of packages. A preview would run them with copies of the site's secrets before anybody has looked.
func ofBot(branch string) bool {
	return strings.HasPrefix(branch, "dependabot/") || strings.HasPrefix(branch, "renovate/")
}

func (s *Server) branchGone(ctx context.Context, siteID int64, branch string) error {
	p, err := s.Store.PreviewOfBranch(ctx, db.PreviewOfBranchParams{ParentID: siteID, Branch: branch})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	note(ctx, "deleted_preview", branch)
	if err := s.Store.Tx(ctx, func(q *db.Queries) error { return jobs.RemovePreview(ctx, q, s.Box, p.SiteID, "webhook") }); err != nil {
		return err
	}
	jobs.Wake()
	return nil
}

// deployPreview deploys a branch to its own site and creates that if there is none.
func (s *Server) deployPreview(ctx context.Context, parentID int64, branch, actor string) (ref apigen.JobRef, created bool, err error) {
	if validate.GitRef(branch) != nil || strings.HasPrefix(branch, "refs/") || len(branch) > maxBranch {
		return ref, false, badInput("branch", "The name of the branch has to begin with a letter or digit and may contain only those and . _ / -, at most %d in all.", maxBranch)
	}
	note(ctx, "branch", branch)
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		parent, deploy, settings, err := previewParent(ctx, q, parentID, branch)
		if err != nil {
			return err
		}
		if err := ownersHaveStorage(ctx, q, parentID); err != nil {
			return err
		}
		id, err := s.redeployPreview(ctx, q, deploy, branch, actor)
		if err == nil && id == 0 {
			created = true
			id, err = s.newPreview(ctx, q, parent, deploy, settings, branch, actor)
		}
		ref.JobID = id
		return err
	})
	if err != nil {
		return apigen.JobRef{}, false, err
	}
	s.announce(ctx, ref.JobID)
	return ref, created, nil
}

func previewParent(ctx context.Context, q *db.Queries, id int64, branch string) (site db.Site, deploy db.GitDeploy, settings apigen.PreviewSettings, err error) {
	if site, err = q.GetSite(ctx, id); err != nil {
		return site, deploy, settings, notFoundOr(err)
	}
	switch {
	case site.State == "trashed":
		return site, deploy, settings, errNotFound
	case site.State == "suspended":
		return site, deploy, settings, errSuspended
	case site.State != "active":
		return site, deploy, settings, problem(http.StatusConflict, "conflict", "The site is not ready to be copied.")
	case site.ParentID != nil:
		return site, deploy, settings, problem(http.StatusConflict, "conflict", "This is a copy already. Create the preview from the live site.")
	}
	if deploy, err = q.GetGitDeploy(ctx, id); errors.Is(err, sql.ErrNoRows) {
		return site, deploy, settings, problem(http.StatusConflict, "conflict", "Set up Git deployment first.")
	} else if err != nil {
		return site, deploy, settings, err
	}
	if settings, err = jobs.PreviewSettings(deploy); err != nil {
		return site, deploy, settings, err
	}
	switch {
	case settings.Domain == "":
		err = problem(http.StatusConflict, "conflict", "Enter the domain of the previews first.")
	case branch == deploy.Ref:
		err = badInput("branch", "The site itself runs this branch.")
	}
	return site, deploy, settings, err
}

// redeployPreview returns 0 if the branch needs a new site. One whose preparation failed is thrown away.
func (s *Server) redeployPreview(ctx context.Context, q *db.Queries, parent db.GitDeploy, branch, actor string) (int64, error) {
	p, err := q.PreviewOfBranch(ctx, db.PreviewOfBranchParams{ParentID: parent.SiteID, Branch: branch})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	site, err := q.GetSite(ctx, p.SiteID)
	if err != nil {
		return 0, err
	}
	deploy, err := q.GetGitDeploy(ctx, p.SiteID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	open, err := q.OpenJobsOfSite(ctx, &p.SiteID)
	if err != nil {
		return 0, err
	}
	going := slices.ContainsFunc(open, func(j db.Job) bool { return j.Kind == "site.trash" || j.Kind == "site.purge" })
	switch {
	case site.State == "suspended":
		return 0, errSuspended
	case site.State == "trashed", going:
		return 0, jobs.ForgetPreview(ctx, q, p.SiteID)
	case site.State == "failed" && deploy.LastDeployAt == 0:
		if err := jobs.RemovePreview(ctx, q, s.Box, p.SiteID, "system"); err != nil {
			return 0, err
		}
		return 0, jobs.ForgetPreview(ctx, q, p.SiteID)
	}
	if err := q.TouchPreview(ctx, db.TouchPreviewParams{PushedAt: time.Now().Unix(), SiteID: p.SiteID}); err != nil {
		return 0, err
	}
	if deploy.Repository != parent.Repository || deploy.Ref != branch { // also when somebody removed its Git settings
		if deploy.SiteID == 0 {
			deploy.Build = parent.Build
		}
		if err := saveBranch(ctx, q, p.SiteID, parent, branch, fromJSON[[]string](deploy.Build)); err != nil {
			return 0, err
		}
	}
	if i := slices.IndexFunc(open, func(j db.Job) bool { return j.Kind == jobs.PreviewKind }); i >= 0 && site.State == "pending" {
		return open[i].ID, nil // it hasn't fetched the code yet
	}
	id, _, err := s.queueDeployIn(ctx, q, site, actor)
	return id, err
}

func saveBranch(ctx context.Context, q *db.Queries, siteID int64, parent db.GitDeploy, branch string, build []string) error {
	return q.SaveGitDeploy(ctx, db.SaveGitDeployParams{
		SiteID: siteID, Repository: parent.Repository, Ref: branch, Build: toJSON(append([]string{}, build...)), Shared: parent.Shared, Keep: 1, WebhookEnc: []byte{},
	})
}

// newPreview stores everything about the site, like CloneSite, and enqueues the job that fills it.
func (s *Server) newPreview(ctx context.Context, q *db.Queries, parent db.Site, deploy db.GitDeploy, settings apigen.PreviewSettings, branch, actor string) (int64, error) {
	if err := roomForPreview(ctx, q, parent.ID, settings.Max, actor == "webhook"); err != nil {
		return 0, err
	}
	originals, err := previewDatabases(ctx, q, parent.ID, settings.Databases)
	if err != nil {
		return 0, err
	}
	c, err := previewSiteConfig(ctx, q, parent, settings.Domain, branch)
	if err != nil {
		return 0, err
	}
	name, err := freePreviewName(ctx, q, parent.Name, branch)
	if err != nil {
		return 0, err
	}
	bare := c // the history of the preview must not begin with access to the live database
	bare.Command, bare.Snippet = []string{}, ""
	site, err := jobs.AddSite(ctx, q, s.Box, db.CreateSiteParams{Name: name, Config: toJSON(bare), ParentID: &parent.ID, CreatedAt: time.Now().Unix()})
	if err != nil {
		return 0, err
	}
	note(ctx, "preview", site.Name)
	if err := errors.Join(q.SetSiteApp(ctx, db.SetSiteAppParams{App: parent.App, ID: site.ID}), claimDomains(ctx, q, site.ID, c), checkSitePort(ctx, q, site.ID, c)); err != nil {
		return 0, err
	}
	args := jobs.PreviewArgs{SiteID: site.ID, FromID: parent.ID}
	var swaps []jobs.DatabaseSwap
	if settings.Databases {
		args.Databases, swaps, err = s.copyDatabases(ctx, q, originals, site)
	} else {
		swaps, err = s.originalAccess(originals)
	}
	if err != nil {
		return 0, err
	}
	own := len(args.Databases) > 0
	if args.LeftOut, err = s.copyVariables(ctx, q, parent.ID, site.ID, swaps, own); err != nil {
		return 0, err
	}
	if snippet, err := s.repointConfig(ctx, q, site, c, swaps, own); err != nil {
		return 0, err
	} else if snippet {
		args.LeftOut = append(args.LeftOut, "nginx settings")
	}
	if site, err = q.GetSite(ctx, site.ID); err != nil {
		return 0, err
	}
	build := fromJSON[[]string](deploy.Build)
	if !own && (len(originals) > 0 || len(args.LeftOut) > 0) { // they would fail without a database
		args.LeftOut = append(args.LeftOut, slices.DeleteFunc(slices.Clone(build), func(b string) bool { return !needsDatabase(b) })...)
		build = slices.DeleteFunc(build, needsDatabase)
	}
	if err := saveBranch(ctx, q, site.ID, deploy, branch, build); err != nil {
		return 0, err
	}
	if err := s.protectPreview(ctx, q, site.ID, parent.ID, branch); err != nil {
		return 0, err
	}
	if _, err := siteconf.Build(ctx, q, s.Box, site); err != nil {
		return 0, configError(err)
	}
	return s.enqueueIn(ctx, q, jobs.Spec{Kind: jobs.PreviewKind, Title: "Create a preview of " + parent.Name + " from " + branch, Lock: jobs.SiteLock(site.ID),
		SiteID: &site.ID, Actor: actor, Args: args})
}

// repointConfig keeps access to the live database that somebody wrote into the settings of the site itself out of the preview.
func (s *Server) repointConfig(ctx context.Context, q *db.Queries, site db.Site, c apigen.SiteConfig, swaps []jobs.DatabaseSwap, own bool) (dropped bool, err error) {
	command, ok := jobs.PreviewCommand(c.Command, swaps, own)
	if !ok {
		return false, problem(http.StatusConflict, "conflict", "The start command holds the access to a database that a preview must not use. Move it to a variable first.")
	}
	c.Command = append([]string{}, command...)
	if c.Snippet, ok = jobs.PreviewSnippet(c.Snippet, swaps, own); !ok {
		c.Snippet, dropped = "", true
	}
	return dropped, jobs.StoreSiteConfig(ctx, q, s.Box, site.ID, toJSON(c))
}

func needsDatabase(step string) bool {
	return strings.HasSuffix(step, "-migrate") || step == "typo3-setup"
}

// roomForPreview refuses instead of replacing the oldest one: whoever may push could otherwise throw out what others are looking at.
// Pushes also have a limit for a week; an administrator may go past that by hand.
func roomForPreview(ctx context.Context, q *db.Queries, parentID int64, most int, pushed bool) error {
	rows, err := q.ListPreviews(ctx, parentID)
	if err != nil {
		return err
	}
	if len(rows) >= most {
		return problem(http.StatusConflict, previewLimit, "There are %d previews already, as many as the settings allow. Delete one, or its branch, then push again.", len(rows))
	}
	if !pushed {
		return nil
	}
	room, err := jobs.RoomForNewPreview(ctx, q, parentID, most, time.Now())
	if err == nil && !room {
		err = problem(http.StatusConflict, previewLimit, "Pushes created as many previews within a week as they may. An administrator can create one by hand.")
	}
	return err
}

// ownersHaveStorage: the files of a preview fill the disk because of a push to the site of a customer.
func ownersHaveStorage(ctx context.Context, q *db.Queries, siteID int64) error {
	owners, err := q.CustomersOfSite(ctx, siteID)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		if err := storageFor(ctx, q, &owner, 0); err != nil {
			return err
		}
	}
	return nil
}

func previewDatabases(ctx context.Context, q *db.Queries, parentID int64, copied bool) ([]db.Database, error) {
	rows, err := q.DatabasesOfSite(ctx, &parentID)
	switch {
	case err != nil || !copied || len(rows) == 0:
		return rows, err
	case !features.EnabledIn(ctx, q, "databases"):
		return nil, problem(http.StatusConflict, "conflict", "Databases are switched off. An owner can switch them on under Settings, Features.")
	case slices.ContainsFunc(rows, func(d db.Database) bool { return d.State != jobs.DatabaseActive }):
		return nil, problem(http.StatusConflict, "conflict", "A database of this site isn't ready. Wait for its job, or drop it first.")
	}
	return rows, nil
}

// previewSiteConfig keeps what the code needs. What belongs to the live site alone stays there: its names, redirects, mail and workers.
func previewSiteConfig(ctx context.Context, q *db.Queries, parent db.Site, domain, branch string) (apigen.SiteConfig, error) {
	c, err := siteconf.Parse(parent)
	if err != nil {
		return c, err
	}
	if c.Kind == "proxy" {
		return c, problem(http.StatusConflict, "conflict", "A proxy site has no files to deploy.")
	}
	name, err := freePreviewDomain(ctx, q, domain, branch)
	if err != nil {
		return c, err
	}
	c.Domains, c.RedirectDomains, c.Redirects = []string{name}, []string{}, []apigen.Redirect{}
	c.Hsts, c.Maintenance = false, false
	c.Workers, c.ProtectedPaths = nil, nil // the password covers everything
	withoutPerformance(&c)
	if err := normalize(&c); err != nil {
		return c, err
	}
	if c.Kind == "app" {
		c.Port, err = freeSitePort(ctx, q, c.Port)
	}
	return c, err
}

// branchLabel makes one part of a domain name of a branch.
func branchLabel(branch string) string {
	parts := strings.FieldsFunc(strings.ToLower(branch), func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') })
	label := strings.Join(parts, "-")
	return strings.Trim(label[:min(len(label), maxPreviewLabel)], "-")
}

func freePreviewDomain(ctx context.Context, q *db.Queries, domain, branch string) (string, error) {
	label, sum := branchLabel(branch), sha256.Sum256([]byte(branch))
	for _, l := range []string{label, label + "-" + hex.EncodeToString(sum[:3]), label + "-" + strings.ToLower(rand.Text()[:6])} {
		name := l + "." + domain
		if _, err := q.SiteOfDomain(ctx, name); errors.Is(err, sql.ErrNoRows) {
			return name, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", problem(http.StatusConflict, "conflict", "There is no free name for this branch below %s.", domain)
}

// freePreviewName leaves out names of deleted sites, whose logs and backups are kept by name.
func freePreviewName(ctx context.Context, q *db.Queries, parent, branch string) (string, error) {
	sites, err := q.ListSites(ctx)
	if err != nil {
		return "", err
	}
	short := parent[:min(len(parent), 13)] + strings.ReplaceAll(branchLabel(branch), "-", "")
	name := short[:min(len(short), maxSiteName)]
	for range 5 {
		retired, err := q.IsRetiredName(ctx, name)
		if err != nil {
			return "", err
		}
		if retired == 0 && !slices.ContainsFunc(sites, func(s db.Site) bool { return s.Name == name }) {
			return name, nil
		}
		name = short[:min(len(short), maxSiteName-5)] + strings.ToLower(rand.Text()[:5])
	}
	return "", errors.New("no free name for the preview")
}

// copyVariables seals the variables anew for the preview and returns the names of those that stay behind.
func (s *Server) copyVariables(ctx context.Context, q *db.Queries, from, to int64, swaps []jobs.DatabaseSwap, own bool) (left []string, err error) {
	env, err := q.ListEnv(ctx, from)
	if err != nil {
		return nil, err
	}
	for _, e := range env {
		value, err := s.Box.Open(siteconf.EnvLabel(from, e.Name), e.ValueEnc)
		if err != nil {
			return nil, err
		}
		next, ok := jobs.PreviewVariable(e.Name, string(value), swaps, own)
		if !ok {
			left = append(left, e.Name)
			continue
		}
		if err := q.SetEnv(ctx, db.SetEnvParams{SiteID: to, Name: e.Name, ValueEnc: s.Box.Seal(siteconf.EnvLabel(to, e.Name), []byte(next))}); err != nil {
			return nil, err
		}
	}
	return left, nil
}

// protectPreview gives the preview one login of its own. Those of the original don't work there.
func (s *Server) protectPreview(ctx context.Context, q *db.Queries, siteID, parentID int64, branch string) error {
	password := secrets.Token()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), basicAuthCost)
	if err != nil {
		return err
	}
	if err := q.SetSiteLogin(ctx, db.SetSiteLoginParams{SiteID: siteID, Username: jobs.PreviewUser, Hash: string(hash)}); err != nil {
		return err
	}
	return q.AddPreview(ctx, db.AddPreviewParams{SiteID: siteID, ParentID: parentID, Branch: branch, PasswordEnc: s.Box.Seal(jobs.PreviewLabel(siteID), []byte(password)), PushedAt: time.Now().Unix()})
}
