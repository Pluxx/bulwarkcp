package server

import (
	"context"
	"slices"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/coding"
)

// These work in the home folder of a workspace, see siteops/coding_setup.go.
const (
	opVariableList, opVariableSet, opVariableDelete = "variable-list", "variable-set", "variable-delete"
	opInstructions, opInstructionsSet               = "instructions", "instructions-set"
)

func init() {
	fileOps[opVariableList] = fileOp(siteops.ListVariables)
	fileOps[opVariableSet] = fileOp(siteops.SetVariable)
	fileOps[opVariableDelete] = fileOp(siteops.DeleteVariable)
	fileOps[opInstructions] = fileOp(siteops.ReadInstructions)
	fileOps[opInstructionsSet] = fileOp(siteops.WriteInstructions)
}

// inHome tells which operations get the home folder of a workspace instead of its "work" folder.
func inHome(op string) bool {
	return slices.Contains([]string{
		opKeyList, opKeyCreate, opKeyDelete, opConsoleTask, opVariableList, opVariableSet, opVariableDelete, opInstructions, opInstructionsSet, opHelpersSet,
	}, op)
}

// CodingVariableList checks the answer again: the helper ran as the user of the workspace.
func (a *Agent) CodingVariableList(ctx context.Context, in ops.CodingVariableListIn) (out ops.CodingVariableListOut, err error) {
	found, err := asSite[ops.CodingVariableListOut](ctx, validate.WorkspaceMark+in.Workspace, opVariableList, in)
	out.Names = slices.DeleteFunc(append([]string{}, found.Names...), func(name string) bool { return validate.ConsoleVariable(name) != nil })
	return out, err
}

func (a *Agent) CodingVariableSet(ctx context.Context, in ops.CodingVariableSetIn) (out ops.CodingVariableSetOut, err error) {
	_, err = asSite[struct{}](ctx, validate.WorkspaceMark+in.Workspace, opVariableSet, in)
	return out, err
}

func (a *Agent) CodingVariableDelete(ctx context.Context, in ops.CodingVariableDeleteIn) (out ops.CodingVariableDeleteOut, err error) {
	_, err = asSite[struct{}](ctx, validate.WorkspaceMark+in.Workspace, opVariableDelete, in)
	return out, err
}

func (a *Agent) CodingInstructions(ctx context.Context, in ops.CodingInstructionsIn) (out ops.CodingInstructionsOut, err error) {
	out, err = asSite[ops.CodingInstructionsOut](ctx, validate.WorkspaceMark+in.Workspace, opInstructions, in)
	out.Own = slices.DeleteFunc(append([]string{}, out.Own...), func(id string) bool { _, known := coding.Find(id); return !known })
	return out, err
}

func (a *Agent) CodingInstructionsSet(ctx context.Context, in ops.CodingInstructionsSetIn) (out ops.CodingInstructionsSetOut, err error) {
	_, err = asSite[struct{}](ctx, validate.WorkspaceMark+in.Workspace, opInstructionsSet, in)
	return out, err
}
