package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	maxEnvVars    = 200
	maxSiteLogins = 50
	maxSSHKeys    = 50
	minRSABits    = 3072
	minPassword   = 8
	maxPassword   = 72 // bcrypt ignores the rest
	// nginx checks the hash on every request and blocks its worker meanwhile, so this is below bcrypt.DefaultCost (10).
	basicAuthCost = 8
	defaultLines  = 200
	maxLines      = 2000 // of one answer, see ops.yaml
	noIndex       = "add_header X-Robots-Tag \"noindex, nofollow\" always;\n"
)

// agentCtx names the caller in the agent's audit log.
func agentCtx(ctx context.Context) context.Context { return ops.WithActor(ctx, who(ctx).Name()) }

// changeSite stores a change of the desired state and enqueues the job that applies it.
func (s *Server) changeSite(ctx context.Context, siteID int64, title string, change func(q *db.Queries, site db.Site) error) (apigen.JobRef, error) {
	return s.withSite(ctx, siteID, func(q *db.Queries, site db.Site) (int64, error) {
		if err := change(q, site); err != nil {
			return 0, err
		}
		if _, err := siteconf.Build(ctx, q, s.Box, site); err != nil {
			return 0, configError(err)
		}
		return s.applySite(ctx, q, site, title)
	})
}

// ListEnv returns names only: values are write-only.
func (s *Server) ListEnv(ctx context.Context, in apigen.ListEnvRequestObject) (apigen.ListEnvResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, false); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListEnv(ctx, in.SiteID)
	return apigen.ListEnv200JSONResponse(mapAll(rows, func(e db.SiteEnv) apigen.EnvVar { return apigen.EnvVar{Name: e.Name} })), err
}

func (s *Server) SetEnv(ctx context.Context, in apigen.SetEnvRequestObject) (apigen.SetEnvResponseObject, error) {
	name, value := in.Body.Name, in.Body.Value
	if err := validate.EnvName(name); err != nil {
		return nil, badInput("name", "Use letters, digits and underscores, not starting with a digit.")
	}
	if err := validate.EnvValue(value); err != nil {
		return nil, badInput("value", "The value is too long, or contains line breaks or control characters.")
	}
	note(ctx, "name", name)
	ref, err := s.changeSite(ctx, in.SiteID, "Set a variable of", func(q *db.Queries, site db.Site) error {
		rows, err := q.ListEnv(ctx, site.ID)
		if err != nil {
			return err
		}
		if len(rows) >= maxEnvVars && !slices.ContainsFunc(rows, func(e db.SiteEnv) bool { return e.Name == name }) {
			return badInput("name", "A site can have at most %d variables.", maxEnvVars)
		}
		return q.SetEnv(ctx, db.SetEnvParams{SiteID: site.ID, Name: name, ValueEnc: s.Box.Seal(siteconf.EnvLabel(site.ID, name), []byte(value))})
	})
	return apigen.SetEnv202JSONResponse(ref), err
}

// SetEnvBatch saves several variables with one restart. Nothing is stored if one of them is refused.
func (s *Server) SetEnvBatch(ctx context.Context, in apigen.SetEnvBatchRequestObject) (apigen.SetEnvBatchResponseObject, error) {
	vars := in.Body.Variables
	if len(vars) == 0 || len(vars) > maxEnvVars {
		return nil, badInput("variables", "Enter 1 to %d variables.", maxEnvVars)
	}
	names := make([]string, 0, len(vars))
	for _, v := range vars {
		if validate.EnvName(v.Name) != nil {
			return nil, badInput("variables", "%q: use letters, digits and underscores, not starting with a digit.", v.Name)
		}
		if validate.EnvValue(v.Value) != nil {
			return nil, badInput("variables", "%s: the value is too long, or contains line breaks or control characters.", v.Name)
		}
		if slices.Contains(names, v.Name) {
			return nil, badInput("variables", "%s is entered twice.", v.Name)
		}
		names = append(names, v.Name)
	}
	note(ctx, "names", names)
	ref, err := s.changeSite(ctx, in.SiteID, "Set variables of", func(q *db.Queries, site db.Site) error {
		for _, v := range vars {
			if err := q.SetEnv(ctx, db.SetEnvParams{SiteID: site.ID, Name: v.Name, ValueEnc: s.Box.Seal(siteconf.EnvLabel(site.ID, v.Name), []byte(v.Value))}); err != nil {
				return err
			}
		}
		rows, err := q.ListEnv(ctx, site.ID)
		if err == nil && len(rows) > maxEnvVars {
			return badInput("variables", "A site can have at most %d variables.", maxEnvVars)
		}
		return err
	})
	return apigen.SetEnvBatch202JSONResponse(ref), err
}

func (s *Server) DeleteEnv(ctx context.Context, in apigen.DeleteEnvRequestObject) (apigen.DeleteEnvResponseObject, error) {
	note(ctx, "name", in.Params.Name)
	ref, err := s.changeSite(ctx, in.SiteID, "Remove a variable of", func(q *db.Queries, site db.Site) error {
		return found(q.DeleteEnv(ctx, db.DeleteEnvParams{SiteID: site.ID, Name: in.Params.Name}))
	})
	return apigen.DeleteEnv202JSONResponse(ref), err
}

func (s *Server) SetBasicAuth(ctx context.Context, in apigen.SetBasicAuthRequestObject) (apigen.SetBasicAuthResponseObject, error) {
	user, password := in.Body.User, in.Body.Password
	if err := validate.LoginName(user); err != nil {
		return nil, badInput("user", "Use letters, digits and . _ @ - for the user name.")
	}
	if len(password) < minPassword || len(password) > maxPassword {
		return nil, badInput("password", "Use %d to %d characters.", minPassword, maxPassword)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), basicAuthCost)
	if err != nil {
		return nil, err
	}
	note(ctx, "user", user)
	ref, err := s.changeSite(ctx, in.SiteID, "Change the logins of", func(q *db.Queries, site db.Site) error {
		logins, err := q.ListSiteLogins(ctx, site.ID)
		if err != nil {
			return err
		}
		if len(logins) >= maxSiteLogins && !slices.ContainsFunc(logins, func(l db.SiteLogin) bool { return l.Username == user }) {
			return badInput("user", "A site can have at most %d logins.", maxSiteLogins)
		}
		return q.SetSiteLogin(ctx, db.SetSiteLoginParams{SiteID: site.ID, Username: user, Hash: string(hash)})
	})
	return apigen.SetBasicAuth202JSONResponse(ref), err
}

func (s *Server) DeleteBasicAuth(ctx context.Context, in apigen.DeleteBasicAuthRequestObject) (apigen.DeleteBasicAuthResponseObject, error) {
	note(ctx, "user", in.Params.User)
	ref, err := s.changeSite(ctx, in.SiteID, "Change the logins of", func(q *db.Queries, site db.Site) error {
		return found(q.DeleteSiteLogin(ctx, db.DeleteSiteLoginParams{SiteID: site.ID, Username: in.Params.User}))
	})
	return apigen.DeleteBasicAuth202JSONResponse(ref), err
}

func (s *Server) GetSiteLogs(ctx context.Context, in apigen.GetSiteLogsRequestObject) (apigen.GetSiteLogsResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	ask, err := siteLogsQuestion(site, in.Params)
	if err != nil {
		return nil, err
	}
	if ask.Search != "" && byModel(ctx) {
		return s.maskedLogSearch(ctx, ask)
	}
	res, err := s.Agent.SiteLogs(agentCtx(ctx), ask)
	return apigen.GetSiteLogs200JSONResponse{Lines: append([]string{}, res.Lines...), Cut: some(res.Cut)}, err
}

// maskedLogSearch searches what a model gets to see. In the log itself it could find out a masked secret letter by letter.
func (s *Server) maskedLogSearch(ctx context.Context, ask ops.SiteLogsIn) (apigen.GetSiteLogsResponseObject, error) {
	search, wanted := strings.ToLower(ask.Search), ask.Lines
	ask.Search, ask.Lines = "", maxLines
	res, err := s.Agent.SiteLogs(agentCtx(ctx), ask)
	if err != nil {
		return nil, err
	}
	masker, err := s.knownSecrets(ctx, who(ctx))
	if err != nil {
		return nil, err
	}
	lines := slices.DeleteFunc(masker.Lines(res.Lines), func(line string) bool { return !strings.Contains(strings.ToLower(line), search) })
	cut := res.Cut || len(res.Lines) == maxLines
	return apigen.GetSiteLogs200JSONResponse{Lines: append([]string{}, lines[max(0, len(lines)-wanted):]...), Cut: some(cut)}, nil
}

func siteLogsQuestion(site db.Site, p apigen.GetSiteLogsParams) (ops.SiteLogsIn, error) {
	ask := ops.SiteLogsIn{
		Name: site.Name, Log: string(p.Log), Lines: defaultLines, Since: max(site.CreatedAt, deref(p.From)), Until: deref(p.To),
		Search: strings.TrimSpace(deref(p.Search)), Status: string(deref(p.Status)),
	}
	if p.Lines != nil {
		ask.Lines = *p.Lines
	}
	switch {
	case ask.Search != "" && validate.SearchText(ask.Search) != nil:
		return ask, badInput("search", "Search for up to 200 characters in one line.")
	case ask.Status != "" && ask.Log != "access":
		return ask, badInput("status", "Only the access log has a status.")
	case p.To != nil && ask.Until < ask.Since:
		return ask, badInput("to", "The end must be after the start.")
	case p.From != nil && p.To == nil: // any end makes the agent look at the times of the lines, too
		ask.Until = time.Now().Unix()
	}
	return ask, nil
}

func (s *Server) GetSiteUnits(ctx context.Context, in apigen.GetSiteUnitsRequestObject) (apigen.GetSiteUnitsResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	res, err := s.Agent.SiteUsage(agentCtx(ctx), ops.SiteUsageIn{Name: site.Name})
	return apigen.GetSiteUnits200JSONResponse(mapAll(res.Units, unitOut)), err
}

func unitOut(u ops.ServiceState) apigen.Unit {
	return apigen.Unit{Name: u.Name, Active: u.Active, Sub: u.Sub, Installed: u.Installed, Memory: u.Memory}
}

// parseSSHKey accepts one public key without options and returns it without its comment.
func parseSSHKey(text string) (line, fingerprint string, err error) {
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(text)))
	if err != nil || len(rest) > 0 {
		return "", "", badInput("public_key", "Paste one public key, such as the content of id_ed25519.pub.")
	}
	if len(options) > 0 {
		return "", "", badInput("public_key", "Remove the options in front of the key.")
	}
	switch key.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoSKED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoSKECDSA256:
	case ssh.KeyAlgoRSA:
		pub, ok := key.(ssh.CryptoPublicKey).CryptoPublicKey().(*rsa.PublicKey)
		if !ok || pub.N.BitLen() < minRSABits {
			return "", "", badInput("public_key", "RSA keys need at least %d bits; an Ed25519 key is better.", minRSABits)
		}
	default:
		return "", "", badInput("public_key", "This type of key is not accepted; use an Ed25519 key.")
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), ssh.FingerprintSHA256(key), nil
}

func (s *Server) ListSSHKeys(ctx context.Context, in apigen.ListSSHKeysRequestObject) (apigen.ListSSHKeysResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, false); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListSshKeys(ctx, in.SiteID)
	return apigen.ListSSHKeys200JSONResponse(mapAll(rows, func(k db.SshKey) apigen.SSHKey {
		_, fingerprint, _ := parseSSHKey(k.PublicKey)
		return apigen.SSHKey{ID: k.ID, Name: k.Name, Fingerprint: fingerprint, Shell: k.Shell != 0, Commands: k.Commands != 0, CreatedAt: k.CreatedAt}
	})), err
}

// syncKeys stores a change of the keys and enqueues the job that hands all of them to the agent.
func (s *Server) syncKeys(ctx context.Context, siteID int64, change func(q *db.Queries) error) (apigen.JobRef, error) {
	return s.withSite(ctx, siteID, func(q *db.Queries, site db.Site) (int64, error) {
		if err := change(q); err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.Spec{Kind: "site.ssh_keys", Title: "Update SFTP keys of " + site.Name,
			Lock: jobs.SiteLock(site.ID), SiteID: &site.ID, Args: jobs.SiteArgs{SiteID: site.ID}})
	})
}

func (s *Server) AddSSHKey(ctx context.Context, in apigen.AddSSHKeyRequestObject) (apigen.AddSSHKeyResponseObject, error) {
	if _, err := browser(ctx); err != nil { // the key would go on working after the token is gone
		return nil, err
	}
	name := strings.TrimSpace(in.Body.Name)
	if name == "" {
		return nil, badInput("name", "Give the key a name.")
	}
	if err := checkName(name); err != nil {
		return nil, err
	}
	line, fingerprint, err := parseSSHKey(in.Body.PublicKey)
	if err != nil {
		return nil, err
	}
	note(ctx, "fingerprint", fingerprint)
	shell := deref(in.Body.Shell)
	if shell {
		note(ctx, "shell", true)
		if err := s.mayAddShellKey(ctx, line); err != nil {
			return nil, err
		}
	}
	commands := deref(in.Body.Commands)
	if commands {
		note(ctx, "commands", true)
		if !shell {
			return nil, badInput("commands", "A key for commands is also one for a shell.")
		}
		if who(ctx).Customer != nil {
			return nil, problem(http.StatusForbidden, "customer_limit", "Your account doesn't include commands over SSH. Ask your administrator.")
		}
	}
	if err := s.surelyConfirmed(who(ctx)); err != nil { // the key goes on working after the session has ended
		return nil, err
	}
	ref, err := s.syncKeys(ctx, in.SiteID, func(q *db.Queries) error {
		rows, err := q.ListSshKeys(ctx, in.SiteID)
		if err != nil {
			return err
		}
		if len(rows) >= maxSSHKeys {
			return badInput("public_key", "A site can have at most %d keys.", maxSSHKeys)
		}
		if slices.ContainsFunc(rows, func(k db.SshKey) bool { return k.PublicKey == line }) {
			return badInput("public_key", "This key is added already.")
		}
		_, err = q.AddSshKey(ctx, db.AddSshKeyParams{SiteID: in.SiteID, Name: name, PublicKey: line, CreatedAt: time.Now().Unix(), Shell: flag(shell), Commands: flag(commands)})
		if err != nil || !shell {
			return err
		}
		return checkShellKey(ctx, q, in.SiteID, line)
	})
	return apigen.AddSSHKey202JSONResponse(ref), err
}

func (s *Server) DeleteSSHKey(ctx context.Context, in apigen.DeleteSSHKeyRequestObject) (apigen.DeleteSSHKeyResponseObject, error) {
	ref, err := s.syncKeys(ctx, in.SiteID, func(q *db.Queries) error {
		return found(q.DeleteSshKey(ctx, db.DeleteSshKeyParams{ID: in.ID, SiteID: in.SiteID}))
	})
	return apigen.DeleteSSHKey202JSONResponse(ref), err
}

// databaseEnvVar reports whether a variable is one that names a database connection.
func databaseEnvVar(name string) bool {
	return strings.HasPrefix(name, "DB_") || name == "DATABASE_URL"
}

// copySecrets gives a new site the variables and logins of another one. Database access is pointed at the copy's own
// databases; without them, the variables that lead to the original's are left out.
func (s *Server) copySecrets(ctx context.Context, q *db.Queries, from, to int64, swaps []jobs.DatabaseSwap, drop bool) error {
	env, err := q.ListEnv(ctx, from)
	if err != nil {
		return err
	}
	lines := make([]string, len(env))
	refers := false
	for i, e := range env {
		value, err := s.Box.Open(siteconf.EnvLabel(from, e.Name), e.ValueEnc)
		if err != nil {
			return err
		}
		lines[i] = e.Name + "=" + string(value)
		refers = refers || jobs.Repoint(lines[i], swaps) != lines[i]
	}
	for i, e := range env {
		next := jobs.Repoint(lines[i], swaps)
		if drop && (next != lines[i] || refers && databaseEnvVar(e.Name)) {
			continue
		}
		value := strings.TrimPrefix(next, e.Name+"=")
		if err := q.SetEnv(ctx, db.SetEnvParams{SiteID: to, Name: e.Name, ValueEnc: s.Box.Seal(siteconf.EnvLabel(to, e.Name), []byte(value))}); err != nil {
			return err
		}
	}
	logins, err := q.ListSiteLogins(ctx, from)
	if err != nil {
		return err
	}
	for _, l := range logins {
		if err := q.SetSiteLogin(ctx, db.SetSiteLoginParams{SiteID: to, Username: l.Username, Hash: l.Hash}); err != nil {
			return err
		}
	}
	return nil
}

// copyDatabases reserves a database for the copy of each database of the original.
func (s *Server) copyDatabases(ctx context.Context, q *db.Queries, originals []db.Database, site db.Site) (copies []jobs.DatabaseCopy, swaps []jobs.DatabaseSwap, err error) {
	for _, from := range originals {
		to, err := jobs.AddDatabase(ctx, q, s.Box, site.ID, from.Engine, site.Name)
		if errors.Is(err, jobs.ErrDatabaseName) {
			to, err = jobs.AddDatabase(ctx, q, s.Box, site.ID, from.Engine, site.Name+"_"+strings.ToLower(rand.Text()[:4]))
		}
		if err != nil {
			return nil, nil, err
		}
		old, err := jobs.DatabasePassword(s.Box, from)
		if err != nil {
			return nil, nil, err
		}
		next, err := jobs.DatabasePassword(s.Box, to)
		if err != nil {
			return nil, nil, err
		}
		copies = append(copies, jobs.DatabaseCopy{From: from.ID, To: to.ID})
		swaps = append(swaps, jobs.DatabaseSwap{
			From: jobs.DatabaseAccess{Name: from.Name, User: from.Username, Password: old},
			To:   jobs.DatabaseAccess{Name: to.Name, User: to.Username, Password: next},
		})
	}
	return copies, swaps, nil
}

// originalAccess is the database access of the original, for leaving it out of a copy.
func (s *Server) originalAccess(originals []db.Database) (swaps []jobs.DatabaseSwap, err error) {
	for _, d := range originals {
		password, err := jobs.DatabasePassword(s.Box, d)
		if err != nil {
			return nil, err
		}
		swaps = append(swaps, jobs.DatabaseSwap{From: jobs.DatabaseAccess{Name: d.Name, User: d.Username, Password: password}})
	}
	return swaps, nil
}

func (s *Server) CloneSite(ctx context.Context, in apigen.CloneSiteRequestObject) (apigen.CloneSiteResponseObject, error) {
	body := *in.Body
	if err := validate.SiteName(body.Name); err != nil {
		return nil, badInput("name", "%s", sentence(err))
	}
	databasesOn := features.Enabled(ctx, s.Store, "databases")
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		source, err := q.GetSite(ctx, in.SiteID)
		if err != nil || source.State == "trashed" {
			return 0, errNotFound
		}
		if err := refuseAppSite(ctx, q, source.ID); err != nil {
			return 0, err
		}
		if source.State != "active" && source.State != "suspended" {
			return 0, problem(http.StatusConflict, "conflict", "The site is not ready to be copied.")
		}
		if body.Staging && source.ParentID != nil {
			return 0, problem(http.StatusConflict, "conflict", "This is a staging site already. Copy the live site instead.")
		}
		originals, err := q.DatabasesOfSite(ctx, &source.ID)
		if err != nil {
			return 0, err
		}
		switch {
		case len(originals) == 0:
		case body.Staging && !body.Databases:
			return 0, badInput("databases", "This site has a database. A staging copy needs its own, or it would write to the live one.")
		case body.Databases && !databasesOn:
			return 0, badInput("databases", "Databases are switched off. An owner can switch them on under Settings, Features.")
		case body.Databases && slices.ContainsFunc(originals, func(d db.Database) bool { return d.State != jobs.DatabaseActive }):
			return 0, badInput("databases", "A database of this site isn't ready. Wait for its job, or drop it first.")
		}
		c, err := siteconf.Parse(source)
		if err != nil {
			return 0, err
		}
		c.Domains, c.RedirectDomains, c.Hsts = []string{body.Domain}, []string{}, false
		withoutPerformance(&c)
		if err := normalize(&c); err != nil {
			return 0, badInput("domain", "Enter a valid domain name that no site uses.")
		}
		if c.Kind == "app" {
			if c.Port, err = freeSitePort(ctx, q, c.Port); err != nil {
				return 0, err
			}
		}
		// Copies are not indexed. For staging sites siteconf enforces it; other copies can drop the line once they are meant to be found.
		var parent *int64
		if body.Staging {
			parent = &source.ID
		} else if !strings.Contains(c.Snippet, "X-Robots-Tag") {
			c.Snippet = noIndex + c.Snippet
		}
		site, err := jobs.AddSite(ctx, q, s.Box, db.CreateSiteParams{Name: body.Name, Config: toJSON(c), ParentID: parent, CreatedAt: time.Now().Unix()})
		if store.IsUnique(err) {
			return 0, badInput("name", "A site with this name exists already.")
		}
		if err != nil {
			return 0, err
		}
		if _, err := q.SiteOfDomain(ctx, c.Domains[0]); err == nil {
			return 0, badInput("domain", "%s is already used by a site.", c.Domains[0])
		}
		if err := q.SetSiteApp(ctx, db.SetSiteAppParams{App: source.App, ID: site.ID}); err != nil {
			return 0, err
		}
		if err := claimDomains(ctx, q, site.ID, c); err != nil {
			return 0, err
		}
		if err := checkSitePort(ctx, q, site.ID, c); err != nil {
			return 0, err
		}
		args := jobs.CloneArgs{SiteID: site.ID, FromID: source.ID, WithoutDatabases: !body.Databases && len(originals) > 0}
		var swaps []jobs.DatabaseSwap
		if body.Databases {
			args.Databases, swaps, err = s.copyDatabases(ctx, q, originals, site)
		} else {
			swaps, err = s.originalAccess(originals)
		}
		if err != nil {
			return 0, err
		}
		if err := s.copySecrets(ctx, q, source.ID, site.ID, swaps, args.WithoutDatabases); err != nil {
			return 0, err
		}
		if _, err := siteconf.Build(ctx, q, s.Box, site); err != nil {
			return 0, badInput("domain", "%s", sentence(err))
		}
		note(ctx, "copy", site.Name)
		title := "Copy " + source.Name + " to " + site.Name
		if args.WithoutDatabases {
			title += " without databases (config files may point at the live database)"
		}
		return s.enqueueIn(ctx, q, jobs.Spec{Kind: "site.clone", Title: title, Lock: jobs.SiteLock(site.ID), SiteID: &site.ID, Args: args})
	})
	return apigen.CloneSite202JSONResponse(ref), err
}

func (s *Server) PushStaging(ctx context.Context, in apigen.PushStagingRequestObject) (apigen.PushStagingResponseObject, error) {
	staging, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	if staging.ParentID == nil {
		return nil, problem(http.StatusConflict, "conflict", "This is not a staging site.")
	}
	if !who(ctx).CanSite(*staging.ParentID) {
		return nil, errNotFound
	}
	live, err := s.site(ctx, *staging.ParentID, false)
	if err != nil {
		return nil, err
	}
	if staging.State != "active" && staging.State != "suspended" {
		return nil, problem(http.StatusConflict, "conflict", "The staging site is not ready.")
	}
	note(ctx, "live", live.Name)
	ref, err := s.enqueue(ctx, jobs.Spec{Kind: "site.push", Title: "Push " + staging.Name + " to " + live.Name,
		Lock: jobs.SiteLock(live.ID), SiteID: &live.ID, Args: jobs.CloneArgs{SiteID: live.ID, FromID: staging.ID}})
	return apigen.PushStaging202JSONResponse(ref), err
}
