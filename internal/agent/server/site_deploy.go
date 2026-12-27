package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
)

type releaseIn struct {
	Release string   `json:"release"`
	Shared  []string `json:"shared,omitempty"`
	Commit  string   `json:"commit,omitempty"`
	Keep    int      `json:"keep,omitempty"`
}

func init() {
	release := func(fn func(root *os.Root, in releaseIn) error) func(context.Context, *os.Root, json.RawMessage) (any, error) {
		return fileOp(func(_ context.Context, root *os.Root, in releaseIn) (struct{}, error) {
			return struct{}{}, fn(root, in)
		})
	}
	fileOps["release-prepare"] = release(func(root *os.Root, in releaseIn) error { return siteops.PrepareRelease(root, in.Release, in.Shared) })
	fileOps["release-link"] = release(func(root *os.Root, in releaseIn) error { return siteops.LinkShared(root, in.Release, in.Shared) })
	fileOps["release-activate"] = release(func(root *os.Root, in releaseIn) error { return siteops.Activate(root, in.Release, in.Commit) })
	fileOps["release-prune"] = release(func(root *os.Root, in releaseIn) error { return siteops.Prune(root, in.Keep) })
	fileOps["release-switch"] = release(func(root *os.Root, in releaseIn) error { return siteops.SwitchTo(root, in.Release) })
	fileOps["release-discard"] = release(func(root *os.Root, in releaseIn) error { return siteops.Discard(root, in.Release) })
	fileOps["release-list"] = fileOp(func(_ context.Context, root *os.Root, _ ops.SiteReleasesIn) (ops.SiteReleasesOut, error) {
		return siteops.Releases(root)
	})
	Helpers["deploy-fetch"] = func([]string) error { return serviceJob(fetchJob) }
	Helpers["deploy-build"] = func([]string) error {
		return serviceJob(func(ctx context.Context, in siteops.BuildIn) error {
			return answer(struct{}{}, siteops.Build(ctx, in, func(line string) { fmt.Fprintln(os.Stderr, line) }))
		})
	}
	Helpers["release-receive"] = func(args []string) error {
		return copyHelper(args, 2, func(ctx context.Context, root *os.Root, args []string) error {
			return siteops.ReceiveRelease(ctx, root, args[1], bufio.NewReaderSize(os.Stdin, 256<<10))
		})
	}
}

// serviceJob runs in a transient service. Input is one line of JSON; the agent keeps stdin open for as long as the work
// is wanted, because stopping systemd-run does not stop the service.
func serviceJob[I any](run func(context.Context, I) error) error {
	if os.Geteuid() == 0 {
		return errors.New("refusing to deploy as root")
	}
	if err := protectHelper(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	stdin := bufio.NewReader(os.Stdin)
	line, err := stdin.ReadBytes('\n')
	if err != nil {
		return err
	}
	var in I
	if err := proto.Decode(line, &in); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(io.Discard, stdin)
		stop()
	}()
	return run(ctx, in)
}

// runService starts a serviceJob outside the agent's sandbox and stops it when ctx ends.
func runService(ctx context.Context, helper string, in any, stdout io.Writer, log func(string), props []string) error {
	input, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	defer w.Close()
	defer context.AfterFunc(ctx, func() { w.Close() })()
	if _, err := w.Write(append(input, '\n')); err != nil { // far smaller than the buffer of a pipe
		return err
	}
	_, err = exec.Host(ctx, exec.Cmd{Bin: exec.Self, Args: []string{helper}, Stdin: r, Stdout: stdout, Log: log}, props...)
	return err
}

// askService is runService for one that answers.
func askService(ctx context.Context, helper string, in, out any, log func(string), props []string) error {
	reply := &limitedBuffer{max: proto.MaxFrame}
	if err := runService(ctx, helper, in, reply, log, props); err != nil {
		return err
	}
	return readAnswer(bytes.TrimSpace(reply.Bytes()), out)
}

func buildRelease(ctx context.Context, in siteops.BuildIn) error {
	if err := ensureJobHome(in.Site); err != nil {
		return err
	}
	props := append(siteops.JobSandbox(in.Site), "RuntimeMaxSec=1800", siteops.EnvironmentFile(in.Site))
	return askService(ctx, "deploy-build", in, new(struct{}), logLines(ctx), props)
}

func (a *Agent) SiteDeploy(ctx context.Context, in ops.SiteDeployIn) (out ops.SiteDeployOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	if err := siteops.CheckShared(in.Shared); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := notSuspended(in.Name); err != nil { // its build steps run the site's code
		return out, err
	}
	release := releaseIn{Release: in.Release, Shared: in.Shared, Keep: in.Keep}
	if _, err := asSite[struct{}](ctx, in.Name, "release-prepare", release); err != nil {
		return out, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, cleanUp(ctx, in.Name, "release-discard", releaseIn{Release: in.Release}))
		}
	}()

	progress(ctx, "Fetching %s", in.Ref)
	commit, err := fetchRelease(ctx, in)
	if err != nil {
		return out, fmt.Errorf("fetch the code: %w", err)
	}
	if _, err := asSite[struct{}](ctx, in.Name, "release-link", release); err != nil {
		return out, err
	}
	if len(in.Build) > 0 {
		build := siteops.BuildIn{Site: in.Name, Release: in.Release, Steps: in.Build, PHP: lastPHPVersion(in.Name)}
		if err := buildRelease(ctx, build); err != nil {
			return out, err
		}
	}
	release.Commit = commit
	if err := switchRelease(ctx, in.Name, "release-activate", release); err != nil {
		return out, err
	}
	progress(ctx, "Release %s is active.", in.Release)
	if _, err := asSite[struct{}](ctx, in.Name, "release-prune", release); err != nil { // the new release is live
		progress(ctx, "Old releases could not be removed: %v", err)
	}
	return ops.SiteDeployOut{Commit: commit}, nil
}

// switchRelease makes a release the active one and goes back to the previous one if the site does not work with it.
func switchRelease(ctx context.Context, site, op string, in releaseIn) error {
	before, err := asSite[ops.SiteReleasesOut](ctx, site, "release-list", ops.SiteReleasesIn{Name: site})
	if err != nil {
		return err
	}
	if err := letNginxRead(ctx, site, in.Release); err != nil {
		return err
	}
	if _, err := asSite[struct{}](ctx, site, op, in); err != nil {
		return err
	}
	err = filesChanged(ctx, site)
	if err == nil || before.Current == "" || before.Current == in.Release {
		return err
	}
	progress(ctx, "Going back to release %s", before.Current)
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if _, back := asSite[struct{}](undo, site, "release-switch", releaseIn{Release: before.Current}); back != nil {
		return errors.Join(err, back)
	}
	return errors.Join(err, filesChanged(undo, site))
}

// filesChanged gives nginx access to new files and restarts an app. A site that was never applied has nothing to update.
func filesChanged(ctx context.Context, site string) error {
	if !exists(statePath(site)) {
		return nil
	}
	return releaseChanged(ctx, site)
}

// letNginxRead opens the document root of a release before it goes live, so that visitors get no errors in between.
func letNginxRead(ctx context.Context, name, release string) error {
	if !exists(statePath(name)) {
		return nil
	}
	site, err := readSite(name)
	if err != nil {
		return err
	}
	below, deployed := strings.CutPrefix(site.Docroot+"/", "current/")
	if !deployed || site.Suspended || publicFolderOf(site) == "" {
		return nil
	}
	uid, err := webUID(ctx)
	if err != nil {
		return err
	}
	docroot := path.Join(siteops.ReleaseDir(release), below)
	_, err = prepareFolders(ctx, name, prepareIn{Docroot: docroot, WebUID: uid, Worker: workerScript(site)})
	return err
}

func deployKeyFile(site string) string { return sshDir + "/deploy/" + site }

// readDeployKey returns the public key, or fs.ErrNotExist before the first use.
func readDeployKey(site string) (string, error) {
	data, err := os.ReadFile(deployKeyFile(site))
	if err != nil {
		return "", err
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return "", fmt.Errorf("deploy key of %s: %w", site, err)
	}
	return publicLine(signer.PublicKey(), site), nil
}

// deployKey returns the public key and creates the pair on first use. Only root and the service that fetches the code
// can read the private key. The caller holds the site's lock.
func deployKey(site string) (string, error) {
	line, err := readDeployKey(site)
	if !errors.Is(err, fs.ErrNotExist) {
		return line, err
	}
	for _, dir := range []string{"/deploy", "/hosts"} {
		if err := ensureConfigDir(sshDir + dir); err != nil {
			return "", err
		}
	}
	// A purged site of the same name may have left its hosts behind.
	if err := os.Remove(siteHostsFile(site)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(private, "bulwarkcp-"+site)
	if err != nil {
		return "", err
	}
	if err := fsx.WriteFile(deployKeyFile(site), pem.EncodeToMemory(block), 0o600, 0); err != nil {
		return "", err
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		return "", err
	}
	return publicLine(key, site), nil
}

func publicLine(key ssh.PublicKey, site string) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + " bulwarkcp-" + site
}

func (a *Agent) SiteDeployKey(ctx context.Context, in ops.SiteDeployKeyIn) (out ops.SiteDeployKeyOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	// An existing key never changes, so showing it does not have to wait for a running deploy.
	if out.PublicKey, err = readDeployKey(in.Name); !errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	out.PublicKey, err = deployKey(in.Name)
	return out, err
}

func (a *Agent) SiteDeployKeyDelete(ctx context.Context, in ops.SiteDeployKeyDeleteIn) (out ops.SiteDeployKeyDeleteOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	var tx fsx.Txn
	_, err = tx.Remove(deployKeyFile(in.Name))
	return out, err
}

func (a *Agent) SiteReleases(ctx context.Context, in ops.SiteReleasesIn) (ops.SiteReleasesOut, error) {
	return asSite[ops.SiteReleasesOut](ctx, in.Name, "release-list", in)
}

func (a *Agent) SiteRollback(ctx context.Context, in ops.SiteRollbackIn) (out ops.SiteRollbackOut, err error) {
	if _, err := siteUserOf(in.Name); err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	return out, switchRelease(ctx, in.Name, "release-switch", releaseIn{Release: in.Release})
}
