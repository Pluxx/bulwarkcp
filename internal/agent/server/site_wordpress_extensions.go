package server

import (
	"context"
	"os"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/render"
)

func init() {
	Helpers["wordpress-extensions"] = func([]string) error {
		return serviceJob(func(ctx context.Context, in siteops.WordPressExtensionIn) error {
			root, err := os.OpenRoot(siteops.AppDir(in.Site))
			if err != nil {
				return answer(nil, err)
			}
			defer root.Close()
			reply, err := siteops.WordPressExtensions(ctx, root, in)
			return answer(reply, err)
		})
	}
}

// askWordPress needs the lock of the site. Like the updates, it also works when the code is locked for the website itself.
func askWordPress(ctx context.Context, in siteops.WordPressExtensionIn) (out ops.SiteWordpressExtensionsOut, err error) {
	if err := notSuspended(in.Site); err != nil {
		return out, err
	}
	site, err := readSite(in.Site)
	if err != nil {
		return out, err
	}
	if site.Kind != "php" {
		return out, proto.Errorf("invalid", "WordPress needs a PHP site")
	}
	if in.Host, err = (render.SiteInput{Site: site}).MainDomain(); err != nil {
		return out, proto.Errorf("invalid", "WordPress needs a domain without *")
	}
	in.Docroot, in.PHP, in.HTTPS = site.Docroot, phpProgram(site), site.Certificate != ""
	var reply siteops.WordPressExtensionsReply
	sandbox := siteops.Sandbox(in.Site)
	if in.Action == "list" { // starts code of the site, which has no reason to write
		sandbox = siteops.ReadingSandbox(in.Site)
	}
	props := append(sandbox, "RuntimeMaxSec=240", siteops.EnvironmentFile(in.Site))
	err = askService(ctx, "wordpress-extensions", in, &reply, nil, props)
	return reply.Clean(), err
}

func (a *Agent) SiteWordpressExtensions(ctx context.Context, in ops.SiteWordpressExtensionsIn) (out ops.SiteWordpressExtensionsOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	return askWordPress(ctx, siteops.WordPressExtensionIn{Site: in.Name, Action: "list"})
}

func (a *Agent) SiteWordpressExtension(ctx context.Context, in ops.SiteWordpressExtensionIn) (out ops.SiteWordpressExtensionOut, err error) {
	if in.Kind == "theme" && in.Action != "delete" {
		return out, proto.Errorf("invalid", "a theme can only be deleted here")
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if _, err := askWordPress(ctx, siteops.WordPressExtensionIn{Site: in.Name, Action: in.Action, Kind: in.Kind, Slug: in.Slug}); err != nil {
		return out, err
	}
	return out, filesChanged(ctx, in.Name) // also for the page cache
}
