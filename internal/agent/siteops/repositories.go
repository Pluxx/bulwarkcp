package siteops

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
)

const (
	maxRepositories = 100
	maxLooks        = 5000 // folders
	repositoryDepth = 3
)

// ListRepositories finds the folders of a workspace that Git manages. It doesn't look inside of them for more.
func ListRepositories(_ context.Context, root *os.Root, _ ops.CodingGitListIn) (out ops.CodingGitListOut, err error) {
	out.Folders = []string{}
	looks := 0
	var look func(folder string, depth int) error
	look = func(folder string, depth int) error {
		if looks++; looks > maxLooks || len(out.Folders) == maxRepositories {
			return nil
		}
		if _, err := root.Lstat(path.Join(folder, ".git")); err == nil {
			if validate.RelPath(folder) == nil {
				out.Folders = append(out.Folders, folder)
			}
			return nil
		}
		if depth == repositoryDepth {
			return nil
		}
		d, err := openDir(root, folder)
		if err != nil {
			return ignoreGone(err)
		}
		entries, err := d.ReadDir(maxEntries)
		if err := errors.Join(d.Close(), err); err != nil && !errors.Is(err, io.EOF) {
			return ignoreGone(err)
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == "node_modules" || e.Name() == "vendor" {
				continue
			}
			if err := look(path.Join(folder, e.Name()), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	err = look(".", 0)
	slices.Sort(out.Folders)
	return out, err
}

func ignoreGone(err error) error {
	if isMissing(err) || errors.Is(err, fs.ErrPermission) {
		return nil
	}
	return err
}

// WriteTask leaves the task of a console where its program looks for it, or takes an old one away. root is the home folder of the workspace.
func WriteTask(_ context.Context, root *os.Root, in ops.CodingConsoleStartIn) (struct{}, error) {
	if err := root.Mkdir(".consoles", 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return struct{}{}, err
	}
	name := TaskFile(in.ID)
	if err := root.Remove(name); err != nil && !isMissing(err) {
		return struct{}{}, err
	}
	if in.Task == "" {
		return struct{}{}, nil
	}
	return struct{}{}, newKeyFile(root, name, []byte(in.Task), 0o600)
}
