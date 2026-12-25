package server

import (
	"context"
	"errors"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
)

// These files switch a protocol off for all sites. They stay across updates of the panel and of nginx.
const (
	http2Off = configDir + "/nginx/http2.off"
	http3Off = configDir + "/nginx/http3.off"
)

// NginxProtocols is for the days in which a hole in HTTP/2 or HTTP/3 is known and no update is there yet.
func (a *Agent) NginxProtocols(ctx context.Context, in ops.NginxProtocolsIn) (out ops.NginxProtocolsOut, err error) {
	unlock, err := a.locks.lock(ctx, nginxLock)
	if err != nil {
		return out, err
	}
	defer unlock()
	var tx fsx.Txn
	restarted := false
	defer func() {
		if err == nil {
			return
		}
		if err = errors.Join(err, tx.Rollback()); restarted { // nginx is down now
			undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
			defer cancel()
			err = errors.Join(err, activateNginx(undo, true))
		}
	}()
	for path, on := range map[string]bool{http2Off: in.Http2, http3Off: in.HTTP3} {
		if on {
			_, err = tx.Remove(path)
		} else {
			_, err = tx.Write(path, nil, 0o644, 0)
		}
		if err != nil {
			return out, err
		}
	}
	files, err := listeningFiles(ctx)
	if err != nil {
		return out, err
	}
	for _, f := range files {
		if _, err := tx.Write(f.Path, []byte(f.Content), f.Mode, 0); err != nil {
			return out, err
		}
	}
	// A restart, because old workers would serve open connections for a long time.
	if err := testNginx(ctx, ""); err != nil {
		return out, err
	}
	restarted = true
	if err := loadNginx(ctx, true); err != nil {
		return out, err
	}
	tx.Commit()
	return out, nil
}

// listeningFiles renders all configs that name a protocol, from the saved state of the panel and the sites.
func listeningFiles(ctx context.Context) ([]render.File, error) {
	server, err := nginxServer(ctx)
	if err != nil {
		return nil, err
	}
	shared, err := render.SetupFiles(server)
	if err != nil {
		return nil, err
	}
	files := shared[:1] // the others don't listen
	panel, err := panelState()
	if err != nil {
		return nil, err
	}
	if panel.Hostname != "" {
		f, err := render.Panel(panel, server, exists(render.LDBVhost))
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	sites, err := otherSites("")
	if err != nil {
		return nil, err
	}
	for _, site := range sites {
		f, err := render.Vhost(render.SiteInput{Site: site, Server: server})
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}
