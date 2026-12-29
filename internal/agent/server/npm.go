package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bulwarkcp/internal/lazyre"
)

// Packages from npm without npm. The registry signs name, version and checksum of each package, and its key is pinned here. That proves
// what the registry delivered, not that the account of the vendor was safe. Hence the waiting time.
const (
	npmRegistry = "https://registry.npmjs.org/"
	npmAge      = 3 * 24 * time.Hour
	npmListMB   = 64 // all versions with their data
)

type npmRelease struct {
	Version string `json:"version"`
	Dist    struct {
		Tarball    string `json:"tarball"`
		Integrity  string `json:"integrity"`
		Signatures []struct {
			KeyID string `json:"keyid"`
			Sig   string `json:"sig"`
		} `json:"signatures"`
	} `json:"dist"`
}

// npmNewest finds the highest finished version, such as 1.2.3 plus suffix, that has been out for long enough.
func npmNewest(ctx context.Context, dir, name, suffix string) (string, error) {
	file := filepath.Join(dir, "versions.json")
	if err := download(ctx, npmRegistry+url.PathEscape(name), file, npmListMB); err != nil {
		return "", err
	}
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	times, err := npmTimes(f)
	if err != nil {
		return "", fmt.Errorf("versions of %s: %w", name, err)
	}
	version := newestNpm(times, suffix, time.Now().Add(-npmAge))
	if version == "" {
		return "", fmt.Errorf("npm has no version of %s that has been out for 3 days", name)
	}
	return version, nil
}

// npmTimes reads when each version came out. The rest of the list, some 25 MB, never is in memory as a whole.
func npmTimes(r io.Reader) (times map[string]time.Time, err error) {
	dec := json.NewDecoder(r)
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.Join(errors.New("not a list of versions"), err)
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if key == "time" {
			var texts map[string]string
			if err := dec.Decode(&texts); err != nil {
				return nil, err
			}
			times = make(map[string]time.Time, len(texts))
			for version, text := range texts {
				if at, err := time.Parse(time.RFC3339, text); err == nil {
					times[version] = at
				}
			}
			return times, nil
		}
		if err := skipValue(dec); err != nil {
			return nil, err
		}
	}
	return nil, errors.New("it doesn't say when versions came out")
}

func skipValue(dec *json.Decoder) error {
	for depth := 0; ; {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}

var finishedVersion = lazyre.New(`\A[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}\z`)

func newestNpm(times map[string]time.Time, suffix string, before time.Time) (newest string) {
	for version, at := range times {
		plain, fits := strings.CutSuffix(version, suffix)
		if fits && at.Before(before) && finishedVersion.MatchString(plain) && (newest == "" || olderVersion(newest, plain)) {
			newest = plain
		}
	}
	return newest
}

// npmDownload returns the checked archive of one version.
func npmDownload(ctx context.Context, dir, name, version string, maxMB int) (string, error) {
	data, err := downloadBytes(ctx, npmRegistry+url.PathEscape(name)+"/"+version, filepath.Join(dir, "version.json"))
	if err != nil {
		return "", err
	}
	var release npmRelease
	if err := json.Unmarshal(data, &release); err != nil {
		return "", fmt.Errorf("%s %s: %w", name, version, err)
	}
	if err := verifyNpm(name, version, release); err != nil {
		return "", err
	}
	if !strings.HasPrefix(release.Dist.Tarball, npmRegistry) {
		return "", fmt.Errorf("npm wants to deliver %s from another server", name)
	}
	archive := filepath.Join(dir, "package.tgz")
	if err := download(ctx, release.Dist.Tarball, archive, maxMB); err != nil {
		return "", err
	}
	return archive, checkIntegrity(archive, release.Dist.Integrity)
}

// verifyNpm checks what "npm audit signatures" does.
func verifyNpm(name, version string, release npmRelease) error {
	var pinned struct {
		KeyID string `json:"keyid"`
		Key   []byte `json:"key"`
	}
	if err := json.Unmarshal(pinnedKey("npm.json"), &pinned); err != nil {
		return err
	}
	parsed, err := x509.ParsePKIXPublicKey(pinned.Key)
	if err != nil {
		return err
	}
	key, ok := parsed.(*ecdsa.PublicKey)
	if !ok {
		return errors.New("the pinned key of npm has another type")
	}
	sum := sha256.Sum256([]byte(name + "@" + version + ":" + release.Dist.Integrity))
	for _, s := range release.Dist.Signatures {
		sig, err := base64.StdEncoding.DecodeString(s.Sig)
		if err == nil && s.KeyID == pinned.KeyID && ecdsa.VerifyASN1(key, sum[:], sig) {
			return nil
		}
	}
	return fmt.Errorf("npm's signature of %s %s is not valid", name, version)
}

func checkIntegrity(file, integrity string) error {
	want, ok := strings.CutPrefix(integrity, "sha512-")
	if !ok {
		return fmt.Errorf("npm gives no SHA-512 checksum for %s", filepath.Base(file))
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if base64.StdEncoding.EncodeToString(h.Sum(nil)) != want {
		return fmt.Errorf("the checksum of %s does not match", filepath.Base(file))
	}
	return nil
}
