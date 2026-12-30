package siteops

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

// What all consoles of a workspace share. root is its home folder. The workspace can read and change all of it: a variable is as open
// to its agents as a deploy key.

const (
	variables       = ".variables" // a file for each, see packaging/coding/console
	instructions    = "AGENTS.md"
	maxInstructions = 20_000 // as in validate.LongText
)

// instructionLinks is where the tools look for instructions that count in every project.
var instructionLinks = map[string]string{
	"claude-code": ".claude/CLAUDE.md", "codex": ".codex/AGENTS.md", "opencode": ".config/opencode/AGENTS.md",
	"antigravity": ".gemini/AGENTS.md", "mistral-vibe": ".vibe/AGENTS.md", "pi": ".pi/agent/AGENTS.md",
}

func ListVariables(_ context.Context, root *os.Root, _ ops.CodingVariableListIn) (out ops.CodingVariableListOut, err error) {
	out.Names = []string{}
	d, err := openDir(root, variables)
	if isMissing(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer d.Close()
	entries, err := d.ReadDir(maxEntries)
	if err != nil && !errors.Is(err, io.EOF) {
		return out, err
	}
	for _, e := range entries {
		if e.Type().IsRegular() && validate.ConsoleVariable(e.Name()) == nil {
			out.Names = append(out.Names, e.Name())
		}
	}
	slices.Sort(out.Names)
	return out, nil
}

func SetVariable(_ context.Context, root *os.Root, in ops.CodingVariableSetIn) (struct{}, error) {
	if err := root.Mkdir(variables, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return struct{}{}, err
	}
	return struct{}{}, replaceFile(root, path.Join(variables, in.Name), in.Value)
}

func DeleteVariable(_ context.Context, root *os.Root, in ops.CodingVariableDeleteIn) (struct{}, error) {
	return struct{}{}, removeFile(root, path.Join(variables, in.Name))
}

// ReadInstructions also names the tools that have instructions of their own, which stay.
func ReadInstructions(_ context.Context, root *os.Root, _ ops.CodingInstructionsIn) (out ops.CodingInstructionsOut, err error) {
	out.Own = []string{}
	for tool, link := range instructionLinks {
		if _, err := root.Lstat(link); err == nil && !linksToInstructions(root, link) {
			out.Own = append(out.Own, tool)
		}
	}
	slices.Sort(out.Own)
	f, _, err := openFile(root, instructions)
	if isMissing(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxInstructions+1))
	if len(data) > maxInstructions { // saving a part would lose the rest
		return out, proto.Errorf("conflict", "the file AGENTS.md in the home folder of the workspace is too long to edit here. Use a console")
	}
	out.Text = string(data)
	return out, err
}

func WriteInstructions(_ context.Context, root *os.Root, in ops.CodingInstructionsSetIn) (struct{}, error) {
	if in.Text == "" {
		problems := []error{removeFile(root, instructions)}
		for _, link := range instructionLinks {
			if linksToInstructions(root, link) {
				problems = append(problems, removeFile(root, link))
			}
		}
		return struct{}{}, errors.Join(problems...)
	}
	if err := replaceFile(root, instructions, in.Text); err != nil {
		return struct{}{}, err
	}
	var problems []error
	for _, link := range instructionLinks {
		if err := root.MkdirAll(path.Dir(link), 0o700); err != nil {
			problems = append(problems, err)
			continue
		}
		if err := root.Symlink(linkTarget(link), link); err != nil && !errors.Is(err, fs.ErrExist) {
			problems = append(problems, err)
		}
	}
	return struct{}{}, errors.Join(problems...)
}

func linksToInstructions(root *os.Root, link string) bool {
	target, err := root.Readlink(link)
	return err == nil && target == linkTarget(link)
}

func linkTarget(link string) string {
	up := instructions
	for folder := path.Dir(link); folder != "."; folder = path.Dir(folder) {
		up = "../" + up
	}
	return up
}

func replaceFile(root *os.Root, name, text string) error {
	if err := removeFile(root, name+".new"); err != nil {
		return err
	}
	if err := newKeyFile(root, name+".new", []byte(text), 0o600); err != nil {
		return err
	}
	if err := root.Rename(name+".new", name); err != nil {
		return errors.Join(err, removeFile(root, name+".new"))
	}
	return nil
}

func removeFile(root *os.Root, name string) error {
	if err := root.Remove(name); err != nil && !isMissing(err) {
		return err
	}
	return nil
}
