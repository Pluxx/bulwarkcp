package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/render"
)

type docrootIn struct {
	Docroot string `json:"docroot"`
}

func init() {
	fileOps["wordpress-prepare"] = fileOp(func(_ context.Context, root *os.Root, in docrootIn) (struct{}, error) {
		return struct{}{}, siteops.PrepareWordPress(root, in.Docroot)
	})
	fileOps["wordpress-discard"] = fileOp(func(_ context.Context, root *os.Root, in docrootIn) (struct{}, error) {
		return struct{}{}, siteops.DiscardWordPress(root, in.Docroot)
	})
	Helpers["wordpress-fetch"] = func([]string) error {
		return serviceJob(func(ctx context.Context, _ struct{}) error {
			out := bufio.NewWriterSize(os.Stdout, 256<<10)
			err := errors.Join(siteops.FetchWordPress(ctx, out), out.Flush())
			if err != nil {
				line, _ := json.Marshal(siteops.FetchReport{Error: helperError(err)})
				fmt.Fprintf(os.Stderr, "%s%s\n", siteops.ReportPrefix, line)
			}
			return err
		})
	}
	Helpers["wordpress-receive"] = func(args []string) error {
		return copyHelper(args, 2, func(ctx context.Context, root *os.Root, args []string) error {
			return siteops.ReceiveWordPress(ctx, root, args[1], bufio.NewReaderSize(os.Stdin, 256<<10))
		})
	}
	Helpers["wordpress-install"] = func([]string) error {
		return serviceJob(func(ctx context.Context, in siteops.WordPressIn) error {
			root, err := os.OpenRoot(siteops.AppDir(in.Site))
			if err != nil {
				return answer(nil, err)
			}
			defer root.Close()
			return answer(struct{}{}, siteops.InstallWordPress(ctx, root, in))
		})
	}
}

// SiteWordpress prepares everything in a hidden folder. Visitors get the files only after the database has its
// administrator, so nobody else can claim the site.
func (a *Agent) SiteWordpress(ctx context.Context, in ops.SiteWordpressIn) (out ops.SiteWordpressOut, err error) {
	username, err := siteUserOf(in.Name)
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := notSuspended(in.Name); err != nil { // the installer runs PHP that belongs to the site
		return out, err
	}
	site, err := readSite(in.Name)
	if err != nil {
		return out, err
	}
	job, err := wordPressJob(site, in)
	if err != nil {
		return out, err
	}
	folder := docrootIn{site.Docroot}
	if _, err := asSite[struct{}](ctx, in.Name, "wordpress-prepare", folder); err != nil {
		return out, err
	}
	// Also after success: by then the hidden folder is empty.
	defer func() { err = errors.Join(err, cleanUp(ctx, in.Name, "wordpress-discard", folder)) }()

	progress(ctx, "Downloading WordPress")
	if err := fetchWordPress(ctx, site, username); err != nil {
		return out, fmt.Errorf("fetch WordPress: %w", err)
	}
	progress(ctx, "Installing WordPress")
	reply := &boundedBuffer{max: proto.MaxFrame}
	props := append(siteops.Sandbox(in.Name), "RuntimeMaxSec=300", "IPAddressDeny=any", "IPAddressAllow=localhost")
	if err := runService(ctx, "wordpress-install", job, reply, nil, props); err != nil {
		return out, err
	}
	if err := readAnswer(bytes.TrimSpace(reply.Bytes()), new(struct{})); err != nil {
		return out, err
	}
	return out, filesChanged(ctx, in.Name)
}

// wordPressJob refuses sites that cannot run WordPress before anything is downloaded.
func wordPressJob(site ops.Site, in ops.SiteWordpressIn) (job siteops.WordPressIn, err error) {
	if site.Kind != "php" {
		return job, proto.Errorf("invalid", "WordPress needs a PHP site")
	}
	if render.UsesFrankenPHP(site) && site.PHP.WorkerScript != "" {
		return job, proto.Errorf("invalid", "WordPress can't run as a FrankenPHP worker; clear the worker script first")
	}
	if first, _, _ := strings.Cut(site.Docroot, "/"); first == "current" {
		return job, proto.Errorf("invalid", "the public folder %s belongs to the releases from Git", site.Docroot)
	}
	database, err := databaseOf(site)
	if err != nil {
		return job, err
	}
	domain, err := render.SiteInput{Site: site}.MainDomain()
	if err != nil {
		return job, proto.Errorf("invalid", "WordPress needs a domain without *")
	}
	scheme := "http://"
	if site.Certificate != "" {
		scheme = "https://"
	}
	return siteops.WordPressIn{
		Site: site.Name, Docroot: site.Docroot, PHP: phpProgram(site), URL: scheme + domain, Pretty: site.FrontController,
		Title: in.Title, User: in.AdminUser, Email: in.AdminEmail, Password: in.AdminPassword, Database: database,
	}, nil
}

// databaseOf picks the access to the database from the environment of the site. An installer gets nothing else of it.
func databaseOf(site ops.Site) (map[string]string, error) {
	out := map[string]string{}
	for _, e := range site.Env {
		if slices.Contains(siteops.DatabaseVariables, e.Name) {
			out[e.Name] = e.Value
		}
	}
	if out["DB_NAME"] == "" {
		return nil, proto.Errorf("invalid", "the site has no database in its environment")
	}
	return out, nil
}

// fetchWordPress connects a service with network but without access to any site to a process of the site user without
// network.
func fetchWordPress(ctx context.Context, site ops.Site, username string) error {
	resolv, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var refused *proto.Error
	log := func(line string) {
		var r siteops.FetchReport
		if text, ok := strings.CutPrefix(line, siteops.ReportPrefix); ok && json.Unmarshal([]byte(text), &r) == nil && r.Error != nil {
			refused = r.Error
		}
	}
	var received error
	err = pipe(func(w io.Writer) error {
		return runService(ctx, "wordpress-fetch", struct{}{}, w, log, siteops.FetchSandbox(siteops.Resolvers(string(resolv))))
	}, func(r io.Reader) error {
		if received = receiveWordPress(ctx, site, username, r); received != nil {
			cancel() // the service would wait for a reader
		}
		return received
	})
	switch {
	case refused != nil && refused.Code != "canceled":
		return untrustedError(refused)
	case received != nil && !errors.Is(received, errNoDownload): // what the service says then is only a consequence
		return received
	}
	return err
}

var errNoDownload = errors.New("nothing was downloaded")

func receiveWordPress(ctx context.Context, site ops.Site, username string, r io.Reader) error {
	in := bufio.NewReader(r)
	if _, err := in.Peek(1); err != nil { // no helper has to wait during the download
		return errNoDownload
	}
	free, err := helperQueue.take(ctx, true, site.Name)
	if err != nil {
		return err
	}
	defer free()
	_, err = exec.Run(ctx, exec.Cmd{
		Bin: exec.Self, Args: []string{"wordpress-receive", site.Name, site.Docroot}, User: username, Stdin: in, Log: helperNotes(ctx),
	})
	return helperCrash(err)
}
