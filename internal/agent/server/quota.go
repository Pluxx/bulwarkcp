package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsquota"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/render"
)

// quotaState says in which mode the limits are on. bulwarkcp-quota.service reads it at boot.
const quotaState = configDir + "/quota.json"

const quotaQuick = 30 * time.Second

func init() { Helpers["quota"] = quotaHelper }

// quotaJob is what the helper gets on stdin.
type quotaJob struct {
	Mode  string         `json:"mode,omitempty"`
	Sites []fsquota.Site `json:"sites,omitempty"`
	Limit int64          `json:"limit"`
}

type quotaResult struct {
	Mode    string        `json:"mode,omitempty"`
	Active  bool          `json:"active"`
	Problem string        `json:"problem,omitempty"`
	Uses    []fsquota.Use `json:"uses,omitempty"` // in the order of the sites
}

// quotaHelper runs as root outside of the sandbox, because the agent may not change file systems.
func quotaHelper(args []string) error {
	if len(args) != 1 || os.Geteuid() != 0 {
		return errors.New("usage, as root: quota status|on|off|clear|set|start")
	}
	var job quotaJob
	var in io.Reader = os.Stdin
	if args[0] == "start" { // at boot
		state, err := os.Open(quotaState)
		if err != nil {
			return err
		}
		defer state.Close()
		in = state
	}
	if err := json.NewDecoder(in).Decode(&job); err != nil {
		return err
	}
	mount, err := fsquota.FindHere(strings.TrimSuffix(render.SitesDir, "/"))
	if err != nil {
		return err
	}
	if args[0] == "start" {
		return mount.Start(job.Mode)
	}
	return answer(quotaWork(mount, args[0], job))
}

func quotaWork(mount fsquota.Mount, action string, job quotaJob) (out quotaResult, err error) {
	switch action {
	case "status":
		return quotaLook(mount, job.Sites)
	case "on":
		out.Mode, err = mount.On(job.Mode, job.Sites)
		return out, err
	case "off":
		if job.Mode != fsquota.Own { // others keep their numbers, and with them the limits
			if err := mount.Clear(job.Sites); err != nil {
				return out, err
			}
		}
		return out, mount.Off(job.Mode)
	case "clear":
		return out, mount.Clear(job.Sites)
	case "set":
		for _, site := range job.Sites {
			if err := mount.Set(site.UID, job.Limit); err != nil {
				return out, err
			}
		}
		return out, nil
	}
	return out, errors.New("unknown action")
}

func quotaLook(mount fsquota.Mount, sites []fsquota.Site) (out quotaResult, err error) {
	if out.Active, err = mount.Active(); err != nil {
		return out, err
	}
	if !out.Active {
		out.Problem, err = mount.Problem()
		return out, err
	}
	for _, site := range sites {
		use, err := mount.Get(site.UID)
		if err != nil {
			return out, err
		}
		out.Uses = append(out.Uses, use)
	}
	return out, nil
}

func runQuota(ctx context.Context, limit time.Duration, action string, job quotaJob) (out quotaResult, err error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	input, err := json.Marshal(job)
	if err != nil {
		return out, err
	}
	stdout := limitedBuffer{max: maxAnswer}
	_, err = exec.Host(ctx, exec.Cmd{Bin: exec.Self, Args: []string{"quota", action}, Stdin: bytes.NewReader(input), Stdout: &stdout},
		"NoNewPrivileges=yes", "PrivateNetwork=yes", "MemoryMax=256M", "IOSchedulingClass=idle", "Nice=10",
		"CapabilityBoundingSet=CAP_SYS_ADMIN CAP_SYS_RESOURCE CAP_DAC_OVERRIDE CAP_DAC_READ_SEARCH CAP_LINUX_IMMUTABLE CAP_FOWNER CAP_CHOWN")
	if err != nil {
		return out, fmt.Errorf("limits of the file system: %w", err)
	}
	var r proto.Response
	if err := json.Unmarshal(stdout.Bytes(), &r); err != nil {
		return out, fmt.Errorf("limits of the file system: %w", err)
	}
	if r.Error != nil {
		return out, r.Error
	}
	return out, json.Unmarshal(r.Output, &out)
}

// quotaMode is "" while the panel limits nothing.
func quotaMode() (string, error) {
	text, err := os.ReadFile(quotaState)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var saved quotaJob
	return saved.Mode, json.Unmarshal(text, &saved)
}

func (a *Agent) QuotaStatus(ctx context.Context, in ops.QuotaStatusIn) (out ops.QuotaStatusOut, err error) {
	out.Sites = []ops.QuotaUse{}
	mode, err := quotaMode()
	if err != nil {
		return out, err
	}
	sites, err := quotaSites()
	if err != nil {
		return out, err
	}
	found, err := runQuota(ctx, quotaQuick, "status", quotaJob{Sites: sites})
	if err != nil {
		return out, err
	}
	out.Active, out.Problem = found.Active && mode != "", found.Problem
	if !out.Active {
		return out, nil
	}
	if len(found.Uses) != len(sites) {
		return out, errors.New("limits of the file system: the answer is not complete")
	}
	for i, site := range sites {
		out.Sites = append(out.Sites, ops.QuotaUse{Site: site.Name, Used: found.Uses[i].Used, Limit: found.Uses[i].Limit})
	}
	return out, nil
}

// quotaUsers lists everybody who may have a limit, and where their files are: the sites, and those of which only the trash is left.
func quotaUsers() ([]fsquota.Site, error) {
	out, err := quotaSites()
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Folders = []string{render.SitesDir + out[i].Name}
	}
	const id = "????????-????????-"
	folders, err := filepath.Glob(trashDir + id + "*")
	if err != nil {
		return nil, err
	}
	for _, folder := range folders {
		name := filepath.Base(folder)[len(id):]
		i := slices.IndexFunc(out, func(s fsquota.Site) bool { return s.Name == name })
		if i >= 0 {
			out[i].Folders = append(out[i].Folders, folder)
			continue
		}
		if account, err := lookupSite(name); err == nil {
			out = append(out, fsquota.Site{Name: name, UID: account.uid, Folders: []string{folder}})
		}
	}
	return out, nil
}

func quotaSites() (out []fsquota.Site, err error) {
	sites, err := otherSites("")
	if err != nil {
		return nil, err
	}
	for _, site := range sites {
		account, err := lookupSite(site.Name)
		if err != nil {
			return nil, fmt.Errorf("user of the site %s: %w", site.Name, err)
		}
		out = append(out, fsquota.Site{Name: site.Name, UID: account.uid})
	}
	return out, nil
}

// quotaRefusals say what the owner can do.
var quotaRefusals = map[string]string{
	fsquota.ProblemFilesystem: "The file system that holds /srv/sites can't limit single users. This works with ext4 and XFS, but not in most containers.",
	fsquota.ProblemKernel:     "The kernel of this server lacks the module quota_v2. On Ubuntu, install the package linux-modules-extra for your kernel, such as linux-modules-extra-$(uname -r), and try again. Kernels for cloud servers often leave it out.",
	fsquota.ProblemPackage:    "The settings of this file system plan quotas, but they are not switched on. Finish their setup with the package quota (quotacheck and quotaon), or take usrquota out of /etc/fstab and restart the server.",
	fsquota.ProblemRestart:    "XFS switches quotas on only while it is mounted. Add the option uquota in /etc/fstab, or rootflags=uquota to the kernel's parameters if /srv/sites is on the root file system, and restart the server. The panel doesn't change how the server starts.",
}

func (a *Agent) QuotaSwitch(ctx context.Context, in ops.QuotaSwitchIn) (out ops.QuotaSwitchOut, err error) {
	unlock, err := a.locks.lock(ctx, "quota")
	if err != nil {
		return out, err
	}
	defer unlock()
	mode, err := quotaMode()
	if err != nil {
		return out, err
	}
	if !in.On {
		return out, quotaSwitchOff(ctx, mode)
	}
	found, err := runQuota(ctx, quotaQuick, "status", quotaJob{})
	if err != nil {
		return out, err
	}
	if found.Problem != "" {
		return out, proto.Errorf("conflict", "%s", quotaRefusals[found.Problem])
	}
	sites, err := quotaUsers()
	if err != nil {
		return out, err
	}
	if !found.Active {
		progress(ctx, "Counting the files of %d sites", len(sites))
	}
	limit := 25 * time.Minute
	if deadline, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(deadline)-time.Minute)
	}
	done, err := runQuota(ctx, limit, "on", quotaJob{Mode: mode, Sites: sites})
	if err != nil {
		return out, err
	}
	if err := quotaRemember(ctx, done.Mode); err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
		defer cancel()
		_, back := runQuota(undo, quotaQuick, "off", quotaJob{Mode: done.Mode})
		return out, errors.Join(err, back)
	}
	return out, nil
}

// quotaRemember has the limits come back at each boot, without a line in /etc/fstab. If that fails, the server starts without them.
func quotaRemember(ctx context.Context, mode string) error {
	state, err := json.Marshal(quotaJob{Mode: mode})
	if err != nil {
		return err
	}
	unit, err := render.QuotaUnitFile()
	if err != nil {
		return err
	}
	return changePackUnits(ctx, func(tx *fsx.Txn) error {
		if _, err := tx.Write(quotaState, append(state, '\n'), 0o600, 0); err != nil {
			return err
		}
		if mode == fsquota.Given {
			return nil
		}
		if err := writeRendered(tx, unit); err != nil {
			return err
		}
		return errors.Join(systemctl(ctx, "daemon-reload"), systemctl(ctx, "enable", render.QuotaUnit))
	})
}

func quotaSwitchOff(ctx context.Context, mode string) error {
	if mode == "" {
		return nil
	}
	users, err := quotaUsers()
	if err != nil {
		return err
	}
	if _, err := runQuota(ctx, quotaQuick, "off", quotaJob{Mode: mode, Sites: users}); err != nil {
		return err
	}
	if exists(render.UnitDir + render.QuotaUnit) {
		if err := systemctl(ctx, "disable", render.QuotaUnit); err != nil {
			return err
		}
	}
	return errors.Join(removeIfThere(render.UnitDir+render.QuotaUnit), removeIfThere(quotaState), systemctl(ctx, "daemon-reload"))
}

func (a *Agent) QuotaSet(ctx context.Context, in ops.QuotaSetIn) (out ops.QuotaSetOut, err error) {
	mode, err := quotaMode()
	if err != nil {
		return out, err
	}
	if mode == "" {
		return out, proto.Errorf("conflict", "storage limits are not switched on")
	}
	if _, err := readSite(in.Site); err != nil {
		return out, err
	}
	account, err := lookupSite(in.Site)
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "quota") // against switching the limits off at the same time
	if err != nil {
		return out, err
	}
	defer unlock()
	if mode, err := quotaMode(); err != nil || mode == "" {
		return out, errors.Join(err, proto.Errorf("conflict", "storage limits are not switched on"))
	}
	raises.Lock()
	defer raises.Unlock()
	if raises.of[in.Site] != nil {
		return out, proto.Errorf("conflict", "a dump or restore of this site needs its present limit")
	}
	return out, setQuota(ctx, account.uid, in.LimitBytes)
}

func setQuota(ctx context.Context, uid int, limit int64) error {
	_, err := runQuota(ctx, quotaQuick, "set", quotaJob{Sites: []fsquota.Site{{UID: uid}}, Limit: limit})
	return err
}

// forgetQuota is for a user who is about to be deleted: the next one could get the number.
func forgetQuota(ctx context.Context, site string) error {
	mode, err := quotaMode()
	if err != nil || mode == "" {
		return err
	}
	account, err := lookupSite(site)
	if errors.As(err, new(user.UnknownUserError)) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = runQuota(ctx, quotaQuick, "clear", quotaJob{Sites: []fsquota.Site{{UID: account.uid}}})
	return err
}

// raises are limits that are higher for as long as a dump or restore writes. If the agent is killed meanwhile, the panel's next count puts
// them right.
var raises = struct {
	sync.Mutex
	of map[string]*raise
}{of: map[string]*raise{}}

type raise struct {
	base, used, extra int64
	holders           int
}

// limit has a bound besides extra: a site that filled the room of earlier raises doesn't get the same again on top of it.
func (r *raise) limit() int64 {
	return min(max(r.base, r.used), r.base+r.extra) + r.extra
}

const roomSpare = 1 << 20

// giveRoom raises the limit of a site by what need says, which learns the present limit. A site without one stays without.
func giveRoom(ctx context.Context, site string, need func(limit int64) (int64, error)) (done func(), err error) {
	nothing := func() {}
	mode, err := quotaMode()
	if err != nil || mode == "" {
		return nothing, err
	}
	account, err := lookupSite(site)
	if err != nil {
		return nothing, err
	}
	raises.Lock()
	defer raises.Unlock()
	now := raise{}
	if r := raises.of[site]; r != nil {
		now = *r
	} else {
		found, err := runQuota(ctx, quotaQuick, "status", quotaJob{Sites: []fsquota.Site{{UID: account.uid}}})
		if err != nil {
			return nothing, err
		}
		if len(found.Uses) == 1 { // none while the limits are not in force
			now.base, now.used = found.Uses[0].Limit, found.Uses[0].Used
		}
	}
	more := int64(0)
	if now.base > 0 {
		if more, err = need(now.base); err != nil {
			return nothing, err
		}
		more += roomSpare
		now.extra += more
		if err := setQuota(ctx, account.uid, now.limit()); err != nil {
			return nothing, err
		}
	}
	now.holders++
	raises.of[site] = &now
	return func() { takeRoom(ctx, site, account.uid, more) }, nil
}

func takeRoom(ctx context.Context, site string, uid int, more int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	raises.Lock()
	defer raises.Unlock()
	r := raises.of[site]
	r.extra, r.holders = r.extra-more, r.holders-1
	limit, others := r.base, r.holders > 0
	if others {
		limit = r.limit()
	} else {
		delete(raises.of, site)
	}
	if r.base == 0 {
		return
	}
	if err := setQuota(ctx, uid, limit); err != nil { // the next count puts it right
		progress(ctx, "The storage limit of the site is too high until the next count: %v", err)
	}
}

const siteFull = "The storage of this site is full. Delete files that nobody needs, or ask the administrator of the server for more."

// overQuota recognizes the limit in errors of the agent itself, of its helpers and of programs such as git and npm.
func overQuota(err error) bool {
	if errors.Is(err, syscall.EDQUOT) {
		return true
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "disk quota exceeded") || strings.Contains(text, "edquot")
}
