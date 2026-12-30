package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/notify"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

// knownSecrets returns a Masker that hides the secrets the panel holds for everything within the person's reach, so
// that the model gets none of them. Only those: else masking would tell a person whether a guess is another's secret.
// The values are opened for one call and are not kept.
func (s *Server) knownSecrets(ctx context.Context, p *auth.Principal) (*redact.Masker, error) {
	key, err := s.Box.Derive("ai labels")
	if err != nil {
		return nil, err
	}
	m := &redact.Masker{Key: key}
	err = s.knowSites(ctx, p, m)
	if err == nil {
		err = s.knowDatabases(ctx, p, m)
	}
	if err == nil {
		err = s.knowJobs(ctx, p, m)
	}
	if err == nil && p.AllSites() {
		err = errors.Join(s.knowStacks(ctx, m), s.knowServer(ctx, m))
	}
	return m, err
}

func (s *Server) knowSites(ctx context.Context, p *auth.Principal, m *redact.Masker) error {
	sites, err := s.Store.ListSites(ctx)
	if err != nil {
		return err
	}
	for _, site := range sites {
		if !p.CanSite(site.ID) {
			continue
		}
		env, err := s.Store.ListEnv(ctx, site.ID)
		if err != nil {
			return err
		}
		for _, e := range env {
			value, err := s.Box.Open(siteconf.EnvLabel(site.ID, e.Name), e.ValueEnc)
			if err != nil {
				return err
			}
			m.KnowVariable(e.Name, string(value))
		}
		if err := s.knowApp(ctx, site.ID, m); err != nil {
			return err
		}
		deploy, err := s.Store.GetGitDeploy(ctx, site.ID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		secret, err := s.webhookSecret(deploy)
		if err != nil {
			return err
		}
		m.Know(string(secret))
	}
	return nil
}

// knowApp adds the variables of a container app, and its passwords for the registry and the database.
func (s *Server) knowApp(ctx context.Context, siteID int64, m *redact.Masker) error {
	app, err := siteApp(ctx, s.Store.Queries, siteID)
	if err != nil || app == nil {
		return err
	}
	env, err := jobs.OpenAppEnv(s.Box, siteID, app.EnvEnc)
	for _, e := range env {
		m.KnowVariable(e.Name, e.Value)
	}
	registry, err1 := jobs.OpenAppText(s.Box, jobs.AppRegistryLabel(siteID), app.RegistryEnc)
	password, err2 := jobs.OpenAppText(s.Box, jobs.AppDatabaseLabel(siteID), app.DatabaseEnc)
	m.Know(registry)
	m.Know(password)
	return errors.Join(err, err1, err2)
}

func (s *Server) knowDatabases(ctx context.Context, p *auth.Principal, m *redact.Masker) error {
	rows, err := s.Store.ListDatabases(ctx)
	if err != nil {
		return err
	}
	for _, d := range rows {
		if !p.AllSites() && (d.SiteID == nil || !p.CanSite(*d.SiteID)) {
			continue
		}
		password, err := jobs.DatabasePassword(s.Box, d)
		if err != nil {
			return err
		}
		m.Know(password)
	}
	return nil
}

// knowJobs finds the admin passwords of WordPress, which are only kept until their job is over.
func (s *Server) knowJobs(ctx context.Context, p *auth.Principal, m *redact.Masker) error {
	rows, err := s.Store.ListJobs(ctx, db.ListJobsParams{})
	if err != nil {
		return err
	}
	for _, j := range rows {
		if !p.AllSites() && (j.SiteID == nil || !p.CanSite(*j.SiteID)) {
			continue
		}
		password, err := jobs.AdminPassword(s.Box, j)
		if err != nil {
			return err
		}
		m.Know(password)
	}
	return nil
}

func (s *Server) knowStacks(ctx context.Context, m *redact.Masker) error {
	rows, err := s.Store.ListStacks(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		env, err := s.stackEnv(row)
		if err != nil {
			return err
		}
		for _, e := range env {
			m.KnowVariable(e.Name, e.Value)
		}
		values := map[string]string{}
		if len(row.FieldsEnc) > 0 {
			if err := s.Box.OpenJSON(jobs.StackFieldsLabel(row.Name), row.FieldsEnc, &values); err != nil {
				return err
			}
		}
		recipe, _, err := findRecipe(row.Recipe)
		if err != nil {
			return err
		}
		for _, f := range recipe.Fields {
			if f.Type == "password" {
				m.Know(values[f.Name])
			}
		}
		for name, value := range values {
			m.KnowVariable(name, value)
		}
	}
	return nil
}

// knowServer adds what belongs to the server and not to a site: mail and alert channels, backups, DNS and the AI key.
func (s *Server) knowServer(ctx context.Context, m *redact.Masker) error {
	channels, err := s.Store.ListChannels(ctx)
	if err != nil {
		return err
	}
	for _, c := range channels {
		config := notify.Config{}
		if err := s.Box.OpenJSON(jobs.ChannelLabel(c.ID), c.ConfigEnc, &config); err != nil {
			return err
		}
		for name, value := range config {
			m.KnowVariable(name, value)
		}
		m.Know(config["url"]) // of a webhook, which is all it takes to post there
	}
	targets, err := s.Store.ListBackupTargets(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		password, err := s.Box.Open(jobs.TargetLabel(t.Name, "password"), t.PasswordEnc)
		if err != nil {
			return err
		}
		m.Know(string(password))
		var env []ops.Env
		if len(t.EnvEnc) > 0 {
			if err := s.Box.OpenJSON(jobs.TargetLabel(t.Name, "env"), t.EnvEnc, &env); err != nil {
				return err
			}
		}
		for _, e := range env {
			m.KnowVariable(e.Name, e.Value)
		}
	}
	others, err := jobs.ServerSecrets(ctx, s.deps())
	for _, secret := range others {
		m.Know(secret)
	}
	return errors.Join(err, s.knowBackups(ctx, targets, m), s.knowAccounts(ctx, m))
}

func knowCloud(account ops.CloudAccount, m *redact.Masker) error {
	var token map[string]any
	if err := json.Unmarshal([]byte(account.Token), &token); err != nil {
		return errors.New("read the token of a sign-in at Google or Microsoft")
	}
	for _, name := range []string{"access_token", "refresh_token"} {
		value, _ := token[name].(string)
		m.Know(value)
	}
	m.Know(account.ClientSecret)
	return nil
}

// knowBackups adds the sign-ins at Google and Microsoft, also of drives, and the passwords of ZIP files.
func (s *Server) knowBackups(ctx context.Context, targets []db.BackupTarget, m *redact.Masker) error {
	for _, t := range targets {
		place, err := jobs.OpenTarget(s.Box, t)
		if err != nil {
			return err
		}
		for _, account := range place.Cloud {
			if err := knowCloud(account, m); err != nil {
				return err
			}
		}
	}
	drives, err := jobs.AllDrives(ctx, s.Store.Queries)
	if err != nil {
		return err
	}
	for _, d := range drives {
		account, err := jobs.OpenDrive(s.Box, d)
		if err != nil {
			return err
		}
		if err := knowCloud(account, m); err != nil {
			return err
		}
	}
	plans, err := s.Store.ListBackupPlans(ctx)
	if err != nil {
		return err
	}
	for _, p := range plans {
		password, err := jobs.ZipPassword(s.Box, p)
		if err != nil {
			return err
		}
		m.Know(password)
	}
	files, err := s.Store.ListAllBackupFiles(ctx)
	if err != nil {
		return err
	}
	for _, f := range files {
		password, err := jobs.FilePassword(s.Box, f)
		if err != nil {
			return err
		}
		m.Know(password)
	}
	return nil
}

func (s *Server) knowAccounts(ctx context.Context, m *redact.Masker) error {
	accounts, err := s.Store.ListDNSAccounts(ctx)
	if err != nil {
		return err
	}
	for _, a := range accounts {
		credentials := map[string]string{}
		if err := s.Box.OpenJSON(jobs.DNSAccountLabel(a.Name), a.CredentialsEnc, &credentials); err != nil {
			return err
		}
		for name, value := range credentials {
			if name != "endpoint" { // the only one that is no secret
				m.Know(value)
			}
		}
	}
	config, err := jobs.LoadAIConfig(ctx, s.Store)
	if err != nil {
		return err
	}
	for _, p := range config.Providers {
		key, err := p.OpenKey(s.Box)
		if err != nil {
			return err
		}
		m.Know(key)
	}
	return nil
}
