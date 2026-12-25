package server

import (
	"context"
	"os"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

func init() {
	fileOps["backup-clean"] = fileOp(func(_ context.Context, _ *os.Root, in ops.BackupCleanIn) (ops.BackupCleanOut, error) {
		root, err := os.OpenRoot(sitePath(in.Site) + "/backups")
		if err != nil {
			return ops.BackupCleanOut{}, err
		}
		defer root.Close()
		return ops.BackupCleanOut{}, cleanBelow(root, in.Path)
	})
}

// cleanBelow is satisfied when the path is already gone, so a repeated job doesn't fail.
func cleanBelow(root *os.Root, name string) error {
	if name == "." {
		return proto.Errorf("invalid", "name a file or folder, not the whole backups folder")
	}
	return root.RemoveAll(name)
}

func (a *Agent) BackupClean(ctx context.Context, in ops.BackupCleanIn) (ops.BackupCleanOut, error) {
	return asSite[ops.BackupCleanOut](ctx, in.Site, "backup-clean", in)
}
