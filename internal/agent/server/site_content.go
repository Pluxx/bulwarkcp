package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"os/user"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
)

const (
	configDir = "/etc/bulwarkcp"
	sshDir    = configDir + "/ssh"
	sftpGroup = "sftp-sites"
)

type stampIn struct {
	Stamp string `json:"stamp"`
}

type dropIn struct {
	Stamp string `json:"stamp"`
	// Swapping: clone-swap was started, so the files may be half old, half new. Only the agent knows: the site can make the same folders.
	Swapping bool `json:"swapping"`
}

func init() {
	fileOps["scan"] = fileOp(siteops.Scan)
	fileOps["clone-swap"] = fileOp(func(_ context.Context, root *os.Root, in stampIn) (struct{}, error) {
		return struct{}{}, siteops.Swap(root, in.Stamp)
	})
	fileOps["clone-drop"] = fileOp(func(_ context.Context, root *os.Root, in dropIn) (struct{}, error) {
		if in.Swapping {
			return struct{}{}, siteops.UndoSwap(root, in.Stamp)
		}
		return struct{}{}, siteops.DropReceived(root, in.Stamp)
	})
	Helpers["clone-send"] = func(args []string) error {
		return copyHelper(args, 1, func(ctx context.Context, root *os.Root, _ []string) error {
			w := bufio.NewWriterSize(os.Stdout, 256<<10)
			return errors.Join(siteops.Send(ctx, root, w), w.Flush())
		})
	}
	Helpers["clone-receive"] = func(args []string) error {
		return copyHelper(args, 2, func(ctx context.Context, root *os.Root, args []string) error {
			return siteops.ReceiveClone(ctx, root, args[1], bufio.NewReaderSize(os.Stdin, 256<<10))
		})
	}
}

func copyHelper(args []string, count int, run func(context.Context, *os.Root, []string) error) error {
	if len(args) != count {
		return errors.New("wrong number of arguments")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	root, err := siteRoot(args[0], "")
	if err != nil {
		return err
	}
	defer root.Close()
	return run(ctx, root, args)
}

// ensureConfigDir creates folders below /etc/bulwarkcp. fsx refuses to write if anyone but root could change them.
func ensureConfigDir(dir string) error { return os.MkdirAll(dir, 0o755) }

func (a *Agent) SiteSSHKeys(ctx context.Context, in ops.SiteSSHKeysIn) (out ops.SiteSSHKeysOut, err error) {
	username, err := siteUserOf(in.Name)
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "site:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	suspended, err := isSuspended(in.Name)
	if err != nil {
		return out, err
	}
	account, err := lookupSite(in.Name) // sshd reads the file as the site's user
	if err != nil {
		return out, err
	}
	folder, other := activeKeys, parkedKeys
	if suspended {
		folder, other = other, folder
	}
	if err := ensureConfigDir(folder); err != nil {
		return out, err
	}
	file := folder + username
	var tx fsx.Txn
	defer func() { err = errors.Join(err, tx.Rollback()) }()
	if _, err := tx.Remove(other + username); err != nil {
		return out, err
	}
	if len(in.Keys) == 0 {
		if _, err := tx.Remove(file); err != nil {
			return out, err
		}
	} else {
		var text strings.Builder
		for _, key := range in.Keys {
			text.WriteString("restrict " + strings.TrimSpace(key) + "\n") // SFTP only: no terminal, no forwarding
		}
		if _, err := tx.Write(file, []byte(text.String()), 0o640, account.gid); err != nil {
			return out, err
		}
	}
	if err := setSFTP(ctx, username, len(in.Keys) > 0); err != nil {
		return out, err
	}
	tx.Commit()
	return out, nil
}

func setSFTP(ctx context.Context, username string, member bool) error {
	group, err := user.LookupGroup(sftpGroup)
	if errors.As(err, new(user.UnknownGroupError)) {
		if !member {
			return nil
		}
		if _, err := exec.Run(ctx, exec.Cmd{Bin: exec.Groupadd, Args: []string{"--system", sftpGroup}}); err != nil {
			return err
		}
		group, err = user.LookupGroup(sftpGroup)
	}
	if err != nil {
		return err
	}
	account, err := user.Lookup(username)
	if err != nil {
		return err
	}
	groups, err := account.GroupIds()
	if err != nil || slices.Contains(groups, group.Gid) == member {
		return err
	}
	change := "--append"
	if !member {
		change = "--remove"
	}
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Usermod, Args: []string{change, "--groups", sftpGroup, username}})
	return err
}

func (a *Agent) SiteScan(ctx context.Context, in ops.SiteScanIn) (ops.SiteScanOut, error) {
	return asSite[ops.SiteScanOut](ctx, in.Name, "scan", in)
}

var lastStamp struct {
	sync.Mutex
	text string
}

// nextStamp names a copy. It never gives the same one twice, though it has only seconds.
func nextStamp() string {
	lastStamp.Lock()
	defer lastStamp.Unlock()
	for {
		now := time.Now().UTC()
		if text := now.Format("20060102150405"); text != lastStamp.text {
			lastStamp.text = text
			return text
		}
		time.Sleep(now.Truncate(time.Second).Add(time.Second).Sub(now))
	}
}

func (a *Agent) SiteCloneFiles(ctx context.Context, in ops.SiteCloneFilesIn) (out ops.SiteCloneFilesOut, err error) {
	if in.From == in.To {
		return out, proto.Errorf("invalid", "source and target are the same site")
	}
	from, err := siteUserOf(in.From)
	if err != nil {
		return out, err
	}
	to, err := siteUserOf(in.To)
	if err != nil {
		return out, err
	}
	for _, site := range slices.Sorted(slices.Values([]string{in.From, in.To})) { // one order, so two clones cannot block each other
		unlock, err := a.locks.lock(ctx, "site:"+site)
		if err != nil {
			return out, err
		}
		defer unlock()
	}
	stamp := stampIn{nextStamp()}
	err = copyBetween(ctx, in.From, from, in.To, to, stamp.Stamp)
	swapping := err == nil
	if swapping {
		progress(ctx, "Files copied, switching over.")
		_, err = asSite[struct{}](ctx, in.To, "clone-swap", stamp)
	}
	if err != nil {
		return out, errors.Join(err, cleanUp(ctx, in.To, "clone-drop", dropIn{Stamp: stamp.Stamp, Swapping: swapping}))
	}
	if err := filesChanged(ctx, in.To); err != nil {
		return out, proto.Errorf(ops.FilesReplaced, "the files were copied, but the site can't use them: %v", err)
	}
	return out, nil
}

// copyBetween connects two helper processes, one per user. The content passes from one to the other through a pipe.
func copyBetween(ctx context.Context, fromSite, fromUser, toSite, toUser, stamp string) error {
	release, err := helperQueue.take(ctx, true, fromSite, toSite)
	if err != nil {
		return err
	}
	defer release()
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	sent := make(chan error, 1)
	go func() {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"clone-send", fromSite}, User: fromUser, Stdout: w, Log: helperNotes(ctx)})
		w.Close() // the receiver sees the end only when no one holds this side any more
		sent <- helperCrash(err)
	}()
	_, err = exec.Run(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"clone-receive", toSite, stamp}, User: toUser, Stdin: r, Log: helperNotes(ctx)})
	r.Close()
	return errors.Join(helperCrash(err), <-sent)
}

// cleanUp also runs after a cancellation.
func cleanUp(ctx context.Context, site, op string, in any) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	_, err := asSite[struct{}](ctx, site, op, in)
	return err
}

// lastPHPVersion reads what site.apply stored. "" means the system's default version.
func lastPHPVersion(site string) string {
	data, err := os.ReadFile(configDir + "/sites/" + site + ".json")
	if err != nil {
		return ""
	}
	var last ops.Site
	if json.Unmarshal(data, &last) != nil || validate.PHPVersion(last.PHPVersion) != nil {
		return ""
	}
	return phpProgram(last)
}
