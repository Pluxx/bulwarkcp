package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"bulwarkcp/internal/advisories"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/wordfence"
)

const wordPressExtensions = "site.wordpress_extensions"

// WordPressExtensionArgs: Action is look, activate, deactivate or delete.
type WordPressExtensionArgs struct {
	SiteID int64  `json:"site_id"`
	Action string `json:"action"`
	Kind   string `json:"kind"`
	Slug   string `json:"slug"`
}

func WordPressExtensionSpec(site db.Site, a WordPressExtensionArgs) Spec {
	a.SiteID = site.ID
	title := fmt.Sprintf("List the plugins and themes: %s", site.Name)
	switch {
	case a.Action == "activate":
		title = fmt.Sprintf("Switch the plugin %s on: %s", a.Slug, site.Name)
	case a.Action == "deactivate":
		title = fmt.Sprintf("Switch the plugin %s off: %s", a.Slug, site.Name)
	case a.Action == "delete" && a.Kind == "theme":
		title = fmt.Sprintf("Delete the theme %s: %s", a.Slug, site.Name)
	case a.Action == "delete":
		title = fmt.Sprintf("Delete the plugin %s: %s", a.Slug, site.Name)
	}
	return Spec{Kind: wordPressExtensions, Title: title, Lock: SiteLock(site.ID), SiteID: &site.ID, Args: a}
}

func changeWordPressExtension(ctx context.Context, r *Run, a WordPressExtensionArgs) error {
	site, err := onlineSite(ctx, r, a.SiteID)
	if err != nil {
		return err
	}
	if a.Action == "activate" {
		err = activatePlugin(ctx, r, site, a)
	} else if a.Action != "look" {
		_, err = r.Agent.SiteWordpressExtension(ctx, ops.SiteWordpressExtensionIn{Name: site.Name, Kind: a.Kind, Slug: a.Slug, Action: a.Action})
	}
	if err != nil {
		return err
	}
	out, err := r.Agent.SiteWordpressExtensions(ctx, ops.SiteWordpressExtensionsIn{Name: site.Name})
	if err != nil {
		return fmt.Errorf("list the plugins and themes: %w", err)
	}
	if site.App == "" { // brought along from another server
		if err := r.Store.SetSiteApp(ctx, db.SetSiteAppParams{App: "wordpress", ID: site.ID}); err != nil {
			return err
		}
	}
	return saveExtensions(ctx, r.Deps, site, out)
}

// activatePlugin switches a plugin off again when the site only stops working with it.
func activatePlugin(ctx context.Context, r *Run, site db.Site, a WordPressExtensionArgs) error {
	failedBefore := checkPage(ctx, r.Deps, site.ID, "")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	in := ops.SiteWordpressExtensionIn{Name: site.Name, Kind: a.Kind, Slug: a.Slug, Action: "activate"}
	if _, err := r.Agent.SiteWordpressExtension(ctx, in); err != nil {
		return err
	}
	if failedBefore != nil {
		r.Printf("The site didn't answer before either, so nobody can tell whether the plugin works: %v", failedBefore)
		return nil
	}
	err := errors.Join(checkPage(ctx, r.Deps, site.ID, ""), ctx.Err())
	if err == nil {
		return nil
	}
	back, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	in.Action = "deactivate"
	if _, undone := r.Agent.SiteWordpressExtension(back, in); undone != nil {
		return fmt.Errorf("the site doesn't work with this plugin (%w), and it could not be switched off again: %w", err, undone)
	}
	return fmt.Errorf("the site didn't work with this plugin, so it is off again: %w", err)
}

// saveExtensions also forgets the known holes of versions that are gone.
func saveExtensions(ctx context.Context, d *Deps, site db.Site, out ops.SiteWordpressExtensionsOut) error {
	raw, err := json.Marshal(append([]ops.WordPressExtension{}, out.Extensions...))
	if err != nil {
		return err
	}
	if err := d.Store.SetWordPressExtensions(ctx, db.SetWordPressExtensionsParams{SiteID: site.ID, Version: out.Version, Extensions: string(raw), ExtensionsAt: time.Now().Unix()}); err != nil {
		return err
	}
	if err := forgetSolvedHoles(ctx, d, site, out); err != nil {
		return err
	}
	return events.Publish(ctx, d.Store, events.Event{Type: "site", SiteID: &site.ID, Data: map[string]any{"id": site.ID}})
}

func forgetSolvedHoles(ctx context.Context, d *Deps, site db.Site, out ops.SiteWordpressExtensionsOut) error {
	row, err := d.Store.GetWordPress(ctx, site.ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && row.HolesAt == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	var holes []advisories.Hole
	if err := json.Unmarshal([]byte(row.Holes), &holes); err != nil {
		return err
	}
	installed := map[string]string{}
	for _, s := range wordPressSoftware(out) {
		installed[s.Name()] = s.Version
	}
	var left []advisories.Hole
	for _, h := range holes {
		version, ok := installed[h.Package]
		if !ok || version != h.Version && h.FixedIn != "" && wordfence.Compare(version, h.FixedIn) >= 0 {
			continue
		}
		h.Version = version // an update that doesn't close the hole
		left = append(left, h)
	}
	if slices.Equal(left, holes) {
		return nil
	}
	return saveWordPressHoles(ctx, d, site, left, row.HolesAt)
}

func init() { Handle(wordPressExtensions, changeWordPressExtension) }
