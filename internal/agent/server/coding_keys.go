package server

import (
	"context"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
)

// These work in the home folder of a workspace instead of its "work" folder.
const opKeyList, opKeyCreate, opKeyDelete = "key-list", "key-create", "key-delete"

func init() {
	fileOps[opKeyList] = fileOp(siteops.ListKeys)
	fileOps[opKeyCreate] = fileOp(siteops.CreateKey)
	fileOps[opKeyDelete] = fileOp(siteops.DeleteKey)
}

// CodingKeyList checks the answer again: the helper ran as the user of the workspace.
func (a *Agent) CodingKeyList(ctx context.Context, in ops.CodingKeyListIn) (out ops.CodingKeyListOut, err error) {
	found, err := asSite[ops.CodingKeyListOut](ctx, validate.WorkspaceMark+in.Workspace, opKeyList, in)
	out.Keys = []ops.ProjectKey{}
	for _, k := range found.Keys {
		if line := siteops.PublicKeyLine(k.Public); line != "" && validate.ProjectKeyName(k.Name) == nil {
			out.Keys = append(out.Keys, ops.ProjectKey{Name: k.Name, Public: line})
		}
	}
	return out, err
}

func (a *Agent) CodingKeyCreate(ctx context.Context, in ops.CodingKeyCreateIn) (ops.CodingKeyCreateOut, error) {
	out, err := asSite[ops.CodingKeyCreateOut](ctx, validate.WorkspaceMark+in.Workspace, opKeyCreate, in)
	out.Public = siteops.PublicKeyLine(out.Public)
	return out, err
}

func (a *Agent) CodingKeyDelete(ctx context.Context, in ops.CodingKeyDeleteIn) (ops.CodingKeyDeleteOut, error) {
	_, err := asSite[struct{}](ctx, validate.WorkspaceMark+in.Workspace, opKeyDelete, in)
	return ops.CodingKeyDeleteOut{}, err
}
