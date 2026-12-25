package siteops

import (
	"cmp"
	"context"
	"os"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

const maxDumps = 500

func isDump(name string) bool {
	return strings.HasSuffix(name, ".sql") || strings.HasSuffix(name, ".sql.gz")
}

// Dumps lists the newest first. root is the backups folder.
func Dumps(ctx context.Context, root *os.Root, _ ops.DBDumpsIn) (out ops.DBDumpsOut, err error) {
	list, err := List(ctx, root, ops.FileListIn{Path: "."})
	if err != nil {
		return out, err
	}
	out.Entries = slices.DeleteFunc(list.Entries, func(e ops.FileEntry) bool { return e.Dir || e.Link || !isDump(e.Name) })
	slices.SortStableFunc(out.Entries, func(a, b ops.FileEntry) int { return cmp.Compare(b.Modified, a.Modified) })
	out.Truncated = list.Truncated || len(out.Entries) > maxDumps
	out.Entries = out.Entries[:min(len(out.Entries), maxDumps)]
	return out, nil
}

func ReadDump(ctx context.Context, root *os.Root, in ops.DBDumpReadIn) (out ops.DBDumpReadOut, err error) {
	if strings.Contains(in.Name, "/") || !isDump(in.Name) {
		return out, proto.Errorf("invalid", "%s is not a database dump", in.Name)
	}
	part, err := Read(ctx, root, ops.FileReadIn{Path: in.Name, Offset: in.Offset, Length: in.Length})
	return ops.DBDumpReadOut{Data: part.Data, Size: part.Size, ETag: part.ETag}, err
}
