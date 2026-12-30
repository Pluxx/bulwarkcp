package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
)

// sealedUnit runs a helper of the agent as root with a single capability at most, reading all files, in an empty root with the few things
// it needs. A site can swap a folder for a symlink while the helper walks through it, so whatever is in this root counts as readable
// by the site: no secret and nothing of other sites may lie there. That is why /proc is missing too: the environment of restic holds
// the password and the keys of the storage.
type sealedUnit struct {
	helper             string
	job                any       // reaches the helper through stdin
	stdin              io.Reader // follows the job there
	site               []string  // what the site can change while the helper reads it
	readable, writable []string
	hidden             []string // below one of these, for the same reason as above
	offline            bool
	rclone             bool
	cloudOnly          bool     // talks only to a service on the internet and reads no file of others
	maxFile            int64    // no file gets larger; 0: no limit
	secrets            []string // never to be seen in the output
}

// maxHelperAnswer is far more than any answer has, and keeps a hostile storage from filling the memory of the agent.
const maxHelperAnswer = 16 << 20

// helperAnswer collects what a helper or program writes, up to maxHelperAnswer. The buffer isn't embedded: io.Copy would find its
// ReadFrom, which knows no limit.
type helperAnswer struct {
	buffer bytes.Buffer
	full   bool // what was refused ends the program that wrote it, and its own error says nothing about this
}

var errLongAnswer = errors.New("the list of the storage is too long")

func (a *helperAnswer) Write(p []byte) (int, error) {
	if a.buffer.Len()+len(p) > maxHelperAnswer {
		a.full = true
		return 0, errLongAnswer
	}
	return a.buffer.Write(p)
}

func (a *helperAnswer) Bytes() []byte { return a.buffer.Bytes() }

// ask runs a helper that answers with JSON.
func (u sealedUnit) ask(ctx context.Context, out any) error {
	var stdout helperAnswer
	if err := u.run(ctx, &stdout); err != nil {
		return err
	}
	return json.Unmarshal(stdout.Bytes(), out)
}

func (u sealedUnit) props() ([]string, error) {
	libraries, err := filepath.Glob("/usr/lib/*-linux-gnu")
	if err != nil {
		return nil, err
	}
	readable := append([]string{
		exec.Self.String(), "-/lib64", "-/etc/ssl/certs/ca-certificates.crt",
		"-/etc/hosts", "-/etc/nsswitch.conf", "-/etc/resolv.conf", "/etc/passwd", "/etc/group",
	}, libraries...)
	for _, dir := range libraries { // the loader in /lib64 is a link to ../lib/<architecture>
		readable = append(readable, dir+":"+strings.TrimPrefix(dir, "/usr"))
	}
	readable = append(append(readable, u.site...), u.readable...)
	props := []string{"TemporaryFileSystem=/:ro"}
	if u.rclone {
		readable = append(readable, exec.Rclone.String())
	}
	if u.rclone && len(u.site) == 0 { // the token must not lie where the site could link to
		props = append(props, "TemporaryFileSystem="+rcloneFolder+":mode=0700,size=16M")
	}
	if u.maxFile > 0 {
		props = append(props, fmt.Sprintf("LimitFSIZE=%d", u.maxFile))
	}
	capabilities := "CAP_DAC_READ_SEARCH"
	if u.cloudOnly {
		capabilities = ""
	}
	props = append(props,
		"MountAPIVFS=no", "BindReadOnlyPaths="+strings.Join(readable, " "),
		"PrivateTmp=yes", "PrivateDevices=yes", "CapabilityBoundingSet="+capabilities, "NoNewPrivileges=yes",
		"RestrictNamespaces=yes", "RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK", "LockPersonality=yes", "RestrictSUIDSGID=yes",
		// Opening files by handle would lead out of this root. No ProtectKernelTunables=: it mounts /proc.
		"SystemCallFilter=@system-service", "SystemCallFilter=~open_by_handle_at name_to_handle_at", "SystemCallErrorNumber=EPERM",
		"SystemCallArchitectures=native", "UMask=0077", "MemoryMax=2G", "Nice=10", "IOSchedulingClass=idle",
	)
	if len(u.writable) > 0 {
		props = append(props, "BindPaths="+strings.Join(u.writable, " "))
	}
	if len(u.hidden) > 0 {
		props = append(props, "InaccessiblePaths="+strings.Join(u.hidden, " "))
	}
	if u.offline {
		return append(props, "PrivateNetwork=yes"), nil
	}
	resolvers, err := resolverAddresses()
	if err != nil {
		return nil, err
	}
	closed := validate.ClosedToStorage
	if u.cloudOnly {
		closed = validate.ClosedNetworks
	}
	return append(props, storageNetwork(closed, resolvers)...), nil
}

// storageNetwork judges the address of the connection, because a name can lead anywhere. For backups the LAN stays open, see
// validate.ClosedToStorage.
// systemd filters addresses but no ports. Where a resolver has a closed address, the group lets the table of local-ports.tmpl do the rest.
func storageNetwork(closed []netip.Prefix, resolvers []netip.Addr) []string {
	return []string{"Group=" + panelUser, "IPAddressDeny=" + joinPlain(closed), "IPAddressAllow=" + joinPlain(resolvers)}
}

// lookupTime is short, because the program that follows looks the name up itself and says what is wrong.
const lookupTime = 5 * time.Second

// checkStorageHost runs in the unit, before a program that would try a blocked address for minutes. The barrier is storageNetwork: the
// name can lead elsewhere a moment later.
func checkStorageHost(ctx context.Context, repository string, lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)) error {
	kind, address, _ := strings.Cut(repository, ":")
	if kind != "s3" && kind != "rest" && kind != "sftp" { // the others have the addresses of their providers
		return nil
	}
	if kind == "sftp" {
		address = repository
	}
	u, err := url.Parse(address)
	if err != nil {
		return nil //nolint:nilerr // see lookupTime
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTime)
	defer cancel()
	found, err := lookup(ctx, "ip", u.Hostname())
	if err != nil || len(found) == 0 || slices.ContainsFunc(found, func(a netip.Addr) bool { return !validate.IsClosedToStorage(a) }) {
		return nil //nolint:nilerr // see lookupTime
	}
	return validate.ErrStorageIsHere
}

// dialled is how Go programs, so restic and rclone, name the address of a connection that failed.
var dialled = lazyre.New(`dial tcp (\S+): `)

// storageIsHere finds the refusal of checkStorageHost, and tells that of storageNetwork, which looks like a timeout, from a storage that is down.
func storageIsHere(output string) bool {
	if strings.Contains(output, validate.ErrStorageIsHere.Error()) {
		return true
	}
	for _, m := range dialled.FindAllStringSubmatch(output, -1) {
		if to, err := netip.ParseAddrPort(m[1]); err == nil && validate.IsClosedToStorage(to.Addr()) {
			return true
		}
	}
	return false
}

func joinPlain[T fmt.Stringer](list []T) string {
	texts := make([]string, len(list))
	for i, one := range list {
		texts[i] = one.String()
	}
	return strings.Join(texts, " ")
}

func (u sealedUnit) run(ctx context.Context, stdout io.Writer) error {
	if u.rclone && !exists(exec.Rclone.String()) {
		return proto.Errorf("failed", "rclone is missing; switch the feature for cloud storage off and on again to install it")
	}
	stdin, err := json.Marshal(u.job)
	if err != nil {
		return err
	}
	props, err := u.props()
	if err != nil {
		return err
	}
	var input io.Reader = bytes.NewReader(stdin)
	if u.stdin != nil {
		input = io.MultiReader(input, u.stdin)
	}
	hide := hider(u.secrets)
	_, err = exec.Host(ctx, exec.Cmd{
		Bin: exec.Self, Args: []string{u.helper}, Stdin: input, Stdout: stdout,
		Log: func(line string) { progress(ctx, "%s", hide.Replace(line)) },
	}, props...)
	var failed *exec.Error
	if !errors.As(err, &failed) {
		return err
	}
	if u.rclone && signInRefused(failed.Output) {
		return proto.Errorf("sign_in", "the cloud storage no longer accepts the sign-in; connect the target again")
	}
	if !u.offline && storageIsHere(failed.Output) {
		return proto.Errorf("failed", "%v", validate.ErrStorageIsHere)
	}
	failed.Output = hide.Replace(failed.Output)
	return err
}

// hider is a second line of defence: none of the programs prints what it was given, as far as we know.
func hider(secrets []string) *strings.Replacer {
	var pairs []string
	for _, s := range secrets {
		if len(s) >= 8 { // shorter ones would only cut words
			pairs = append(pairs, s, "[hidden]")
		}
	}
	return strings.NewReplacer(pairs...)
}

func storageSecrets(env []ops.Env, cloud []ops.CloudAccount) (secrets []string) {
	for _, e := range env {
		secrets = append(secrets, e.Value)
	}
	for _, c := range cloud {
		secrets = append(secrets, c.ClientSecret, c.Token)
		var token struct {
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
		}
		if json.Unmarshal([]byte(c.Token), &token) == nil {
			secrets = append(secrets, token.Access, token.Refresh)
		}
	}
	return slices.DeleteFunc(secrets, func(s string) bool { return s == "" })
}

// checkSealed fails closed if systemd did not build that root.
func checkSealed() error {
	for _, path := range []string{"/proc", "/etc/shadow", "/etc/bulwarkcp/panel.key", "/root"} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("this work does not start, because its sandbox is not active: %s is there", path)
		}
	}
	return nil
}
