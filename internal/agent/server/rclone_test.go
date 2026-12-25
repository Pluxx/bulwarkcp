package server

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/ops"
)

const cloudToken = `{"access_token":"first-access","token_type":"Bearer","refresh_token":"first-refresh","expiry":"2026-12-25T10:00:00Z"}`

func TestRcloneConfig(t *testing.T) {
	account := ops.CloudAccount{ClientID: "id", ClientSecret: "top-secret", Token: cloudToken}
	business := account
	business.Tenant, business.Drive, business.DriveType = "72f988bf-86f1-41af-91ab-2d7cd011db47", "b!abc", "business"
	keys := []ops.Env{{Name: "AWS_ACCESS_KEY_ID", Value: "key"}, {Name: "AWS_SECRET_ACCESS_KEY", Value: "a/b+c="}}
	for name, test := range map[string]struct {
		storage storage
		folder  string
		lines   []string
	}{
		"google":    {storage{"gdrive:My/folder", nil, []ops.CloudAccount{account}}, "My/folder", []string{"type = drive", "scope = drive.file", "use_trash = false", "token = " + cloudToken}},
		"microsoft": {storage{"onedrive:x", nil, []ops.CloudAccount{business}}, "x", []string{"type = onedrive", "drive_id = b!abc", "drive_type = business", "token_url = https://login.microsoftonline.com/72f988bf-86f1-41af-91ab-2d7cd011db47/oauth2/v2.0/token"}},
		"aws":       {storage{"s3:https://s3.eu-central-1.amazonaws.com/bucket/sub", keys, nil}, "bucket/sub", []string{"provider = AWS", "region = eu-central-1", "secret_access_key = a/b+c="}},
		"other s3":  {storage{"s3:https://minio.test:9000/bucket", keys, nil}, "bucket", []string{"provider = Other", "endpoint = https://minio.test:9000", "no_check_bucket = true"}},
		"b2":        {storage{"b2:bucket:sub", []ops.Env{{Name: "B2_ACCOUNT_ID", Value: "a"}, {Name: "B2_ACCOUNT_KEY", Value: "k"}}, nil}, "bucket/sub", []string{"type = b2", "account = a", "key = k"}},
	} {
		options, folder, err := test.storage.settings()
		config, env := renderRclone(options), rcloneEnv(options)
		if err != nil || folder != test.folder {
			t.Errorf("%s: folder %q, %v", name, folder, err)
		}
		if !strings.HasPrefix(config, "["+remoteName+"]\n") || strings.Count(config, "[") != 1+strings.Count(cloudToken, "[") {
			t.Errorf("%s: %s", name, config)
		}
		for _, line := range test.lines {
			if !strings.Contains(config, "\n"+line+"\n") {
				t.Errorf("%s: %q is missing in\n%s", name, line, config)
			}
			key, value, _ := strings.Cut(line, " = ")
			if want := "RCLONE_CONFIG_TARGET_" + strings.ToUpper(key) + "=" + value; !slices.Contains(env, want) {
				t.Errorf("%s: %q is missing in the environment", name, want)
			}
		}
	}
	for name, s := range map[string]storage{
		"second option": {"b2:bucket", []ops.Env{{Name: "B2_ACCOUNT_KEY", Value: "k\ntype = local"}}, nil},
		"no bucket":     {"s3:https://minio.test/", keys, nil},
		"rest":          {"rest:https://backup.test/", nil, nil},
		"local":         {"local:x", nil, nil},
		"no account":    {"gdrive:x", nil, nil},
	} {
		if options, _, err := s.settings(); err == nil {
			t.Errorf("%s was accepted: %s", name, options)
		}
	}
}

func TestNewToken(t *testing.T) {
	changed := strings.ReplaceAll(cloudToken, "first", "second")
	for config, want := range map[string]string{
		"[target]\ntoken = " + cloudToken + "\n":        "",
		"[target]\ntype = drive\ntoken = " + changed:    changed,
		"[target]\ntoken = {\"access_token\":\"\"}\n":   "",
		"[target]\ntype = drive\nclient_secret = xyz\n": "",
	} {
		if got := newToken(config, cloudToken); got != want {
			t.Errorf("%s: %s", config, got)
		}
	}
}

func TestRefusedSignIn(t *testing.T) {
	for output, want := range map[string]bool{
		`couldn't fetch token: invalid_grant: maybe token expired? - try refreshing with "rclone config reconnect target:"`: true,
		`oauth2: "invalid_client" "AADSTS7000222: The provided client secret keys for app are expired."`:                    true,
		`Get "https://graph.microsoft.com/v1.0/drives/x/root": dial tcp: lookup graph.microsoft.com: no such host`:          false,
		`googleapi: Error 403: The user's Drive storage quota has been exceeded., storageQuotaExceeded`:                     false,
		`oauth2: cannot fetch token: 503 Service Unavailable`:                                                               false,
	} {
		if signInRefused(output) != want {
			t.Errorf("%s: want %v", output, want)
		}
	}
}

func TestSecretsAreHidden(t *testing.T) {
	account := ops.CloudAccount{ClientSecret: "client-secret", Token: cloudToken}
	hide := hider(storageSecrets([]ops.Env{{Name: "AWS_SECRET_ACCESS_KEY", Value: "storage-key"}, {Name: "AWS_REGION", Value: "eu"}}, []ops.CloudAccount{account}))
	got := hide.Replace("client-secret storage-key first-access first-refresh eu " + cloudToken)
	if want := "[hidden] [hidden] [hidden] [hidden] eu [hidden]"; got != want {
		t.Error(got)
	}
}

func TestListedFiles(t *testing.T) {
	for answer, want := range map[string]int{
		"": 0, "[\n]\n": 0, "[\n": 0,
		`[{"Name":"demo-20261225T100000Z.zip","Size":7},{"Name":"holiday.jpg","Size":1},{"Name":"../demo-20261225T100000Z.zip","Size":1},{"Name":"demo2-20261225T100000Z.zip","Size":1}]`: 1,
	} {
		if files, err := listedFiles([]byte(answer), "demo"); err != nil || len(files) != want {
			t.Errorf("%q: %v, %v", answer, files, err)
		}
	}
	if _, err := listedFiles([]byte(`[{"Name":`), "demo"); err == nil {
		t.Error("half an answer must not look like a shorter list")
	}
	many := strings.Repeat(`{"Name":"demo-20261225T100000Z.zip","Size":7},`, maxStored)
	if _, err := listedFiles([]byte("["+strings.TrimSuffix(many, ",")+"]"), "demo"); err != nil {
		t.Error(err)
	}
	if _, err := listedFiles([]byte("["+many+many[:strings.Index(many, "}")+1]+"]"), "demo"); err == nil {
		t.Error("no limit")
	}
}

func TestHelperAnswerIsLimited(t *testing.T) {
	for size, ok := range map[int64]bool{maxHelperAnswer: true, maxHelperAnswer + 1: false} {
		var a helperAnswer
		_, err := io.Copy(&a, io.LimitReader(neverEnding{}, size)) // as os/exec does it
		if ok != (err == nil) || !ok && !errors.Is(err, errLongAnswer) || len(a.Bytes()) > maxHelperAnswer {
			t.Errorf("%d bytes: %d kept, %v", size, len(a.Bytes()), err)
		}
	}
}

type neverEnding struct{}

func (neverEnding) Read(p []byte) (int, error) { return len(p), nil }

func TestOfferedRclone(t *testing.T) {
	for answer, ok := range map[string]bool{
		"rclone v1.76.1\n": true, "rclone v1.77.0": true, "rclone v2.0.0": true, "rclone v1.76.0": false, "rclone v1.9.9": false,
		"rclone v1.76.1/../../x": false, "<html>": false, "": false, "rclone v1.76.1-beta": false,
	} {
		if version, err := offeredRclone([]byte(answer)); (err == nil) != ok {
			t.Errorf("%q: %q, %v", answer, version, err)
		}
	}
}

func TestListedSum(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	list := sum + "  rclone-v1.76.1-linux-amd64.zip\n" + strings.Repeat("cd", 32) + "  rclone-v1.76.1-linux-amd64.zip.torrent\n"
	if got, err := listedSum([]byte(list), "rclone-v1.76.1-linux-amd64.zip"); err != nil || got != sum {
		t.Error(got, err)
	}
	if got, err := listedSum([]byte(list), "rclone-v1x76.1-linux-amd64.zip"); err == nil {
		t.Error(got)
	}
}

func TestZipMember(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.zip")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, _ := z.Create("r/rclone")
	_, _ = w.Write(make([]byte, 1000))
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if data, err := zipMember(file, "r/rclone", 1000); err != nil || len(data) != 1000 {
		t.Error(len(data), err)
	}
	if _, err := zipMember(file, "r/rclone", 999); err == nil {
		t.Error("the limit is ignored")
	}
	if _, err := zipMember(file, "other", 999); err == nil {
		t.Error("a missing program was found")
	}
}
