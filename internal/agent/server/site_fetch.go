package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"strings"
	"sync"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/render"
)

// siteHostsFile remembers the host keys a site's deploys met first. Root owns it, so the site cannot change them.
func siteHostsFile(site string) string { return sshDir + "/hosts/" + site }

// fetchJob runs in the fetch service, see siteops.FetchSandbox.
func fetchJob(ctx context.Context, in siteops.FetchIn) error {
	report := func(r siteops.FetchReport) {
		line, _ := json.Marshal(r)
		fmt.Fprintf(os.Stderr, "%s%s\n", siteops.ReportPrefix, line)
	}
	host, _ := siteops.RepositoryHost(in.Repository)
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err == nil {
		err = siteops.CheckPublic(host, addresses)
	}
	if err == nil {
		out := bufio.NewWriterSize(os.Stdout, 256<<10)
		err = errors.Join(siteops.Fetch(ctx, in, out, report), out.Flush())
	}
	if err != nil {
		report(siteops.FetchReport{Error: helperError(err)})
	}
	return err
}

// fetchRelease gives the files to a process of the site's user, which has neither network nor deploy key.
func fetchRelease(ctx context.Context, in ops.SiteDeployIn) (out ops.SiteDeployOut, err error) {
	username, err := siteUserOf(in.Name)
	if err != nil {
		return out, err
	}
	props, err := fetchProperties(in.Name, in.KeyOf, in.Repository)
	if err != nil {
		return out, err
	}
	var about siteops.FetchReport
	out.Commit, err = codeFetch{
		FetchIn: siteops.FetchIn{Repository: in.Repository, Ref: in.Ref}, props: props, site: in.Name, about: &about,
		receive: func(ctx context.Context, r *os.File) error {
			return receiveRelease(ctx, in.Name, username, in.Release, r)
		},
	}.run(ctx)
	// Cleaned again: the report comes from the process that reads the repository.
	out.Subject, out.Author = siteops.CommitText(about.Subject), siteops.CommitText(about.Author)
	return out, err
}

// codeFetch connects two processes: a service with network and deploy key but without access to anything else, and one that receives
// the files of the commit. Nothing else passes from one to the other.
type codeFetch struct {
	siteops.FetchIn
	props   []string
	site    string               // remembers a new host; empty: nobody does
	about   *siteops.FetchReport // gets the report that names the commit, for who wants more than that
	receive func(ctx context.Context, r *os.File) error
}

func (f codeFetch) run(ctx context.Context) (commit string, err error) {
	// Ends the service when the receiving side fails before it has read everything.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer r.Close()

	var got siteops.FetchReport
	ready, done := make(chan struct{}), make(chan error, 1)
	open := sync.OnceFunc(func() { close(ready) })
	log := func(line string) {
		text, ok := strings.CutPrefix(line, siteops.ReportPrefix)
		var part siteops.FetchReport
		if !ok || json.Unmarshal([]byte(text), &part) != nil {
			return
		}
		switch {
		case part.KnownHosts != "":
			got.KnownHosts = part.KnownHosts
		case part.Error != nil:
			got.Error = part.Error
		case part.Commit != "":
			got.Commit = part.Commit
			if f.about != nil {
				*f.about = part
			}
			open()
		}
	}
	go func() {
		err := runService(ctx, "deploy-fetch", f.FetchIn, w, log, f.props)
		w.Close()
		done <- err
		open()
	}()
	<-ready // no helper has to wait while git downloads
	var receiveErr error
	if commit = got.Commit; commit != "" {
		receiveErr = f.receive(ctx, r)
	}
	if receiveErr != nil {
		cancel()
	}
	r.Close()
	fetchErr := <-done
	if got.KnownHosts != "" && f.site != "" { // also after a failure: the first contact is the one to remember
		host, _ := siteops.RepositoryHost(f.Repository)
		if err := rememberHost(f.site, host, got.KnownHosts); err != nil {
			return "", err
		}
	}
	switch {
	case got.Error != nil && got.Error.Code != "canceled":
		return "", untrustedError(got.Error)
	case receiveErr != nil:
		return "", receiveErr
	case fetchErr != nil:
		return "", fetchErr
	case commit == "":
		return "", errors.New("git returned no commit id")
	}
	return commit, nil
}

func receiveRelease(ctx context.Context, site, username, release string, r *os.File) error {
	free, err := helperQueue.take(ctx, true, site)
	if err != nil {
		return err
	}
	defer free()
	_, err = exec.Run(ctx, exec.Cmd{
		Bin: exec.Self, Args: []string{"release-receive", site, release}, User: username, Stdin: r, Log: helperNotes(ctx),
	})
	return helperCrash(err)
}

var sshFiles sync.Mutex

// deployIdentity returns the files with the deploy key and the known hosts. A site gets its key with the first use. The key of another site
// (keyOf) is only read, without the lock of that site: a deploy of it takes as long as it wants, and systemd reads the file at once.
func deployIdentity(site, keyOf, host string) (key, hosts string, err error) {
	if keyOf == "" {
		_, err := deployKey(site)
		return deployKeyFile(site), siteHostsFile(site), err
	}
	if _, err := siteUserOf(keyOf); err != nil {
		return "", "", err
	}
	if !exists(render.SitesDir + keyOf) {
		return "", "", proto.Errorf("not_found", "the site %s, whose deploy key this one uses, is in the trash", keyOf)
	}
	return borrowedKey(sshDir, site, keyOf, host)
}

// borrowedKey prefers what the key's site knows about the host. What this site met itself is in its own file and counts only for hosts
// that the other one doesn't know.
func borrowedKey(dir, site, keyOf, host string) (key, hosts string, err error) {
	key, hosts = dir+"/deploy/"+keyOf, dir+"/hosts/"+keyOf
	if _, err := os.Lstat(key); errors.Is(err, fs.ErrNotExist) {
		return "", "", proto.Errorf("not_found", "the site %s has no deploy key yet. Open its Git deployment and give its key access to the repository first", keyOf)
	} else if err != nil {
		return "", "", fmt.Errorf("look for the deploy key of %s: %w", keyOf, err)
	}
	known, err := os.ReadFile(hosts) //nolint:gosec // both names are checked
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", fmt.Errorf("read the known hosts of %s: %w", keyOf, err)
	}
	if !knowsHost(string(known), host) {
		hosts = dir + "/hosts/" + site
	}
	return key, hosts, nil
}

func knowsHost(known, host string) bool { return strings.Contains("\n"+known, "\n"+host+" ") }

// fetchProperties hands the deploy key only to a fetch over SSH. The caller holds the site's lock.
func fetchProperties(site, keyOf, repository string) (props []string, err error) {
	resolvers, err := nameServers()
	if err != nil {
		return nil, err
	}
	props = siteops.FetchSandbox(resolvers)
	host, overSSH := siteops.RepositoryHost(repository)
	if !overSSH {
		return props, nil
	}
	key, hosts, err := deployIdentity(site, keyOf, host)
	if err != nil {
		return nil, err
	}
	sshFiles.Lock() // all sites share them
	defer sshFiles.Unlock()
	var tx fsx.Txn
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	for file, content := range map[string]string{
		siteops.KnownHostsFile: siteops.KnownHosts, siteops.GitSSHConfigFile: siteops.GitSSHConfig,
	} {
		if _, err := tx.Write(file, []byte(content), 0o644, 0); err != nil {
			return nil, err
		}
	}
	tx.Commit()
	props = append(props, "LoadCredential="+siteops.DeployCredential+":"+key)
	if _, err := os.Lstat(hosts); err == nil {
		props = append(props, "LoadCredential="+siteops.HostsCredential+":"+hosts)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return props, nil
}

// rememberHost adds the keys of one host. Keys of other hosts, known before, stay.
func rememberHost(site, host, text string) error {
	keys, err := siteops.FirstContact(text, host)
	if err != nil || keys == "" {
		return err
	}
	sshFiles.Lock() // the build of an app remembers for the site whose key it uses, without that site's lock
	defer sshFiles.Unlock()
	known, err := os.ReadFile(siteHostsFile(site))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if knowsHost(string(known), host) {
		return nil
	}
	if err := ensureConfigDir(sshDir + "/hosts"); err != nil {
		return err
	}
	return fsx.WriteFile(siteHostsFile(site), append(known, keys...), 0o600, 0)
}
