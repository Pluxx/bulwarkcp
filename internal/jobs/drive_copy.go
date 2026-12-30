package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const (
	DriveCopyKind = "drive.copy"

	maxDriveFiles = 10000 // and as many folders
	maxDriveDepth = 30

	driveBusyTries = 30
)

var (
	driveCopyLimit = 6 * time.Hour
	driveBusyWait  = 10 * time.Second

	errDriveLimit  = errors.New("the copy didn't finish within 6 hours. Copy the rest again")
	errDriveOff    = errors.New("cloud drives were switched off meanwhile")
	errDriveGone   = errors.New("the drive was disconnected meanwhile")
	errDriveSignIn = errors.New("the drive no longer accepts the sign-in. Connect it again")
	errDriveAccess = errors.New("you have no access to the destination any more")
	errDriveTarget = errors.New("the site or workspace was deleted or changed meanwhile")
	errDriveMany   = fmt.Errorf("there are more than %d files or folders. Choose fewer", maxDriveFiles)
	errDriveFull   = errors.New("the storage of the customer who has this site is full")
)

// DriveCopyArgs name the destination twice: Place is what it was called when the person chose it.
type DriveCopyArgs struct {
	DriveID     int64    `json:"drive_id,omitempty"`
	UserID      int64    `json:"user_id,omitempty"`
	SiteID      int64    `json:"site_id,omitempty"`
	WorkspaceID int64    `json:"workspace_id,omitempty"`
	Place       string   `json:"place,omitempty"` // a site, or a workspace with its mark
	Paths       []string `json:"paths,omitempty"`
	Folder      string   `json:"folder,omitempty"`
	Overwrite   bool     `json:"overwrite,omitempty"`
	Code        bool     `json:"code,omitempty"`
	// Target is the file that is being copied, noted for a worker that starts after this one was killed.
	Target string `json:"target,omitempty"`
}

// DriveCopyLock lets everybody copy one thing at a time.
func DriveCopyLock(userID int64) string { return fmt.Sprintf("drive-copy:%d", userID) }

type driveCopy struct {
	*Run
	args                            DriveCopyArgs
	named, taken                    map[string]bool // paths the person chose, and local paths that an entry got
	heldCode, heldExisting          int             // left out inside folders
	files, folders                  int
	copied, made, skipped, failures int
	bytes                           int64
	sizeBefore                      *int64          // of the site, as measured before the first file
	listed                          string          // the local folder that there is about
	there                           map[string]bool // nil: too many names to know them all
}

func copyFromDrive(ctx context.Context, r *Run, a DriveCopyArgs) error {
	ctx, cancel := context.WithTimeoutCause(ctx, driveCopyLimit, errDriveLimit)
	defer cancel()
	c := &driveCopy{Run: r, args: a, named: map[string]bool{}, taken: map[string]bool{}}
	for _, p := range a.Paths {
		c.named[p] = true
	}
	err := c.run(ctx)
	r.Result = c.summary()
	switch {
	case errors.Is(context.Cause(ctx), errDriveLimit):
		return errDriveLimit
	case err != nil:
		return err
	case c.failures > 0:
		return fmt.Errorf("%d entries could not be copied. The log says why", c.failures)
	case c.copied == 0 && c.made == 0:
		return errors.New("nothing was copied. The log says why")
	}
	return nil
}

func (c *driveCopy) summary() string {
	if c.heldCode+c.heldExisting == 0 {
		return fmt.Sprintf("%d copied, %d skipped, %d failed", c.copied, c.skipped, c.failures)
	}
	// The file manager reads these numbers, see leftOut in drives.ts.
	return fmt.Sprintf("%d copied, %d skipped, %d failed. Left out inside folders: %d that could run or give instructions, %d that exist already. To copy one, choose the file itself", c.copied, c.skipped, c.failures, c.heldCode, c.heldExisting)
}

// run lists the folder around each chosen path, because only that says whether it is a file or a folder.
func (c *driveCopy) run(ctx context.Context) error {
	chosen := map[string][]string{}
	for _, p := range outermost(c.args.Paths) {
		chosen[path.Dir(p)] = append(chosen[path.Dir(p)], path.Base(p))
	}
	for _, folder := range slices.Sorted(maps.Keys(chosen)) {
		entries, err := c.list(ctx, folder)
		if err != nil {
			if err := c.failed(ctx, "A folder of the drive", err); err != nil {
				return err
			}
			continue
		}
		for _, name := range chosen[folder] {
			i := slices.IndexFunc(entries, func(e ops.DriveEntry) bool { return e.Name == name })
			if i < 0 {
				c.failures++
				c.Printf("%s is not in the drive any more, or its name occurs twice", strconv.Quote(name))
				continue
			}
			if err := c.visit(ctx, entries[i], path.Join(folder, name), c.args.Folder, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

// outermost leaves out what another chosen path holds already.
func outermost(paths []string) []string {
	all := map[string]bool{}
	for _, p := range paths {
		all[p] = true
	}
	return slices.DeleteFunc(slices.Sorted(maps.Keys(all)), func(p string) bool {
		for up := path.Dir(p); up != "."; up = path.Dir(up) {
			if all[up] {
				return true
			}
		}
		return false
	})
}

// failed notes what didn't work and returns only what ends the whole job.
func (c *driveCopy) failed(ctx context.Context, what string, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case ops.ErrorCode(err) == "sign_in":
		return errDriveSignIn
	case slices.ContainsFunc([]error{errDriveOff, errDriveGone, errDriveSignIn, errDriveAccess, errDriveTarget, errDriveMany, errDriveFull, errFetchDisk}, func(end error) bool { return errors.Is(err, end) }):
		return err
	}
	c.failures++
	c.Printf("%s: %v", what, err)
	return nil
}

func (c *driveCopy) visit(ctx context.Context, e ops.DriveEntry, from, into string, depth int) error {
	name := driveName(e.Name, c.args.Code && c.named[from])
	target := path.Join(into, name)
	switch {
	case name == "" || validate.FileName(e.Name) != nil || validate.FilePath(from) != nil || validate.FilePath(target) != nil:
		return c.failed(ctx, strconv.Quote(e.Name), errors.New("this name can't be used"))
	case c.taken[target]:
		return c.failed(ctx, strconv.Quote(e.Name), fmt.Errorf("left out, because another entry is called %s here too", target))
	}
	c.taken[target] = true
	if name != e.Name {
		c.Printf("%s is called %s here", strconv.Quote(e.Name), target)
	}
	if e.Dir {
		return c.folder(ctx, from, target, depth)
	}
	return c.file(ctx, e, from, target)
}

func (c *driveCopy) folder(ctx context.Context, from, target string, depth int) error {
	if c.folders++; c.folders > maxDriveFiles {
		return errDriveMany
	}
	if depth >= maxDriveDepth {
		return c.failed(ctx, target, fmt.Errorf("folders are nested deeper than %d", maxDriveDepth))
	}
	if _, err := c.allowed(ctx); err != nil {
		return c.failed(ctx, target, err)
	}
	if _, err := c.Agent.DriveMkdir(ctx, ops.DriveMkdirIn{Place: c.args.Place, Path: target}); err != nil {
		return c.failed(ctx, target, err)
	}
	c.made++
	entries, err := c.list(ctx, from)
	if err != nil {
		return c.failed(ctx, target, err)
	}
	for _, e := range entries {
		if err := c.visit(ctx, e, path.Join(from, e.Name), target, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// patiently repeats a call while the agent has no room for another drive.
func (c *driveCopy) patiently(ctx context.Context, call func() error) error {
	for try := 1; ; try++ {
		err := call()
		if !agentBusy(err) || try >= driveBusyTries {
			return err
		}
		if try == 1 {
			c.Printf("Waiting, because many drives are in use")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(driveBusyWait):
		}
	}
}

func agentBusy(err error) bool {
	return ops.ErrorCode(err) == "busy"
}

// onDrive makes one call with the drive as it is now.
func (c *driveCopy) onDrive(ctx context.Context, call func(db.Drife, ops.CloudAccount) (token string, err error)) error {
	return c.patiently(ctx, func() error {
		drive, err := c.allowed(ctx)
		if err != nil {
			return err
		}
		account, err := OpenDrive(c.Box, drive)
		if err != nil {
			return err
		}
		token, err := call(drive, account)
		return SettleDrive(ctx, c.Deps, drive, account, token, err)
	})
}

func (c *driveCopy) list(ctx context.Context, folder string) ([]ops.DriveEntry, error) {
	var out ops.DriveListOut
	err := c.onDrive(ctx, func(drive db.Drife, account ops.CloudAccount) (string, error) {
		var err error
		out, err = c.Agent.DriveList(ctx, ops.DriveListIn{Kind: drive.Kind, Account: account, Path: folder})
		return out.Token, err
	})
	if err != nil {
		return nil, err
	}
	if out.Truncated {
		c.failures++
		c.Printf("A folder has too many entries to list them all. The rest was not copied")
	}
	if out.Twice > 0 {
		c.skipped += out.Twice
		c.Printf("%d names occur more than once in a folder of the drive and were left out. Rename them there", out.Twice)
	}
	return out.Entries, nil
}

func (c *driveCopy) skip(target, why string) error {
	c.skipped++
	c.Printf("%s was left out: %s", target, why)
	return nil
}

// runs says whether a file needs a yes where it would go.
func (c *driveCopy) runs(name string) bool {
	return DriveRuns(name) || c.args.WorkspaceID != 0 && DriveSteersAgents(name)
}

func (c *driveCopy) skipCode(from, target string) error {
	if !c.named[from] {
		c.heldCode++
	}
	return c.skip(target, "it could run, change how the site runs or give a coding agent instructions")
}

// look finds the file that is there already. It asks for the folder first, because the agent notes a failed read with the name in its log.
func (c *driveCopy) look(ctx context.Context, target string) (old ops.FileReadOut, err error) {
	if folder := path.Dir(target); folder != c.listed {
		out, err := c.Agent.FileList(ctx, ops.FileListIn{Site: c.args.Place, Path: folder})
		if err != nil {
			return old, err
		}
		c.listed, c.there = folder, nil
		if !out.Truncated {
			c.there = make(map[string]bool, len(out.Entries))
			for _, e := range out.Entries {
				c.there[e.Name] = true
			}
		}
	}
	if c.there != nil && !c.there[path.Base(target)] {
		return old, proto.Errorf("not_found", "there is no such file yet")
	}
	return c.Agent.FileRead(ctx, ops.FileReadIn{Site: c.args.Place, Path: target, Length: 1})
}

// file takes the yes to code and to replacing only for a file that the person chose by name: inside a folder nobody saw it.
func (c *driveCopy) file(ctx context.Context, e ops.DriveEntry, from, target string) error {
	code, overwrite := c.args.Code && c.named[from], c.args.Overwrite && c.named[from]
	if !code && (c.runs(e.Name) || c.runs(path.Base(target))) {
		return c.skipCode(from, target)
	}
	if c.files++; c.files > maxDriveFiles {
		return errDriveMany
	}
	if _, err := c.allowed(ctx); err != nil {
		return c.failed(ctx, target, err)
	}
	place := target
	old, err := c.look(ctx, target)
	switch {
	case ops.ErrorCode(err) == "not_found":
	case err != nil:
		return c.failed(ctx, target, err)
	case !overwrite:
		if !c.named[from] {
			c.heldExisting++
		}
		return c.skip(target, "it exists already")
	default:
		// A link may lead to a file of another name.
		if place = cmp.Or(old.Path, target); !code && c.runs(path.Base(place)) {
			return c.skipCode(from, target)
		}
	}
	room, err := c.room(ctx)
	if err != nil {
		return c.failed(ctx, target, err)
	}
	if e.Size > room {
		return c.failed(ctx, target, fmt.Errorf("it is larger than the %s that are left", bytesText(room)))
	}
	return c.fetch(ctx, ops.DriveFetchIn{Path: from, Place: c.args.Place, Target: place, Overwrite: overwrite, MaxBytes: room})
}

func (c *driveCopy) fetch(ctx context.Context, in ops.DriveFetchIn) error {
	if err := c.noteTarget(ctx, in.Target); err != nil {
		return err
	}
	var out ops.DriveFetchOut
	err := c.onDrive(ctx, func(drive db.Drife, account ops.CloudAccount) (string, error) {
		var err error
		in.Kind, in.Account = drive.Kind, account
		out, err = c.Agent.DriveFetch(ctx, in)
		return out.Token, err
	})
	if err != nil {
		// An answer of the agent means that it has cleaned up. The file there now could be the upload of somebody else.
		if ops.ErrorCode(err) == "" {
			if dropErr := dropCopied(ctx, c.Deps, c.args.Place, in.Target); dropErr != nil {
				c.Printf("The unfinished file %s could not be deleted: %v", in.Target, dropErr)
			}
		}
		return c.failed(ctx, in.Target, err)
	}
	c.copied++
	c.bytes += out.Size
	c.Printf("Copied %s (%s)", in.Target, bytesText(out.Size))
	return nil
}

// noteTarget stores only what a later worker needs: all the paths once for each file would write gigabytes.
func (c *driveCopy) noteTarget(ctx context.Context, target string) error {
	sealed, err := c.Box.SealJSON(argsLabel, DriveCopyArgs{DriveID: c.args.DriveID, SiteID: c.args.SiteID, WorkspaceID: c.args.WorkspaceID, Target: target})
	if err != nil {
		return err
	}
	return c.Store.SetRunningJobArgs(ctx, db.SetRunningJobArgsParams{ArgsEnc: sealed, ID: c.Job.ID})
}

// room is what the disk and, for a site, its customer have left.
func (c *driveCopy) room(ctx context.Context) (int64, error) {
	room, err := freeForFetch()
	if err != nil {
		return 0, err
	}
	if room <= 0 {
		return 0, errFetchDisk
	}
	if c.args.SiteID == 0 {
		return room, nil
	}
	left, err := roomOfCustomer(ctx, c.Store.Queries, c.args.SiteID)
	if err != nil || left == 0 { // no limit
		return room, err
	}
	site, err := c.Store.GetSite(ctx, c.args.SiteID)
	if err != nil {
		return 0, err
	}
	if c.sizeBefore == nil {
		c.sizeBefore = &site.DiskBytes
	}
	// The site is measured every hour, so a part of what this job copied can be counted already. 1 stands for a full storage.
	if left -= max(c.bytes-max(site.DiskBytes-*c.sizeBefore, 0), 0); left <= 1 {
		return 0, errDriveFull
	}
	return min(room, left), nil
}

// allowed runs before each step: much can change while a copy runs. It returns the drive as it is now.
func (c *driveCopy) allowed(ctx context.Context) (drive db.Drife, err error) {
	if !features.Enabled(ctx, c.Store, DrivesFeature) {
		return drive, errDriveOff
	}
	drive, err = c.Store.GetDrive(ctx, db.GetDriveParams{ID: c.args.DriveID, UserID: c.args.UserID})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return drive, errDriveGone
	case err != nil:
		return drive, err
	case drive.SignedOut != 0:
		return drive, errDriveSignIn
	}
	role, err := c.roleNow(ctx)
	if err != nil {
		return drive, err
	}
	if c.args.WorkspaceID != 0 {
		return drive, c.workspaceStill(ctx, role)
	}
	return drive, c.siteStill(ctx, role)
}

func (c *driveCopy) roleNow(ctx context.Context) (auth.Role, error) {
	user, err := c.Store.GetUser(ctx, c.args.UserID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && user.Disabled != 0 {
		return "", errDriveAccess
	}
	if err != nil {
		return "", err
	}
	if _, err := c.Store.GetCustomer(ctx, user.ID); !errors.Is(err, sql.ErrNoRows) {
		return "", cmp.Or(err, errDriveAccess)
	}
	role := auth.Role(user.Role)
	if !role.Has(auth.RoleDeveloper) {
		return "", errDriveAccess
	}
	return role, nil
}

func (c *driveCopy) siteStill(ctx context.Context, role auth.Role) error {
	site, err := c.Store.GetSite(ctx, c.args.SiteID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (site.Name != c.args.Place || site.State == "trashed" || site.TrashID != "") {
		return errDriveTarget
	}
	if err != nil || role.Has(auth.RoleAdmin) {
		return err
	}
	granted, err := c.Store.ListGrants(ctx, c.args.UserID)
	if err == nil && !slices.Contains(granted, site.ID) {
		err = errDriveAccess
	}
	return err
}

func (c *driveCopy) workspaceStill(ctx context.Context, role auth.Role) error {
	if !role.Has(auth.RoleAdmin) || !features.Enabled(ctx, c.Store, codingFeature) {
		return errDriveAccess
	}
	w, err := c.Store.GetWorkspace(ctx, c.args.WorkspaceID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (validate.WorkspaceMark+w.Name != c.args.Place || w.State != WorkspaceReady) {
		return errDriveTarget
	}
	return err
}

func dropCopied(ctx context.Context, d *Deps, place, target string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	_, err := d.Agent.DriveDrop(ctx, ops.DriveDropIn{Place: place, Target: target})
	return err
}

// dropInterruptedCopy deletes what a killed worker had copied only in part.
func dropInterruptedCopy(ctx context.Context, d *Deps, job db.Job) error {
	var a DriveCopyArgs
	if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &a); err != nil || a.Target == "" {
		return err
	}
	if a.WorkspaceID != 0 {
		w, err := d.Store.GetWorkspace(ctx, a.WorkspaceID)
		if err != nil {
			return err
		}
		return dropCopied(ctx, d, validate.WorkspaceMark+w.Name, a.Target)
	}
	site, err := d.Store.GetSite(ctx, a.SiteID)
	if err != nil || site.State == "trashed" {
		return err
	}
	return dropCopied(ctx, d, site.Name, a.Target)
}

func init() { Handle(DriveCopyKind, copyFromDrive) }
