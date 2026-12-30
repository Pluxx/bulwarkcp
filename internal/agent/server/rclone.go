package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
)

// rclone runs only inside a sealed unit, started by restic or by this helper. It gets its configuration, with the token, in a file in the
// private memory of that unit, where it also leaves a new token. A unit that reads a site has no such file: the site could link to
// it. There the same settings are in the environment, and a new token is lost. The old one stays valid.
const (
	rcloneFolder = "/run/bulwarkcp-rclone"
	rcloneConfig = rcloneFolder + "/rclone.conf"
	remoteName   = "target"
)

func isCloud(repository string) bool {
	kind := validate.RepositoryKind(repository)
	return kind == "gdrive" || kind == "onedrive"
}

// signInRefused looks for what Google and Microsoft answer to a token or app they don't accept (RFC 6749, section 5.2). A failed
// connection has none of these words.
var refusedSignIn = lazyre.New(`\b(invalid_grant|invalid_client|unauthorized_client|interaction_required|InvalidAuthenticationToken)\b`)

func signInRefused(output string) bool { return refusedSignIn.MatchString(output) }

// storage is a target as rclone sees it.
type storage struct {
	Repository string
	Env        []ops.Env
	Cloud      []ops.CloudAccount
}

func (s storage) value(name string) string {
	for _, e := range s.Env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}

// settings returns the options of the remote, and the folder of the target below it.
func (s storage) settings() (options [][2]string, folder string, err error) {
	kind, address, _ := strings.Cut(s.Repository, ":")
	var values [][2]string
	switch kind {
	case "gdrive", "onedrive":
		if len(s.Cloud) != 1 {
			return nil, "", errors.New("the account of the cloud storage is missing")
		}
		values, folder = cloudValues(kind, s.Cloud[0], backupRights), address
	case "s3":
		if values, folder, err = s.s3(address); err != nil {
			return nil, "", err
		}
	case "b2":
		values = [][2]string{{"type", "b2"}, {"account", s.value("B2_ACCOUNT_ID")}, {"key", s.value("B2_ACCOUNT_KEY")}, {"hard_delete", "true"}}
		folder = strings.Trim(strings.Replace(address, ":", "/", 1), "/")
	default:
		return nil, "", fmt.Errorf("ZIP files can't be stored at a target of the kind %s", kind)
	}
	options, err = checkedOptions(values)
	return options, folder, err
}

func checkedOptions(values [][2]string) (options [][2]string, err error) {
	for _, v := range values {
		if v[1] == "" {
			continue
		}
		// The token is JSON and has its own rule, the scopes are ours, and the endpoint comes from an address that was read already.
		if v[0] != "token" && v[0] != "access_scopes" && v[0] != "endpoint" && validate.CloudCredential(v[1]) != nil {
			return nil, fmt.Errorf("the value for %s has signs that rclone can't take", v[0])
		}
		options = append(options, v)
	}
	return options, nil
}

func renderRclone(options [][2]string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s]\n", remoteName)
	for _, o := range options {
		fmt.Fprintf(&b, "%s = %s\n", o[0], o[1])
	}
	return b.String()
}

// rcloneEnv holds the settings without a file. With the null device rclone keeps its configuration in memory.
func rcloneEnv(options [][2]string) []string {
	env := []string{"RCLONE_CONFIG=" + os.DevNull}
	for _, o := range options {
		env = append(env, "RCLONE_CONFIG_"+strings.ToUpper(remoteName+"_"+o[0])+"="+o[1])
	}
	return env
}

// cloudRights is what rclone asks Google and Microsoft for, and the further options at Google.
type cloudRights struct {
	google, microsoft string
	googleOptions     [][2]string
}

var (
	// Without the trash, because deleted backups would fill the drive for another 30 days.
	backupRights = cloudRights{google: "drive.file", microsoft: "Files.ReadWrite offline_access", googleOptions: [][2]string{{"use_trash", "false"}}}
	// A person's own drive, which the panel only reads. Shortcuts can lead in circles, and files that Google takes for malware stay there.
	driveRights = cloudRights{google: "drive.readonly", microsoft: "Files.Read offline_access", googleOptions: [][2]string{
		{"skip_shortcuts", "true"}, {"acknowledge_abuse", "false"}, {"export_formats", "docx,xlsx,pptx,svg"},
	}}
)

func cloudValues(kind string, c ops.CloudAccount, rights cloudRights) [][2]string {
	values := [][2]string{{"client_id", c.ClientID}, {"client_secret", c.ClientSecret}, {"token", c.Token}}
	if kind == "gdrive" {
		return append(append(values, [][2]string{{"type", "drive"}, {"scope", rights.google}}...), rights.googleOptions...)
	}
	values = append(values, [][2]string{{"type", "onedrive"}, {"drive_id", c.Drive}, {"drive_type", c.DriveType}, {"access_scopes", rights.microsoft}}...)
	if c.Tenant != "" {
		login := "https://login.microsoftonline.com/" + c.Tenant + "/oauth2/v2.0/"
		values = append(values, [][2]string{{"auth_url", login + "authorize"}, {"token_url", login + "token"}}...)
	}
	return values
}

var awsHost = lazyre.New(`\As3[.-](?:dualstack\.)?([a-z0-9-]+)\.amazonaws\.com\z`)

func (s storage) s3(address string) (values [][2]string, folder string, err error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, "", errors.New("the address of the storage can't be read")
	}
	folder = strings.Trim(u.Path, "/")
	if folder == "" {
		return nil, "", errors.New("the address of the storage names no bucket")
	}
	region := s.value("AWS_DEFAULT_REGION")
	if region == "" {
		region = s.value("AWS_REGION")
	}
	provider := "Other"
	if m := awsHost.FindStringSubmatch(u.Hostname()); m != nil || u.Hostname() == "s3.amazonaws.com" {
		provider = "AWS"
		if region == "" && m != nil {
			region = m[1]
		}
	}
	return [][2]string{
		{"type", "s3"}, {"provider", provider}, {"endpoint", u.Scheme + "://" + u.Host}, {"region", region}, {"no_check_bucket", "true"},
		{"access_key_id", s.value("AWS_ACCESS_KEY_ID")}, {"secret_access_key", s.value("AWS_SECRET_ACCESS_KEY")}, {"session_token", s.value("AWS_SESSION_TOKEN")},
	}, folder, nil
}

// configure writes the configuration into the private memory of the unit.
func (s storage) configure() error {
	options, _, err := s.settings()
	if err != nil {
		return err
	}
	return writeRcloneConfig(options)
}

func writeRcloneConfig(options [][2]string) error {
	return os.WriteFile(rcloneConfig, []byte(renderRclone(options)), 0o600) //nolint:forbidigo // a file system of this unit only, see checkSealed
}

// changedToken returns the token that rclone wrote back, or "" if it is still the same.
func changedToken(cloud []ops.CloudAccount) string {
	if len(cloud) == 0 {
		return ""
	}
	config, err := os.ReadFile(rcloneConfig)
	if err != nil {
		return ""
	}
	return newToken(string(config), cloud[0].Token)
}

func newToken(config, old string) string {
	for line := range strings.Lines(config) {
		key, value, _ := strings.Cut(line, "=")
		value = strings.TrimSpace(value)
		if strings.TrimSpace(key) == "token" && value != old && validate.CloudToken(value) == nil {
			return value
		}
	}
	return ""
}

// rcloneJob: File is on this server, Names are below Folder of the target.
type rcloneJob struct {
	Action string // put, get, list or delete
	storage
	Site   string
	Folder string
	File   string
	Names  []string
}

func init() { Helpers["rclone"] = rcloneHelper }

func rcloneHelper([]string) error {
	if err := checkSealed(); err != nil {
		return err
	}
	var j rcloneJob
	if err := json.NewDecoder(os.Stdin).Decode(&j); err != nil {
		return err
	}
	ctx, stop := helperContext()
	defer stop()
	if err := checkStorageHost(ctx, j.Repository, net.DefaultResolver.LookupNetIP); err != nil {
		return err
	}
	if err := j.configure(); err != nil {
		return err
	}
	out, err := j.run(ctx)
	if err != nil {
		return err
	}
	out.Token = changedToken(j.Cloud)
	return json.NewEncoder(os.Stdout).Encode(out)
}

func (j rcloneJob) run(ctx context.Context) (out ops.BackupZipListOut, err error) {
	out.Files = []ops.StoredFile{}
	_, folder, err := j.settings()
	if err != nil {
		return out, err
	}
	remote := func(name string) string { return remoteName + ":" + folder + "/" + j.Folder + name }
	switch j.Action {
	case "put": // rclone compares size and checksum with the copy itself
		_, err = j.rclone(ctx, nil, nil, "copyto", "--immutable", "--", j.File, remote("/"+j.Names[0]))
	case "get":
		_, err = j.rclone(ctx, nil, nil, "copyto", "--", remote("/"+j.Names[0]), j.File)
	case "delete":
		for _, name := range j.Names {
			// 3 and 4: it is gone already
			if _, err = j.rclone(ctx, nil, map[int]bool{3: true, 4: true}, "deletefile", "--", remote("/"+name)); err != nil {
				return out, err
			}
		}
	case "list":
		var list helperAnswer
		// 3: nothing was stored there yet
		_, err = j.rclone(ctx, &list, map[int]bool{3: true}, "lsjson", "--files-only", "--no-modtime", "--no-mimetype", "--include", "/"+j.Site+"-*.zip", "--", remote(""))
		if err != nil {
			return out, err
		}
		out.Files, err = listedFiles(list.Bytes(), j.Site)
	default:
		err = errors.New("unknown action")
	}
	return out, err
}

// maxStored is far more than a plan can keep.
const maxStored = 10_000

// listedFiles reads the answer of "rclone lsjson". It is only the start of a list if the folder is missing.
func listedFiles(answer []byte, site string) ([]ops.StoredFile, error) {
	files := []ops.StoredFile{}
	var found []struct {
		Name string
		Size int64
	}
	if text := bytes.TrimSpace(answer); len(text) == 0 || bytes.Equal(text, []byte("[")) || bytes.Equal(text, []byte("[\n]")) {
		return files, nil
	}
	if err := json.Unmarshal(answer, &found); err != nil {
		return nil, fmt.Errorf("list of the storage: %w", err)
	}
	for _, f := range found {
		if validate.ZipName(f.Name) == nil && strings.HasPrefix(f.Name, site+"-") {
			files = append(files, ops.StoredFile{Name: f.Name, Size: f.Size})
		}
	}
	if len(files) > maxStored {
		return nil, fmt.Errorf("the storage has more than %d ZIP files of this site; remove old ones there", maxStored)
	}
	return files, nil
}

func (j rcloneJob) rclone(ctx context.Context, stdout *helperAnswer, okExit map[int]bool, command string, args ...string) (string, error) {
	cmd := exec.Cmd{
		Bin: exec.Rclone,
		Args: append([]string{
			command, "--config", rcloneConfig, "--cache-dir", rcloneFolder + "/cache", "--transfers", "1", "--checkers", "2", "--buffer-size", "4M",
			"--stats", "5s", "--stats-one-line", "--stats-log-level", "NOTICE",
		}, args...),
		Log: func(line string) { note("%s", line) }, OKExit: okExit,
	}
	if stdout != nil {
		cmd.Stdout = stdout
	}
	return exec.Run(ctx, cmd)
}
