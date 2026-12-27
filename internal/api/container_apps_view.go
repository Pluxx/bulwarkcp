package api

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/siteconf"
	"bulwarkcp/internal/store/db"
)

const appHealthTimeout = 2 * time.Second

func appOut(row db.ListAppsRow) (apigen.App, error) {
	site, err := siteconf.Parse(db.Site{Config: row.SiteConfig})
	out := apigen.App{
		SiteID: row.SiteID, StackID: row.StackID, Name: row.Name, Source: apigen.AppSource(fromJSON[apigen.AppConfig](row.Config).Source), Version: shortVersion(row.Image, row.CommitID),
		State: appState(row), Release: int(row.Release), LastError: some(row.LastError),
	}
	if len(site.Domains) > 0 {
		out.Domain = site.Domains[0]
	}
	return out, err
}

func appState(row db.ListAppsRow) apigen.AppState {
	switch {
	case row.Working != 0:
		return apigen.AppStateWorking
	case row.StackState == jobs.StackFailed:
		return apigen.AppStateFailed
	case row.Release == 0:
		return apigen.AppStateNew
	case row.SiteState == "trashed", row.SiteState == "suspended", row.StackState == jobs.StackStopped:
		return apigen.AppStateStopped
	case row.StackState == jobs.StackActive:
		return apigen.AppStateActive
	}
	return apigen.AppStateWorking
}

// shortVersion is the commit of a build, or the tag of an image.
func shortVersion(image, commit string) string {
	if commit != "" {
		return commit[:min(8, len(commit))]
	}
	name, digest, _ := strings.Cut(image, "@")
	if _, tag, found := strings.Cut(name[strings.LastIndex(name, "/")+1:], ":"); found {
		return tag
	}
	digest = strings.TrimPrefix(digest, "sha256:")
	return digest[:min(12, len(digest))]
}

func (s *Server) ListApps(ctx context.Context, _ apigen.ListAppsRequestObject) (apigen.ListAppsResponseObject, error) {
	rows, err := s.Store.ListApps(ctx, nil)
	if err != nil {
		return nil, err
	}
	out := apigen.ListApps200JSONResponse{}
	for _, row := range rows {
		app, err := appOut(row)
		if err != nil {
			return nil, err
		}
		out = append(out, app)
	}
	return out, nil
}

func (s *Server) GetApp(ctx context.Context, in apigen.GetAppRequestObject) (apigen.GetAppResponseObject, error) {
	site, app, err := s.app(ctx, s.Store.Queries, in.SiteID)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListApps(ctx, &site.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 { // deleted meanwhile
		return nil, errNotFound
	}
	releases, err := s.Store.ListAppReleases(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	config := fromJSON[apigen.AppConfig](app.Config)
	out := apigen.AppDetails{Config: config, Pauses: jobs.PausesApp(config), Containers: []apigen.Container{}, Env: []string{}, Deletes: []string{}}
	if out.App, err = appOut(rows[0]); err != nil {
		return nil, err
	}
	out.Releases = mapAll(releases, func(r db.AppRelease) apigen.AppRelease { return s.releaseOut(ctx, r) })
	if unrestricted(ctx) {
		if err := s.appSecretsOf(ctx, &out, site, app); err != nil {
			return nil, err
		}
	} else {
		out.Config = publicConfig(config)
	}
	if app.Release > 0 {
		s.appNow(ctx, &out, site, app)
	}
	return apigen.GetApp200JSONResponse(out), nil
}

func (s *Server) releaseOut(ctx context.Context, r db.AppRelease) apigen.AppRelease {
	out := apigen.AppRelease{
		Number: int(r.Number), State: apigen.AppReleaseState(r.State), Image: r.Image, Digest: r.Digest, ImageID: r.ImageID, Commit: r.CommitID, Size: r.Size,
		HasDump: r.DumpSize > 0, Error: r.Error, Actor: r.Actor, CreatedAt: r.CreatedAt, LiveAt: r.LiveAt,
	}
	if p := who(ctx); p.Customer != nil && r.Actor != "webhook" && r.Actor != "system" && r.Actor != from(ctx).actor() {
		out.Actor = "Administrator"
	}
	return out
}

// publicConfig is what people without the rights of an administrator see: sources, commands, volumes and accounts are none of their business.
func publicConfig(c apigen.AppConfig) apigen.AppConfig {
	return apigen.AppConfig{
		Source: c.Source, Image: c.Image, Port: c.Port, HealthPath: c.HealthPath, Limits: c.Limits, Build: c.Build, Database: c.Database, ReadOnly: c.ReadOnly, UploadMb: c.UploadMb, Streaming: c.Streaming,
		Volumes: []apigen.AppVolume{}, Commands: apigen.AppCommands{Start: []string{}, Migrate: []string{}, Backup: []string{}, Restore: []string{}},
	}
}

// appSecretsOf adds the names of variables, and what would be lost with the app.
func (s *Server) appSecretsOf(ctx context.Context, out *apigen.AppDetails, site db.Site, app db.App) error {
	env, err := jobs.OpenAppEnv(s.Box, site.ID, app.EnvEnc)
	if err != nil {
		return err
	}
	out.Env = mapAll(env, func(e ops.Env) string { return e.Name })
	out.RegistryPasswordSet = len(app.RegistryEnc) > 0
	c, err := siteconf.Parse(site)
	if err != nil {
		return err
	}
	out.Deletes = append(out.Deletes, "The site "+site.Name+" with "+strings.Join(slices.Concat(c.Domains, c.RedirectDomains), ", "))
	if out.Config.Database || app.DatabaseReady != 0 || app.DatabaseDoomed != 0 {
		out.Deletes = append(out.Deletes, "The PostgreSQL database with all data and its saved copies")
	}
	for _, volume := range out.Config.Volumes {
		out.Deletes = append(out.Deletes, fmt.Sprintf("The volume %s (%s)", volume.Name, volume.Path))
	}
	known, err := jobs.AppVolumes(ctx, s.Store.Queries, site.ID)
	if err != nil {
		return err
	}
	for _, name := range known {
		if !slices.ContainsFunc(out.Config.Volumes, func(v apigen.AppVolume) bool { return v.Name == name }) {
			out.Deletes = append(out.Deletes, "The volume "+name+", which is no longer in the settings but still has its data")
		}
	}
	out.Deletes = append(out.Deletes, "All releases with their images", "The variables and passwords of the app")
	return nil
}

// appNow asks the server. What is stored is still worth showing when it can't answer.
func (s *Server) appNow(ctx context.Context, out *apigen.AppDetails, site db.Site, app db.App) {
	limited, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	status, err := s.Agent.StackStatus(limited, ops.StackStatusIn{Name: site.Name})
	if err != nil {
		s.Log.Warn("status of an app", "app", site.Name, "error", err)
		return
	}
	out.Memory = new(status.Memory)
	out.Containers = append(out.Containers, mapAll(status.Containers, func(c ops.Container) apigen.Container {
		return apigen.Container{ID: c.ID, Name: c.Name, Image: c.Image, State: c.State, Status: c.Status}
	})...)
	if site.State == "trashed" || isSuspended(site) {
		return
	}
	stack, err := s.Store.GetStack(ctx, app.StackID)
	if err != nil || stack.State != jobs.StackActive {
		return
	}
	ports := jobs.StackPorts(stack.Ports)
	if int(app.Slot) >= len(ports) {
		return
	}
	asked, stop := context.WithTimeout(ctx, appHealthTimeout)
	defer stop()
	out.Healthy = new(jobs.AppHealthy(asked, site, ports[app.Slot].Port, out.Config.HealthPath) == nil)
}

// GetAppLogs shows either the app, in both of its slots, or its database.
func (s *Server) GetAppLogs(ctx context.Context, in apigen.GetAppLogsRequestObject) (apigen.GetAppLogsResponseObject, error) {
	site, app, err := s.app(ctx, s.Store.Queries, in.SiteID)
	if err != nil {
		return nil, err
	}
	lines, search := cmp.Or(deref(in.Params.Lines), defaultLogLines), deref(in.Params.Search)
	services := []string{jobs.AppService(0), jobs.AppService(1)}
	switch {
	case lines < 1 || lines > maxLogLines:
		return nil, badInput("lines", "Ask for 1 to %d lines.", maxLogLines)
	case search != "" && validate.SearchText(search) != nil:
		return nil, badInput("search", "Search for 1 to 200 characters in one line.")
	case in.Params.Service == apigen.GetAppLogsParamsServiceDatabase:
		services = []string{jobs.AppDatabase}
	case in.Params.Service != apigen.GetAppLogsParamsServiceApp:
		return nil, badInput("service", "Choose the app or its database.")
	}
	stack, err := s.Store.GetStack(ctx, app.StackID)
	if err != nil {
		return nil, err
	}
	if app.Release == 0 && stack.State != jobs.StackFailed || site.State == "trashed" {
		return nil, problem(http.StatusConflict, "not_started", "This app has no log yet.")
	}
	scrub, err := jobs.AppScrubber(ctx, s.Store.Queries, s.Box, app)
	if err != nil {
		return nil, err
	}
	out, err := s.Agent.StackLogs(ctx, ops.StackLogsIn{Name: site.Name, Lines: maxLogLines}) // the search is up to foundIn
	if err != nil {
		return nil, err
	}
	shown := []string{}
	for _, line := range out.Lines {
		if service, text, ok := logLine(line); ok && slices.Contains(services, service) {
			if text = scrub(text); foundIn(text, search) {
				shown = append(shown, text)
			}
		}
	}
	return apigen.GetAppLogs200JSONResponse{Lines: shown[max(0, len(shown)-lines):], Cut: some(search == "" && len(out.Lines) >= maxLogLines && len(shown) < lines)}, nil
}

// logLine splits "app-a-1  | text".
func logLine(line string) (service, text string, ok bool) {
	name, text, ok := strings.Cut(line, "| ")
	if !ok {
		name, ok = strings.CutSuffix(strings.TrimRight(line, " "), "|") // an empty line
	}
	return strings.TrimSuffix(strings.TrimSpace(name), "-1"), text, ok
}

// foundIn looks at the text without its secrets, or a search would tell them letter by letter.
func foundIn(text, search string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(search))
}
