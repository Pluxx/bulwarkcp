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
	"bulwarkcp/internal/agent/siteops"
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

// fetchRelease connects two processes: a service with network and deploy key but without access to the site, and a
// process of the site's user without either. Only the files of the commit pass from one to the other.
func fetchRelease(ctx context.Context, in ops.SiteDeployIn) (commit string, err error) {
	username, err := siteUserOf(in.Name)
	if err != nil {
		return "", err
	}
	props, err := fetchProperties(in.Name, in.Repository)
	if err != nil {
		return "", err
	}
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
			open()
		}
	}
	go func() {
		err := runService(ctx, "deploy-fetch", siteops.FetchIn{Repository: in.Repository, Ref: in.Ref}, w, log, props)
		w.Close()
		done <- err
		open()
	}()
	<-ready // no helper has to wait while git downloads
	var receiveErr error
	if commit = got.Commit; commit != "" {
		receiveErr = receiveRelease(ctx, in.Name, username, in.Release, r)
	}
	if receiveErr != nil {
		cancel()
	}
	r.Close()
	fetchErr := <-done
	if got.KnownHosts != "" { // also after a failure: the first contact is the one to remember
		host, _ := siteops.RepositoryHost(in.Repository)
		if err := rememberHost(in.Name, host, got.KnownHosts); err != nil {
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

// fetchProperties hands the deploy key only to a fetch over SSH. The caller holds the site's lock.
func fetchProperties(site, repository string) (props []string, err error) {
	resolv, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil, err
	}
	props = siteops.FetchSandbox(siteops.Resolvers(string(resolv)))
	if _, overSSH := siteops.RepositoryHost(repository); !overSSH {
		return props, nil
	}
	if _, err := deployKey(site); err != nil {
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
	props = append(props, "LoadCredential="+siteops.DeployCredential+":"+deployKeyFile(site))
	if _, err := os.Lstat(siteHostsFile(site)); err == nil {
		props = append(props, "LoadCredential="+siteops.HostsCredential+":"+siteHostsFile(site))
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
	known, err := os.ReadFile(siteHostsFile(site))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if strings.Contains("\n"+string(known), "\n"+host+" ") {
		return nil
	}
	if err := ensureConfigDir(sshDir + "/hosts"); err != nil {
		return err
	}
	return fsx.WriteFile(siteHostsFile(site), append(known, keys...), 0o600, 0)
}
