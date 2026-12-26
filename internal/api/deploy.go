package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const (
	maxHook        = 2 << 20
	hooksPerMinute = 30
)

var errSuspended = &Problem{Status: http.StatusConflict, Code: "suspended", Message: "This site is suspended. Resume it first."}

var errSignature = &Problem{Status: http.StatusUnauthorized, Code: "bad_signature", Message: "The webhook signature is not valid."}

func webhookLabel(siteID int64) string { return fmt.Sprintf("git_deploys:%d:webhook", siteID) }

// webhookSecret is empty until somebody creates one.
func (s *Server) webhookSecret(deploy db.GitDeploy) ([]byte, error) {
	if len(deploy.WebhookEnc) == 0 {
		return nil, nil
	}
	return s.Box.Open(webhookLabel(deploy.SiteID), deploy.WebhookEnc)
}

// hookProof holds the headers a Git host proves a call with.
type hookProof struct {
	github, hub, gitlab string // X-Hub-Signature-256, X-Hub-Signature (Bitbucket), X-Gitlab-Token
}

// valid accepts exactly one scheme per request. GitHub and Gitea also send a SHA-1 X-Hub-Signature, which is ignored.
func (p hookProof) valid(secret, body []byte) bool {
	signature := p.github
	if signature == "" && strings.HasPrefix(p.hub, "sha256=") {
		signature = p.hub
	}
	switch {
	case p.gitlab == "":
		return validSignature(signature, secret, body)
	case signature != "":
		return false
	}
	got, want := sha256.Sum256([]byte(p.gitlab)), sha256.Sum256(secret) // equal length, so the compare leaks nothing
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

// validSignature checks a "sha256=<hex>" header over the raw body in constant time.
func validSignature(header string, secret, body []byte) bool {
	hexMAC, ok := strings.CutPrefix(header, "sha256=")
	got, err := hex.DecodeString(hexMAC)
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil)) && ok && err == nil
}

// pushedRefs reads the pushed branches and tags from a JSON or form encoded push event, without deleted ones.
func pushedRefs(body []byte) []string {
	if form, ok := strings.CutPrefix(string(body), "payload="); ok {
		form, _, _ = strings.Cut(form, "&")
		decoded, err := url.QueryUnescape(form)
		if err != nil {
			return nil
		}
		body = []byte(decoded)
	}
	var event struct {
		Ref     string `json:"ref"`
		Deleted bool   `json:"deleted"` // GitHub
		After   string `json:"after"`   // GitLab: all zeros for a deleted branch
		Push    struct {
			Changes []struct {
				New *struct{ Type, Name string } `json:"new"` // Bitbucket: null for a deleted one
			} `json:"changes"`
		} `json:"push"`
	}
	if json.Unmarshal(body, &event) != nil || event.Deleted || (event.After != "" && strings.Trim(event.After, "0") == "") {
		return nil
	}
	refs := []string{event.Ref}
	for _, change := range event.Push.Changes {
		if n := change.New; n != nil && n.Type == "branch" {
			refs = append(refs, "refs/heads/"+n.Name)
		} else if n != nil && n.Type == "tag" {
			refs = append(refs, "refs/tags/"+n.Name)
		}
	}
	return refs
}

// hookTarget returns the site and its deploy settings when the proof fits; unknown sites look like a wrong one.
func (s *Server) hookTarget(ctx context.Context, siteID int64, proof hookProof, body []byte) (db.Site, db.GitDeploy, error) {
	site, err := s.Store.GetSite(ctx, siteID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return site, db.GitDeploy{}, err
	}
	deploy, deployErr := s.Store.GetGitDeploy(ctx, siteID)
	if deployErr != nil && !errors.Is(deployErr, sql.ErrNoRows) {
		return site, deploy, deployErr
	}
	known := err == nil && deployErr == nil && site.State != "trashed"
	secret := []byte(secrets.Token()) // compared against for unknown sites too
	if known {
		if secret, err = s.webhookSecret(deploy); err != nil {
			return site, deploy, err
		}
		if len(secret) == 0 { // no call can be genuine
			return site, deploy, errSignature
		}
	}
	if !proof.valid(secret, body) || !known {
		return site, deploy, errSignature
	}
	return site, deploy, nil
}

// DeployHook is public: the signature over the body, or GitLab's token, is the only proof of who calls.
func (s *Server) DeployHook(ctx context.Context, in apigen.DeployHookRequestObject) (apigen.DeployHookResponseObject, error) {
	body, err := io.ReadAll(io.LimitReader(in.Body, maxHook+1))
	if err != nil {
		return nil, problem(http.StatusBadRequest, "invalid", "The request could not be read.")
	}
	if len(body) > maxHook {
		return nil, problem(http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
	}
	site, deploy, err := s.hookTarget(ctx, in.SiteID, hookProof{
		github: deref(in.Params.XHubSignature256), hub: deref(in.Params.XHubSignature), gitlab: deref(in.Params.XGitlabToken),
	}, body)
	if err != nil {
		return nil, err
	}
	from(ctx).siteID = &site.ID
	wanted := []string{"refs/heads/" + deploy.Ref, "refs/tags/" + deploy.Ref, deploy.Ref}
	if !slices.ContainsFunc(pushedRefs(body), func(ref string) bool { return slices.Contains(wanted, ref) }) {
		return apigen.DeployHook204Response{}, nil
	}
	owners, err := s.Store.CustomersOfSite(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	for _, owner := range owners {
		if err := s.hasStorage(ctx, &owner, 0); err != nil {
			return nil, err
		}
	}
	if _, _, err := s.queueDeploy(ctx, site.ID, "webhook"); err != nil {
		return nil, err
	}
	return apigen.DeployHook204Response{}, nil
}

// queueDeploy enqueues a deploy unless one is waiting already, which will fetch the newest code anyway.
func (s *Server) queueDeploy(ctx context.Context, siteID int64, actor string) (ref apigen.JobRef, created bool, err error) {
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		site, err := q.GetSite(ctx, siteID)
		if err != nil || site.State == "trashed" {
			return errNotFound
		}
		if site.State == "suspended" {
			return errSuspended
		}
		if _, err := q.GetGitDeploy(ctx, siteID); errors.Is(err, sql.ErrNoRows) {
			return problem(http.StatusConflict, "conflict", "Set up Git deployment first.")
		} else if err != nil {
			return err
		}
		id, err := q.QueuedDeploy(ctx, &siteID)
		if err == nil {
			ref.JobID = id
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		created = true
		ref.JobID, err = s.enqueueIn(ctx, q, jobs.Spec{Kind: "site.deploy", Title: "Deploy " + site.Name, Lock: jobs.SiteLock(siteID), SiteID: &siteID,
			Actor: actor, Args: jobs.SiteArgs{SiteID: siteID}})
		return err
	})
	if err == nil && created {
		s.announce(ctx, ref.JobID)
	}
	return ref, created, err
}

// gitOut collects the settings and what the server knows about the releases.
func (s *Server) gitOut(ctx context.Context, site db.Site) (apigen.GitDeploy, error) {
	out := apigen.GitDeploy{
		Build: []string{}, Shared: []string{}, Releases: []string{}, Keep: 5, WebhookURL: s.hookURL(ctx, site.ID),
		AvailableSteps: slices.Sorted(maps.Keys(validate.BuildSteps)),
	}
	deploy, err := s.Store.GetGitDeploy(ctx, site.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err == nil {
		out.Repository, out.Ref, out.Keep = deploy.Repository, deploy.Ref, int(deploy.Keep)
		out.Build = append(out.Build, fromJSON[[]string](deploy.Build)...)
		out.Shared = append(out.Shared, fromJSON[[]string](deploy.Shared)...)
		out.LastCommit, out.LastDeployAt = deploy.LastCommit, deploy.LastDeployAt
		out.WebhookSecretSet = len(deploy.WebhookEnc) > 0
	}
	key, err := s.Agent.SiteDeployKey(agentCtx(ctx), ops.SiteDeployKeyIn{Name: site.Name})
	if err != nil {
		return out, err
	}
	out.DeployKey = key.PublicKey
	releases, err := s.Agent.SiteReleases(agentCtx(ctx), ops.SiteReleasesIn{Name: site.Name})
	if err != nil {
		return out, err
	}
	out.Releases = append(out.Releases, releases.Releases...)
	out.Current = releases.Current
	return out, nil
}

func (s *Server) hookURL(ctx context.Context, siteID int64) string {
	base := from(ctx).origin
	if name, err := s.Store.Setting(ctx, "hostname"); err == nil && name != "" {
		base = jobs.PanelURL(name)
	}
	return fmt.Sprintf("%s/api/hooks/%d", base, siteID)
}

// codeSite is a site that can receive code.
func (s *Server) codeSite(ctx context.Context, siteID int64) (db.Site, error) {
	site, err := s.site(ctx, siteID, false)
	if err != nil {
		return site, err
	}
	c, err := siteconf.Parse(site)
	if err != nil {
		return site, err
	}
	if c.Kind == "proxy" {
		return site, problem(http.StatusConflict, "conflict", "A proxy site has no files to deploy.")
	}
	return site, nil
}

func (s *Server) GetGitDeploy(ctx context.Context, in apigen.GetGitDeployRequestObject) (apigen.GetGitDeployResponseObject, error) {
	site, err := s.codeSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	out, err := s.gitOut(ctx, site)
	if err != nil {
		return nil, err
	}
	return apigen.GetGitDeploy200JSONResponse(out), nil
}

func checkGitDeploy(in apigen.GitDeployInput) error {
	switch {
	case validate.GitURL(in.Repository) != nil:
		return badInput("repository", "Use https://host/path or git@host:path.")
	case validate.GitRef(in.Ref) != nil:
		return badInput("ref", "Enter a branch, tag or commit.")
	case in.Keep < 1 || in.Keep > 20:
		return badInput("keep", "Keep 1 to 20 releases.")
	case len(in.Build) > 10 || slices.ContainsFunc(in.Build, func(b string) bool { return validate.BuildStep(b) != nil }):
		return badInput("build", "Choose at most 10 of the known build steps.")
	case len(in.Shared) > 32 || slices.ContainsFunc(in.Shared, func(p string) bool { return p == "." || validate.RelPath(p) != nil }):
		return badInput("shared", "Shared paths are at most 32 files or folders inside the release.")
	}
	return nil
}

func (s *Server) SetGitDeploy(ctx context.Context, in apigen.SetGitDeployRequestObject) (apigen.SetGitDeployResponseObject, error) {
	site, err := s.codeSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	c := *in.Body
	if c.Repository == "" {
		return nil, problem(http.StatusConflict, "conflict", "Enter a repository. To stop deploying, remove Git deployment instead.")
	}
	if err := checkGitDeploy(c); err != nil {
		return nil, err
	}
	note(ctx, "repository", c.Repository)
	note(ctx, "ref", c.Ref)
	err = s.Store.SaveGitDeploy(ctx, db.SaveGitDeployParams{
		SiteID: site.ID, Repository: c.Repository, Ref: c.Ref, Build: toJSON(c.Build), Shared: toJSON(c.Shared), Keep: int64(c.Keep),
		WebhookEnc: []byte{}, // ignored when the row exists; NewWebhookSecret fills it
	})
	if err != nil {
		return nil, err
	}
	out, err := s.gitOut(ctx, site)
	if err != nil {
		return nil, err
	}
	return apigen.SetGitDeploy200JSONResponse(out), nil
}

// DeleteGitDeploy forgets the settings, the webhook secret and the deploy key. Files and releases stay, so the site keeps running.
func (s *Server) DeleteGitDeploy(ctx context.Context, in apigen.DeleteGitDeployRequestObject) (apigen.DeleteGitDeployResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	if _, err := s.Store.GetGitDeploy(ctx, site.ID); err != nil {
		return nil, notFoundOr(err)
	}
	// The key first: if this fails, the settings are still there to try again.
	if _, err := s.Agent.SiteDeployKeyDelete(agentCtx(ctx), ops.SiteDeployKeyDeleteIn{Name: site.Name}); err != nil {
		return nil, err
	}
	n, err := s.Store.DeleteGitDeploy(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errNotFound
	}
	return apigen.DeleteGitDeploy204Response{}, jobs.ClearAlert(ctx, s.deps(), jobs.DeployAlertKey(site.ID))
}

// NewWebhookSecret is the only response that contains the secret.
func (s *Server) NewWebhookSecret(ctx context.Context, in apigen.NewWebhookSecretRequestObject) (apigen.NewWebhookSecretResponseObject, error) {
	site, err := s.codeSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	secret := secrets.Token()
	n, err := s.Store.SetWebhookSecret(ctx, db.SetWebhookSecretParams{WebhookEnc: s.Box.Seal(webhookLabel(site.ID), []byte(secret)), SiteID: site.ID})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, problem(http.StatusConflict, "conflict", "Set up Git deployment first.")
	}
	return apigen.NewWebhookSecret200JSONResponse{Secret: secret}, nil
}

func (s *Server) DeploySite(ctx context.Context, in apigen.DeploySiteRequestObject) (apigen.DeploySiteResponseObject, error) {
	if _, err := s.codeSite(ctx, in.SiteID); err != nil {
		return nil, err
	}
	ref, _, err := s.queueDeploy(ctx, in.SiteID, "")
	if err != nil {
		return nil, err
	}
	return apigen.DeploySite202JSONResponse(ref), nil
}

func (s *Server) RollbackSite(ctx context.Context, in apigen.RollbackSiteRequestObject) (apigen.RollbackSiteResponseObject, error) {
	site, err := s.codeSite(ctx, in.SiteID)
	if err != nil {
		return nil, err
	}
	release := in.Body.Release
	if validate.ReleaseID(release) != nil {
		return nil, badInput("release", "Choose one of the listed releases.")
	}
	note(ctx, "release", release)
	ref, err := s.enqueue(ctx, jobs.Spec{Kind: "site.rollback", Title: "Roll back " + site.Name, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID,
		Args: jobs.RollbackArgs{SiteID: site.ID, Release: release}})
	if err != nil {
		return nil, err
	}
	return apigen.RollbackSite202JSONResponse(ref), nil
}
