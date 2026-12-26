package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/render"
)

const panelStatePath = configDir + "/panel.json"

func certDir(name string) string { return configDir + "/certs/" + name }

func (a *Agent) CertInstall(ctx context.Context, in ops.CertInstallIn) (out ops.CertInstallOut, err error) {
	if err := validate.KeyPair(in.CertificatePEM, in.KeyPEM); err != nil {
		return out, proto.Errorf("invalid", "%v", err)
	}
	unlock, err := a.lockNginx(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	users, err := certUsers(in.Name)
	if err != nil {
		return out, err
	}
	dir := certDir(in.Name)
	if err := ensureFolder(dir, 0o700, 0, 0); err != nil {
		return out, err
	}
	var tx fsx.Txn
	_, err = tx.Write(dir+"/fullchain.pem", []byte(in.CertificatePEM), 0o600, 0)
	if err == nil {
		_, err = tx.Write(dir+"/key.pem", []byte(in.KeyPEM), 0o600, 0)
	}
	if err == nil && len(users) > 0 && tx.Dirty {
		err = activateNginx(ctx, false)
	}
	if err != nil {
		return out, errors.Join(err, tx.Rollback())
	}
	tx.Commit()
	return out, nil
}

// certUsers names what serves a certificate.
func certUsers(name string) ([]string, error) {
	sites, err := otherSites("")
	if err != nil {
		return nil, err
	}
	var users []string
	for _, s := range sites {
		if s.Certificate == name {
			users = append(users, "the site "+s.Name)
		}
	}
	panel, err := panelState()
	if err == nil && panel.Certificate == name {
		users = append(users, "the panel")
	}
	return users, err
}

func (a *Agent) CertDelete(ctx context.Context, in ops.CertDeleteIn) (out ops.CertDeleteOut, err error) {
	unlock, err := a.lockNginx(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	users, err := certUsers(in.Name)
	if err != nil {
		return out, err
	}
	if len(users) > 0 {
		return out, proto.Errorf("conflict", "the certificate is used by %s", users[0])
	}
	if _, err := os.Lstat(certDir(in.Name)); errors.Is(err, fs.ErrNotExist) {
		return out, proto.Errorf("not_found", "there is no certificate %s", in.Name)
	}
	return out, removeBelow(configDir+"/certs", in.Name)
}

func (a *Agent) PanelExpose(ctx context.Context, in ops.PanelExposeIn) (out ops.PanelExposeOut, err error) {
	unlock, err := a.lockNginx(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	sites, err := otherSites("")
	if err != nil {
		return out, err
	}
	for _, s := range sites {
		if err := checkConflicts(s, nil, in.Hostname); err != nil {
			return out, proto.Errorf("conflict", "the domain %s belongs to the site %s, or a wildcard of it covers the name", in.Hostname, s.Name)
		}
	}
	if !exists(certDir(in.Certificate) + "/key.pem") {
		return out, proto.Errorf("not_found", "there is no certificate %s", in.Certificate)
	}
	server, err := nginxServer(ctx)
	if err != nil {
		return out, err
	}
	file, err := render.Panel(in, server, exists(render.LDBVhost))
	if err != nil {
		return out, proto.Errorf("invalid", "%v", err)
	}
	unnamed, err := render.DefaultTLS(in)
	if err != nil {
		return out, err
	}
	state, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	return out, switchPanel(ctx, func(tx *fsx.Txn) error {
		if _, err := tx.Write(panelStatePath, state, 0o600, 0); err != nil {
			return err
		}
		if _, err := tx.Write(unnamed.Path, []byte(unnamed.Content), unnamed.Mode, 0); err != nil {
			return err
		}
		_, err := tx.Write(file.Path, []byte(file.Content), file.Mode, 0)
		return err
	})
}

func (a *Agent) PanelUnexpose(ctx context.Context, _ ops.PanelUnexposeIn) (out ops.PanelUnexposeOut, err error) {
	unlock, err := a.lockNginx(ctx)
	if err != nil {
		return out, err
	}
	defer unlock()
	unnamed, err := render.DefaultTLS(ops.PanelExposeIn{})
	if err != nil {
		return out, err
	}
	return out, switchPanel(ctx, func(tx *fsx.Txn) error {
		_, err1 := tx.Remove(render.PanelPath)
		_, err2 := tx.Remove(panelStatePath)
		_, err3 := tx.Write(unnamed.Path, []byte(unnamed.Content), unnamed.Mode, 0)
		return errors.Join(err1, err2, err3)
	})
}

func switchPanel(ctx context.Context, write func(*fsx.Txn) error) error {
	var tx fsx.Txn
	before := ldbListen()
	err := write(&tx)
	if err == nil && tx.Dirty {
		err = activateNginx(ctx, before != ldbListen())
	}
	if err == nil {
		tx.Commit()
		return nil
	}
	if !tx.Dirty {
		return err
	}
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	restart := before != ldbListen()
	return errors.Join(err, tx.Rollback(), loadNginx(undo, restart))
}

// ldbListen says where LDB's port is open.
func ldbListen() string {
	switch {
	case !exists(render.LDBVhost):
		return "closed"
	case exists(render.PanelPath):
		return "everywhere"
	}
	return "loopback"
}
