package server

import (
	"bytes"
	"context"
	"os"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/render"
)

func init() {
	Helpers["wordpress-updates"] = func([]string) error {
		return serviceJob(func(ctx context.Context, in siteops.WordPressUpdatesIn) error {
			root, err := os.OpenRoot(siteops.AppDir(in.Site))
			if err != nil {
				return answer(nil, err)
			}
			defer root.Close()
			reply, err := siteops.WordPressUpdates(ctx, root, in)
			return answer(reply, err)
		})
	}
}

// SiteWordpressUpdates works like a scheduled command of the site: in its sandbox and with its variables. So it can also
// update a site whose code is locked.
func (a *Agent) SiteWordpressUpdates(ctx context.Context, in ops.SiteWordpressUpdatesIn) (out ops.SiteWordpressUpdatesOut, err error) {
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := notSuspended(in.Name); err != nil {
		return out, err
	}
	site, err := readSite(in.Name)
	if err != nil {
		return out, err
	}
	if site.Kind != "php" {
		return out, proto.Errorf("invalid", "WordPress needs a PHP site")
	}
	domain, err := render.SiteInput{Site: site}.MainDomain()
	if err != nil {
		return out, proto.Errorf("invalid", "WordPress needs a domain without *")
	}
	job := siteops.WordPressUpdatesIn{
		Site: site.Name, Docroot: site.Docroot, PHP: phpProgram(site), Host: domain, HTTPS: site.Certificate != "", Step: "check",
	}
	if in.Install == "none" {
		reply, err := runWordPressUpdates(ctx, job)
		return ops.SiteWordpressUpdatesOut{Version: reply.Version, Updates: reply.Updates}, err
	}
	before, err := runWordPressUpdates(ctx, job)
	if err != nil {
		return out, err
	}
	progress(ctx, "Installing the updates of WordPress")
	job.Step = in.Install
	done, err := runWordPressUpdates(ctx, job)
	if err != nil {
		return out, err
	}
	if err := filesChanged(ctx, in.Name); err != nil {
		return out, err
	}
	job.Step = "finish"
	after, err := runWordPressUpdates(ctx, job)
	if err != nil { // the site itself can't load WordPress either
		return ops.SiteWordpressUpdatesOut{Version: before.Version, Updates: before.Updates, Failed: done.Failed, Broken: true}, nil
	}
	return ops.SiteWordpressUpdatesOut{Version: after.Version, Updates: after.Updates, Failed: done.Failed, Broken: after.Broken && !before.Broken}, nil
}

func runWordPressUpdates(ctx context.Context, job siteops.WordPressUpdatesIn) (reply siteops.WordPressReply, err error) {
	out := &boundedBuffer{max: proto.MaxFrame}
	props := append(siteops.Sandbox(job.Site), "RuntimeMaxSec=900", siteops.EnvironmentFile(job.Site))
	if err := runService(ctx, "wordpress-updates", job, out, nil, props); err != nil {
		return reply, err
	}
	err = readAnswer(bytes.TrimSpace(out.Bytes()), &reply)
	return reply.Clean(), err
}
