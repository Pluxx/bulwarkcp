package server

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

type prepareIn struct {
	Docroot  string   `json:"docroot"`
	Writable []string `json:"writable"`
	// Locked: only the writable folders can be changed by the site's process.
	Locked bool `json:"locked"`
	// WebUID is nginx's user, which gets read access to the document root. 0: the web server reads no files.
	WebUID     int    `json:"web_uid"`
	OldDocroot string `json:"old_docroot"`
	// Closed is nginx's user when the site is suspended: it gets no access, and nothing else is prepared.
	Closed int `json:"closed"`
	// Worker is the script below the document root that FrankenPHP keeps loaded.
	Worker string `json:"worker"`
}

type prepareOut struct {
	// Empty: there is no code yet, so an app can't start.
	Empty bool `json:"empty"`
	// NoWorker: there is code, but not the worker script.
	NoWorker bool `json:"no_worker"`
}

func init() {
	fileOps["site-prepare"] = fileOp(prepareAsSite)
}

func prepareSiteFiles(ctx context.Context, in render.SiteInput, oldDocroot string) (prepareOut, error) {
	req := prepareIn{Docroot: in.Docroot, Writable: in.WritablePaths, Locked: in.Guarded(), OldDocroot: oldDocroot}
	if in.Served() || in.Suspended {
		web, err := user.Lookup(in.Server.User)
		if err != nil {
			return prepareOut{}, err
		}
		uid, err := strconv.Atoi(web.Uid)
		if err != nil {
			return prepareOut{}, err
		}
		if in.Served() {
			req.WebUID = uid
		}
		if in.Suspended {
			req.Closed = uid
		}
	}
	req.Worker = workerScript(in.Site)
	return prepareFolders(ctx, in.Name, req)
}

func prepareFolders(ctx context.Context, name string, req prepareIn) (prepareOut, error) {
	out, err := asSite[prepareOut](ctx, name, "site-prepare", req)
	if err == nil && out.NoWorker {
		err = proto.Errorf("invalid", "worker_script: there is no file %s in the public folder", req.Worker)
	}
	return out, err
}

// workerScript is empty for a suspended site, whose code may change until it is back.
func workerScript(site ops.Site) string {
	if !render.UsesFrankenPHP(site) || site.Suspended {
		return ""
	}
	return site.PHP.WorkerScript
}

// prepareAsSite creates the document root and lets nginx read it. It runs as the site user, so a link can only reach
// what the site may change anyway.
func prepareAsSite(ctx context.Context, root *os.Root, in prepareIn) (out prepareOut, err error) {
	if in.Closed != 0 {
		err = closeSite(ctx, root, in.Docroot, in.Closed) // first, because the other step can take long
		if err = errors.Join(err, revokeUnused(ctx, root, in)); in.OldDocroot != "" {
			err = errors.Join(err, closeSite(ctx, root, in.Docroot, in.Closed)) // that step may have taken this entry away, too
		}
		return out, err
	}
	for _, dir := range append([]string{in.Docroot}, in.Writable...) {
		if err := makeFolder(root, dir); err != nil {
			return out, err
		}
	}
	if in.Locked {
		for _, dir := range in.Writable {
			if err := realFolder(root, dir); err != nil {
				return out, err
			}
		}
	}
	if err := revokeUnused(ctx, root, in); err != nil {
		return out, err
	}
	if in.WebUID != 0 {
		if err := grantRead(ctx, root, in.Docroot, in.WebUID); err != nil {
			return out, err
		}
	}
	if out.Empty, err = isEmpty(root, in.Docroot); err != nil || out.Empty || in.Worker == "" {
		return out, err
	}
	st, err := root.Stat(path.Join(in.Docroot, in.Worker))
	out.NoWorker = err != nil || !st.Mode().IsRegular()
	return out, nil //nolint:nilerr // a file out of the site's reach is as good as none
}

// revokeUnused leaves a folder inside the new document root as it is.
func revokeUnused(ctx context.Context, root *os.Root, in prepareIn) error {
	if in.OldDocroot == "" || in.WebUID != 0 && (in.Docroot == "." || strings.HasPrefix(in.OldDocroot+"/", in.Docroot+"/")) {
		return nil
	}
	return revokeRead(ctx, root, in.OldDocroot)
}

// closeSite takes nginx's access to the app folder, which closes everything below, also files that anyone may read. The
// entry in the document root goes as well, but only at its top: grantRead can open that again without a look at each file.
func closeSite(ctx context.Context, root *os.Root, docroot string, uid int) error {
	base := root.Name()
	closed := []string{base}
	target, err := filepath.EvalSymlinks(filepath.Join(base, docroot))
	if err == nil && strings.HasPrefix(target, base+"/") && readableBy(target, uid) {
		closed = append(closed, target)
	}
	_, err = setfacl(ctx, append([]string{"--modify", "u:" + strconv.Itoa(uid) + ":---"}, closed...)...)
	return err
}

// makeFolder leaves "current" to the first deploy, which creates it as a link.
func makeFolder(root *os.Root, dir string) error {
	if first, _, _ := strings.Cut(dir, "/"); first == "current" {
		if _, err := root.Lstat(first); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
	}
	return root.MkdirAll(dir, 0o755)
}

// realFolder refuses links in a writable path, because the site could lead them anywhere later. See mountGuard.
func realFolder(root *os.Root, dir string) error {
	for part := dir; part != "."; part = path.Dir(part) {
		if st, err := root.Lstat(part); err != nil || !st.IsDir() {
			return proto.Errorf("invalid", "writable_paths: %s has to be a real folder, not a link. With releases from Git, use its place below shared", dir)
		}
	}
	return nil
}

func isEmpty(root *os.Root, dir string) (bool, error) {
	f, err := root.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	if errors.Is(err, io.EOF) {
		return true, nil
	}
	return false, err
}

func grantRead(ctx context.Context, root *os.Root, docroot string, uid int) error {
	base := root.Name()
	target, err := filepath.EvalSymlinks(filepath.Join(base, docroot))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // before the first deploy
	}
	if err != nil {
		return err
	}
	if target != base && !strings.HasPrefix(target, base+"/") {
		return proto.Errorf("denied", "the document root leads outside the site's app folder")
	}
	who := "u:" + strconv.Itoa(uid) + ":"
	if closedTo(target, uid) {
		if _, err := setfacl(ctx, "--modify", who+"rx", target); err != nil {
			return err
		}
	}
	if !readableBy(target, uid) {
		// Files the site doesn't own fail here; they stay unreadable, and the check below decides.
		_, err = setfacl(ctx, "--recursive", "--physical", "--modify", who+"rX,d:"+who+"rX", target)
		if !readableBy(target, uid) {
			return errors.Join(errors.New("nginx gets no access to the document root"), err)
		}
		if err := closeRestored(root); err != nil {
			return err
		}
	}
	if parents := foldersAbove(base, filepath.Join(base, docroot), target); len(parents) > 0 {
		_, err = setfacl(ctx, append([]string{"--modify", who + "x"}, parents...)...)
		return err
	}
	return nil
}

// closeRestored takes the access to restored copies and replaced files away again: they hold more than the document root.
func closeRestored(root *os.Root) error {
	entries, err := fs.ReadDir(root.FS(), ".")
	for _, e := range entries {
		if e.IsDir() && (ops.IsRestoredCopy(e.Name()) || strings.HasPrefix(e.Name(), ".before-clone-")) {
			err = errors.Join(err, root.Chmod(e.Name(), 0o700))
		}
	}
	return err
}

func revokeRead(ctx context.Context, root *os.Root, docroot string) error {
	target, err := filepath.EvalSymlinks(filepath.Join(root.Name(), docroot))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if target != root.Name() && !strings.HasPrefix(target, root.Name()+"/") {
		return nil
	}
	_, err = setfacl(ctx, "--recursive", "--physical", "--remove-all", target)
	return err
}

func setfacl(ctx context.Context, args ...string) (string, error) {
	return exec.Run(ctx, exec.Cmd{Bin: exec.Setfacl, Args: args})
}

// foldersAbove lists the folders from base down to the parents of the given paths.
func foldersAbove(base string, paths ...string) []string {
	var out []string
	for _, p := range paths {
		for p != base {
			p = filepath.Dir(p)
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

const aclAccess, aclDefault = "system.posix_acl_access", "system.posix_acl_default"

// readableBy reports whether a folder's access and default ACL both give a user read and search permission.
func readableBy(dir string, uid int) bool {
	return aclGrants(readACL(dir, aclAccess), uid) && aclGrants(readACL(dir, aclDefault), uid)
}

// closedTo recognises the work of closeSite.
func closedTo(dir string, uid int) bool {
	perm, named := aclOf(readACL(dir, aclAccess), uid)
	return named && perm == 0 && aclGrants(readACL(dir, aclDefault), uid)
}

func readACL(dir, name string) []byte {
	buf := make([]byte, 4096)
	n, err := unix.Getxattr(dir, name, buf)
	if err != nil {
		return nil
	}
	return buf[:n]
}

func aclGrants(acl []byte, uid int) bool {
	const readExecute = 5
	perm, _ := aclOf(acl, uid)
	return perm&readExecute == readExecute
}

// aclOf finds a user's own entry. The kernel's format is a 4-byte version, then entries of tag, permissions and id.
func aclOf(acl []byte, uid int) (perm uint16, named bool) {
	const userTag = 0x02
	for i := 4; i+8 <= len(acl); i += 8 {
		if binary.LittleEndian.Uint16(acl[i:]) == userTag && int(binary.LittleEndian.Uint32(acl[i+4:])) == uid {
			return binary.LittleEndian.Uint16(acl[i+2:]), true
		}
	}
	return 0, false
}

// releaseChanged follows a switched "current" link: nginx gets access to the new release, and an app and the workers start from it.
// The caller holds the site's lock.
func releaseChanged(ctx context.Context, name string) error {
	site, err := readSite(name)
	if err != nil {
		return err
	}
	defer pagesChanged(ctx, site) // last, when no old process answers any more
	server, err := nginxServer(ctx)
	if err != nil {
		return err
	}
	prepared, err := prepareSiteFiles(ctx, render.SiteInput{Site: site, Server: server}, "")
	if err != nil || site.Suspended {
		return err
	}
	switch franken := render.UsesFrankenPHP(site); {
	case franken && prepared.Empty: // the next request starts it again, with what is there by then
		err = systemctl(ctx, "stop", render.ProcessUnit(site))
	case franken, site.Kind == "app", site.Kind == "php" && site.LockCode: // FrankenPHP looks up the document root and loads a worker only when it starts
		err = restartMain(ctx, site)
	}
	if err != nil {
		return err
	}
	return restartWorkers(ctx, site)
}
