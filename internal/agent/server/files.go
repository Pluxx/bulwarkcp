package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
)

// Every file operation runs in a process of the site user, see files_helper.go.

// These two work in the backups folder of a site instead of its app folder.
const opDumps, opDumpRead = "dumps", "dump-read"

func init() {
	fileOps["list"] = fileOp(siteops.List)
	fileOps["read"] = fileOp(siteops.Read)
	fileOps["write"] = fileOp(siteops.Write)
	fileOps["mkdir"] = fileOp(siteops.Mkdir)
	fileOps["rename"] = fileOp(siteops.Rename)
	fileOps["delete"] = fileOp(siteops.Delete)
	fileOps["move-many"] = fileOp(siteops.MoveMany)
	fileOps["remove-many"] = fileOp(siteops.RemoveMany)
	fileOps["trash-list"] = fileOp(siteops.TrashList)
	fileOps["trash-restore"] = fileOp(siteops.TrashRestore)
	fileOps["trash-drop"] = fileOp(siteops.TrashDrop)
	fileOps["chmod"] = fileOp(siteops.Chmod)
	fileOps["search"] = fileOp(siteops.Search)
	fileOps["archive"] = fileOp(siteops.Archive)
	fileOps["extract"] = fileOp(siteops.Extract)
	fileOps[opDumps] = fileOp(siteops.Dumps)
	fileOps[opDumpRead] = fileOp(siteops.ReadDump)
}

func (a *Agent) FileList(ctx context.Context, in ops.FileListIn) (ops.FileListOut, error) {
	return asSite[ops.FileListOut](ctx, in.Site, "list", in)
}

func (a *Agent) FileRead(ctx context.Context, in ops.FileReadIn) (ops.FileReadOut, error) {
	return asSite[ops.FileReadOut](ctx, in.Site, "read", in)
}

func (a *Agent) FileWrite(ctx context.Context, in ops.FileWriteIn) (ops.FileWriteOut, error) {
	if _, err := siteUserOf(in.Site); err != nil {
		return ops.FileWriteOut{}, err
	}
	unlock, err := a.locks.lock(ctx, "file.write:"+in.Site)
	if err != nil {
		return ops.FileWriteOut{}, err
	}
	defer unlock()
	if in.Final {
		defer a.fileChanged(ctx, in.Site)
	}
	return asSite[ops.FileWriteOut](ctx, in.Site, "write", in)
}

func (a *Agent) FileMkdir(ctx context.Context, in ops.FileMkdirIn) (ops.FileMkdirOut, error) {
	return asSite[ops.FileMkdirOut](ctx, in.Site, "mkdir", in)
}

func (a *Agent) FileRename(ctx context.Context, in ops.FileRenameIn) (ops.FileRenameOut, error) {
	defer a.fileChanged(ctx, in.Site)
	return asSite[ops.FileRenameOut](ctx, in.Site, "rename", in)
}

func (a *Agent) FileDelete(ctx context.Context, in ops.FileDeleteIn) (ops.FileDeleteOut, error) {
	defer a.fileChanged(ctx, in.Site)
	return asSite[ops.FileDeleteOut](ctx, in.Site, "delete", in)
}

func (a *Agent) FileMoveMany(ctx context.Context, in ops.FileMoveManyIn) (ops.FileMoveManyOut, error) {
	defer a.fileChanged(ctx, in.Site)
	return asSite[ops.FileMoveManyOut](ctx, in.Site, "move-many", in)
}

func (a *Agent) FileRemoveMany(ctx context.Context, in ops.FileRemoveManyIn) (ops.FileRemoveManyOut, error) {
	if !in.Permanent {
		if err := makeTrash(in.Site); err != nil {
			return ops.FileRemoveManyOut{}, err
		}
	}
	defer a.fileChanged(ctx, in.Site)
	return asSite[ops.FileRemoveManyOut](ctx, in.Site, "remove-many", in)
}

// makeTrash creates the trash of a site next to its app folder. The parent belongs to root, so the site cannot put a link there.
func makeTrash(site string) error {
	if name, ok := strings.CutPrefix(site, validate.WorkspaceMark); ok {
		w, err := findWorkspace(name)
		if err != nil {
			return err
		}
		return ensureFolder(siteops.TrashDir(site), 0o700, w.uid, w.gid)
	}
	account, err := lookupSite(site)
	if err != nil {
		return proto.Errorf("not_found", "there is no site %s", site)
	}
	return ensureFolder(siteops.TrashDir(site), 0o700, account.uid, account.gid)
}

func (a *Agent) FileTrashList(ctx context.Context, in ops.FileTrashListIn) (ops.FileTrashListOut, error) {
	return asSite[ops.FileTrashListOut](ctx, in.Site, "trash-list", in)
}

func (a *Agent) FileTrashRestore(ctx context.Context, in ops.FileTrashRestoreIn) (ops.FileTrashRestoreOut, error) {
	defer a.fileChanged(ctx, in.Site)
	return asSite[ops.FileTrashRestoreOut](ctx, in.Site, "trash-restore", in)
}

// FileTrashDrop starts no process for a site that never had a trash: the panel asks every site once in a while.
func (a *Agent) FileTrashDrop(ctx context.Context, in ops.FileTrashDropIn) (ops.FileTrashDropOut, error) {
	if _, err := os.Lstat(siteops.TrashDir(in.Site)); errors.Is(err, fs.ErrNotExist) {
		return ops.FileTrashDropOut{}, nil
	}
	return asSite[ops.FileTrashDropOut](ctx, in.Site, "trash-drop", in)
}

func (a *Agent) FileChmod(ctx context.Context, in ops.FileChmodIn) (ops.FileChmodOut, error) {
	defer a.fileChanged(ctx, in.Site)
	return asSite[ops.FileChmodOut](ctx, in.Site, "chmod", in)
}

func (a *Agent) FileSearch(ctx context.Context, in ops.FileSearchIn) (ops.FileSearchOut, error) {
	return asSite[ops.FileSearchOut](ctx, in.Site, "search", in)
}

func (a *Agent) FileArchive(ctx context.Context, in ops.FileArchiveIn) (ops.FileArchiveOut, error) {
	return asSite[ops.FileArchiveOut](ctx, in.Site, "archive", in)
}

func (a *Agent) FileExtract(ctx context.Context, in ops.FileExtractIn) (ops.FileExtractOut, error) {
	defer a.fileChanged(ctx, in.Site)
	return asSite[ops.FileExtractOut](ctx, in.Site, "extract", in)
}
