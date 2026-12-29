package server

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
)

func TestBackupEnvironmentIsLimited(t *testing.T) {
	for _, name := range []string{"LD_PRELOAD", "RESTIC_PASSWORD_COMMAND", "RESTIC_REPOSITORY", "PATH", "aws_access_key_id"} {
		if err := (resticJob{Site: "demo", Env: []ops.Env{{Name: name}}}).check(); err == nil || err.Error() == "there is no site named demo" {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Whatever is bound here, a site can read through a race with restic.
func TestSealedUnitsHoldOneSite(t *testing.T) {
	always := []string{
		"/usr/lib/", "/lib64", "/etc/ssl/certs/ca-certificates.crt", "/etc/hosts", "/etc/nsswitch.conf", "/etc/resolv.conf", "/etc/passwd", "/etc/group",
	}
	restic := append(slices.Clone(always), "/usr/bin/restic", "/var/cache/bulwarkcp-restic", "/var/lib/bulwarkcp-backups/repo")
	rclone := append(slices.Clone(always), "/usr/bin/restic", "/var/cache/bulwarkcp-restic", "/opt/bulwarkcp/rclone/rclone")
	site := []string{"/srv/sites/demo/app", "/srv/sites/demo/backups", "/etc/bulwarkcp/sites/demo.json"}
	for name, test := range map[string]struct {
		unit    sealedUnit
		paths   []string
		offline bool
	}{
		"backup":       {resticUnit(resticJob{Action: "backup", Site: "demo", Repository: "local:repo"}), append(site, restic...), true},
		"dump":         {resticUnit(resticJob{Action: "dump", Site: "demo", Repository: "local:repo"}), restic, true},
		"list":         {resticUnit(resticJob{Action: "list", Site: "demo", Repository: "local:repo"}), restic, true},
		"prepare":      {resticUnit(resticJob{Action: "prepare", Site: "demo", Repository: "local:repo"}), restic, true},
		"stack save":   {resticUnit(resticJob{Action: "save", Stack: "demo", Repository: "local:repo"}), restic, true},
		"stack load":   {resticUnit(resticJob{Action: "load", Stack: "demo", Repository: "local:repo"}), restic, true},
		"cloud save":   {resticUnit(resticJob{Action: "save", Stack: "demo", Repository: "gdrive:x"}), rclone, false},
		"cloud backup": {resticUnit(resticJob{Action: "backup", Site: "demo", Repository: "gdrive:x"}), append(site, rclone...), false},
		"panel":        {resticUnit(resticJob{Action: "panel", Panel: true, Repository: "local:repo"}), append(slices.Clone(restic), panelStage), true},
		"panel dump":   {resticUnit(resticJob{Action: "dump", Panel: true, Repository: "local:repo"}), restic, true},
		"cloud list":   {resticUnit(resticJob{Action: "list", Site: "demo", Repository: "onedrive:x"}), rclone, false},
	} {
		props, err := test.unit.props()
		if err != nil || !slices.Contains(props, "TemporaryFileSystem=/:ro") || !slices.Contains(props, "MountAPIVFS=no") {
			t.Fatal(props, err)
		}
		readsSite := len(test.unit.site) > 0
		if readsSite != strings.HasSuffix(name, "backup") {
			t.Errorf("%s: reads the site: %v", name, readsSite)
		}
		if config := slices.ContainsFunc(props, func(p string) bool { return strings.Contains(p, rcloneFolder) }); config != (test.unit.rclone && !readsSite) {
			t.Errorf("%s: a folder for the configuration of rclone: %v", name, config)
		}
		if slices.Contains(props, "PrivateNetwork=yes") != test.offline {
			t.Errorf("%s: offline is not %v", name, test.offline)
		}
		if closed := slices.ContainsFunc(props, func(p string) bool { return strings.HasPrefix(p, "IPAddressDeny=0.0.0.0/8 127.0.0.0/8 ") }); closed == test.offline {
			t.Errorf("%s: the server itself is closed: %v", name, closed)
		}
		if strings.HasPrefix(test.unit.job.(resticJob).Repository, "local:") && !slices.Contains(props, "InaccessiblePaths=-"+localBackups+"/repo/panel") {
			t.Errorf("%s: the panel's own backup is reachable", name)
		}
		for _, p := range props {
			if strings.HasPrefix(p, "InaccessiblePaths=") {
				continue
			}
			_, bound, _ := strings.Cut(p, "Paths=")
			for path := range strings.FieldsSeq(bound) {
				path, _, _ = strings.Cut(strings.TrimPrefix(path, "-"), ":")
				if !slices.ContainsFunc(test.paths, func(a string) bool { return path == a || strings.HasSuffix(a, "/") && strings.HasPrefix(path, a) }) {
					t.Errorf("%s: %s is reachable", name, path)
				}
			}
		}
	}
}

// A restore reads only: if it succeeds after one that was cut off, the lock of that one is still there.
func TestReadingKeepsTheMarkOfALock(t *testing.T) {
	for action, stays := range map[string]bool{"dump": true, "load": true, "backup": false} {
		job := resticJob{Action: action, Repository: "local:" + t.Name() + action, CutOff: true}
		if err := markIn(t, job); err != nil {
			t.Skip("needs the cache folder: ", err)
		}
		if err := job.ended(nil); err != nil {
			t.Fatal(err)
		}
		if exists(job.unfinishedMark()) != stays {
			t.Errorf("%s: the mark stays: %v", action, !stays)
		}
	}
}

func markIn(t *testing.T, job resticJob) error {
	t.Helper()
	if err := os.MkdirAll(resticCache, 0o700); err != nil {
		return err
	}
	t.Cleanup(func() { _ = os.Remove(job.unfinishedMark()) })
	return os.WriteFile(job.unfinishedMark(), nil, 0o600)
}

// The backup is the one action whose files a site can link to, so its settings must not need a file.
func TestCloudBackupKeepsSecretsInMemory(t *testing.T) {
	job := resticJob{Action: "backup", Site: "demo", Repository: "gdrive:x", Cloud: []ops.CloudAccount{{ClientID: "id", ClientSecret: "client-secret", Token: cloudToken}}}
	env, err := job.rcloneEnv()
	if err != nil || !slices.Contains(env, "RCLONE_CONFIG=/dev/null") || !slices.Contains(env, "RCLONE_CONFIG_TARGET_TOKEN="+cloudToken) {
		t.Error(env, err)
	}
	job.Action = "list"
	if env, err = job.rcloneEnv(); err != nil || !slices.Contains(env, "RCLONE_CONFIG="+rcloneConfig) || len(env) != 2 {
		t.Error(env, err)
	}
}

func TestZipsLieOutsideOfRepositories(t *testing.T) {
	folder, ok := localZips("local:repo", "demo")
	repository, _ := localRepository("local:repo")
	if !ok || folder != "/var/lib/bulwarkcp-backups/.zip/repo/demo" || strings.HasPrefix(folder, repository) {
		t.Error(folder, ok)
	}
	if _, ok := localZips("gdrive:repo", "demo"); ok {
		t.Error("a target far away has no folder here")
	}
}

func TestCloudNeedsAnAccount(t *testing.T) {
	account := []ops.CloudAccount{{ClientID: "id"}}
	for repository, cloud := range map[string][]ops.CloudAccount{"gdrive:x": nil, "onedrive:x": nil, "local:x": account, "s3:https://s3.test/x": account} {
		if err := checkStorage(repository, nil, cloud); err == nil {
			t.Errorf("%s was accepted with %d accounts", repository, len(cloud))
		}
	}
	if err := errors.Join(checkStorage("gdrive:x", nil, account), checkStorage("local:x", nil, nil)); err != nil {
		t.Error(err)
	}
}

func TestMatchSnapshot(t *testing.T) {
	list := []ops.Snapshot{{ID: "aaaaaaaa11"}, {ID: "aaaaaaaa22"}, {ID: "bbbbbbbb33"}}
	if id, err := matchSnapshot(list, "bbbbbbbb"); err != nil || id != "bbbbbbbb33" {
		t.Error(id, err)
	}
	for _, prefix := range []string{"aaaaaaaa", "cccccccc"} {
		if id, err := matchSnapshot(list, prefix); err == nil {
			t.Errorf("%s matched %s", prefix, id)
		}
	}
}

func TestBackupLog(t *testing.T) {
	var log backupLog
	for _, line := range []string{
		`{"message_type":"status","percent_done":0.5}`,
		`not json`,
		`{"message_type":"summary","snapshot_id":"abc","total_bytes_processed":7,"total_files_processed":2}`,
	} {
		log.line(line)
	}
	if log.Snapshot != "abc" || log.Bytes != 7 || log.Files != 2 {
		t.Errorf("%+v", log)
	}
}

func TestUnreachableStorageIsNotEmpty(t *testing.T) {
	const question = "\nIs there a repository at the following location?\nrest:https://backup.test/x/"
	for reason, empty := range map[string]bool{
		"Fatal: unable to open config file: <config/> does not exist":                                                        true,
		"Fatal: unable to open config file: Stat: The specified key does not exist.":                                         true,
		"Fatal: unable to open config file: stat /var/backups/x/config: no such file or directory":                           true,
		`Fatal: unable to open config file: Head "https://backup.test/x/config": dial tcp: lookup backup.test: no such host`: false,
		`Fatal: unable to open config file: Head "https://backup.test/x/config": connect: connection refused`:                false,
		"Fatal: unable to open config file: unexpected HTTP response (401): 401 Unauthorized":                                false,
	} {
		if got := neverUsed(&exec.Error{Code: 1, Output: reason + question}); got != empty {
			t.Errorf("%s: got %v", reason, got)
		}
	}
	if neverUsed(nil) || !neverUsed(&exec.Error{Code: 10}) {
		t.Error("exit code 10 means a missing repository, success doesn't")
	}
}

func TestStorageIsHere(t *testing.T) {
	for output, want := range map[string]bool{
		`Fatal: Head "https://:***@here.test:9/config": dial tcp 127.0.0.1:9: i/o timeout`:   true,
		`dial tcp [::1]:443: connect: operation not permitted`:                               true,
		`dial tcp [::ffff:169.254.169.254]:80: i/o timeout`:                                  true,
		`bulwarkcp-agent: ` + validate.ErrStorageIsHere.Error():                              true,
		`dial tcp 192.168.1.5:9: i/o timeout`:                                                false,
		`dial tcp: lookup here.test on 127.0.0.53:53: no such host`:                          false,
		`dial tcp 203.0.113.9:443: connect: connection refused, 127.0.0.1:9 is not involved`: false,
	} {
		if got := storageIsHere(output); got != want {
			t.Errorf("%s: %v", output, got)
		}
	}
}

func TestCheckStorageHost(t *testing.T) {
	names := map[string][]string{
		"here.test": {"127.0.0.1", "::1"}, "metadata.test": {"169.254.169.254"}, "both.test": {"127.0.0.1", "192.168.1.5"}, "nas.test": {"192.168.1.5"}, "empty.test": {},
	}
	lookup := func(_ context.Context, _, host string) (out []netip.Addr, err error) {
		found, ok := names[host]
		if !ok {
			return nil, errors.New("no such host")
		}
		for _, a := range found {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	}
	for repository, refused := range map[string]bool{
		"rest:https://here.test:8000/a/": true, "s3:https://here.test:9000/bucket": true, "s3:https://metadata.test/bucket": true,
		"s3:https://both.test/bucket": false, "rest:https://nas.test/": false, "rest:https://empty.test/": false, "rest:https://unknown.test/": false,
		"b2:here.test:x": false, "gdrive:here.test": false, "onedrive:x": false, "local:here": false, "rest:https://%zz/": false,
		"sftp://me@here.test:23/a": true, "sftp://me@nas.test/a": false,
	} {
		if err := checkStorageHost(t.Context(), repository, lookup); errors.Is(err, validate.ErrStorageIsHere) != refused || (err != nil) != refused {
			t.Errorf("%s: %v", repository, err)
		}
	}
}

func TestCurrentKey(t *testing.T) {
	list := `[{"current":false,"id":"11aa","userName":"root"},{"current":true,"id":"22bb","userName":"root","hostName":"x","created":"2026-12-26 04:00:00"}]`
	if id, err := currentKey([]byte(list)); err != nil || id != "22bb" {
		t.Error(id, err)
	}
	for _, odd := range []string{`[]`, `{}`, `[{"current":true}]`} { // never another key than the old one
		if id, err := currentKey([]byte(odd)); err == nil {
			t.Error(odd, id)
		}
	}
}
