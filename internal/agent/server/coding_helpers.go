package server

import (
	"context"
	"encoding/json"
	"fmt"

	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/coding/ask"
)

const opHelpersSet = "helpers-set"

func init() { fileOps[opHelpersSet] = fileOp(siteops.WriteHelpers) }

// CodingHelpersSet writes the list that bcp-ask reads as root, and the skill as the workspace. Nobody can be asked without the list, so
// it comes last and goes first.
func (a *Agent) CodingHelpersSet(ctx context.Context, in ops.CodingHelpersSetIn) (out ops.CodingHelpersSetOut, err error) {
	list, err := helperList(in.Helpers)
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, codingLock) // or it could be deleted meanwhile
	if err != nil {
		return out, err
	}
	defer unlock()
	w, err := findWorkspace(in.Workspace)
	if err != nil {
		return out, err
	}
	file := w.dir + "/" + ask.ListName
	if len(in.Helpers) == 0 {
		var tx fsx.Txn
		if _, err := tx.Remove(file); err != nil {
			return out, fmt.Errorf("remove the list of helpers: %w", err)
		}
		tx.Commit()
	}
	if _, err := asSite[struct{}](ctx, validate.WorkspaceMark+w.name, opHelpersSet, in); err != nil {
		return out, err
	}
	if len(in.Helpers) == 0 {
		return out, nil
	}
	if err := fsx.WriteFile(file, list, 0o640, w.gid); err != nil {
		return out, fmt.Errorf("write the list of helpers: %w", err)
	}
	return out, nil
}

func helperList(helpers []ops.CodingHelper) ([]byte, error) {
	list, seen := []ask.Helper{}, map[string]bool{}
	for _, h := range helpers {
		if tool, ok := coding.Find(h.Tool); !ok || !tool.Helper {
			return nil, proto.Errorf("invalid", "%s can't be asked by other agents", h.Tool)
		}
		if seen[h.Name] {
			return nil, proto.Errorf("invalid", "two helpers are called %s", h.Name)
		}
		if err := coding.HelperModel(h.Tool, h.Model); err != nil {
			return nil, proto.Errorf("invalid", "%v", err)
		}
		seen[h.Name] = true
		list = append(list, ask.Helper(h))
	}
	return json.MarshalIndent(list, "", "  ")
}
