package siteops

import (
	"context"
	"os"
	"path"

	"bulwarkcp/internal/agent/ops"
)

// eachName runs do for every name of a folder and tells what happened to each: one failure does not stop the others.
func eachName(ctx context.Context, names []string, do func(name string) error) ([]ops.FileResult, error) {
	results := []ops.FileResult{}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		result := ops.FileResult{Name: name}
		if err := do(name); err != nil {
			result.Error = printable(err.Error())
		}
		results = append(results, result)
	}
	return results, nil
}

// MoveMany never replaces anything: what exists already is reported.
func MoveMany(ctx context.Context, root *os.Root, in ops.FileMoveManyIn) (out ops.FileMoveManyOut, err error) {
	from, err := resolve(root, in.Folder)
	if err != nil {
		return out, err
	}
	to, err := resolve(root, in.To)
	if err != nil {
		return out, err
	}
	d, err := openDir(root, to)
	if err != nil {
		return out, err
	}
	d.Close()
	out.Results, err = eachName(ctx, in.Names, func(name string) error {
		return renameNew(root, path.Join(from, name), path.Join(to, name))
	})
	return out, err
}
