package api

import (
	"context"
	"errors"
	"slices"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/sftplink"
)

func (s *Server) GetSftpHostKey(ctx context.Context, in apigen.GetSftpHostKeyRequestObject) (apigen.GetSftpHostKeyResponseObject, error) {
	kind, err := checkRepository(in.Body.Repository)
	if err != nil {
		return nil, err
	}
	if kind != "sftp" {
		return nil, badInput("repository", "Enter an SFTP address.")
	}
	key, fingerprint, err := sftplink.New().HostKey(ctx, in.Body.Repository)
	if errors.Is(err, validate.ErrStorageIsHere) {
		return nil, badInput("repository", "%s", sentence(validate.ErrStorageIsHere))
	}
	if err != nil {
		return nil, badInput("repository", "No SFTP server answers at this address. Check the host and the port.")
	}
	return apigen.GetSftpHostKey200JSONResponse{HostKey: key, Fingerprint: fingerprint}, nil
}

// sftpEnv makes a key if there is no password. Only its public half ever leaves the panel.
func sftpEnv(env []ops.Env) (all []ops.Env, public string, err error) {
	value := func(name string) string {
		if i := slices.IndexFunc(env, func(e ops.Env) bool { return e.Name == name }); i >= 0 {
			return env[i].Value
		}
		return ""
	}
	if validate.SSHPublicKey(value(sftplink.HostKeyVar)) != nil {
		return nil, "", badInput("env", "Confirm the key of the server first.")
	}
	if value(sftplink.PasswordVar) != "" {
		return env, "", nil
	}
	seed, public, err := sftplink.NewKey()
	return append(env, ops.Env{Name: sftplink.KeyVar, Value: seed}), public, err
}
