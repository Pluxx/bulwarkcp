package api

import (
	"cmp"
	"context"
	"net/url"
	"path"
	"strings"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/netguard"
)

// FetchFile only checks what can be told at once. The worker looks where the address leads, how large the file is and what room is left.
func (s *Server) FetchFile(ctx context.Context, in apigen.FetchFileRequestObject) (apigen.FetchFileResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	b := *in.Body
	u, err := url.Parse(strings.TrimSpace(b.URL))
	if err != nil {
		return nil, badInput("url", "Enter a full address that starts with https:// or http://.")
	}
	if err := netguard.CheckURL(u); err != nil {
		return nil, badInput("url", "%s", sentence(err))
	}
	folder := cmp.Or(b.Folder, ".")
	if err := relPath("folder", folder); err != nil {
		return nil, err
	}
	target := path.Join(folder, b.Name)
	if b.Name != "" {
		if strings.Contains(b.Name, "/") || b.Name == "." || b.Name == ".." || relPath("name", target) != nil {
			return nil, badInput("name", "Enter a file name without a folder.")
		}
	}
	// Never the address: it may hold a token.
	note(ctx, "host", u.Hostname())
	note(ctx, "path", target)
	if b.Name != "" && !b.Overwrite {
		if err := s.newFile(ctx, site.Name, target); err != nil {
			return nil, err
		}
	}
	ref, err := s.enqueue(ctx, jobs.Spec{
		Kind: jobs.FetchKind, Title: "Load a file from " + u.Hostname() + " into " + site.Name, Lock: jobs.FetchLock(who(ctx).User.ID), SiteID: &site.ID,
		Args: jobs.FetchArgs{SiteID: site.ID, URL: u.String(), Folder: folder, Name: b.Name, Overwrite: b.Overwrite},
	})
	if err != nil {
		return nil, err
	}
	return apigen.FetchFile202JSONResponse(ref), nil
}
