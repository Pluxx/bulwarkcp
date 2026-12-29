package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"bulwarkcp/internal/coding"
)

type githubRelease struct {
	Tag        string    `json:"tag_name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	At         time.Time `json:"published_at"`
	Assets     []struct {
		Name   string    `json:"name"`
		Digest string    `json:"digest"`
		At     time.Time `json:"updated_at"`
	} `json:"assets"`
}

func newestGithub(ctx context.Context, tool coding.Tool, dir, arch string) (toolRelease, error) {
	file, ok := tool.Github.Files[arch]
	if !ok {
		return toolRelease{}, noBuild(tool)
	}
	data, err := downloadBytes(ctx, "https://api.github.com/repos/"+tool.Github.Repo+"/releases?per_page=30", filepath.Join(dir, "releases.json"))
	if err != nil {
		return toolRelease{}, err
	}
	version, sum, err := githubNewest(data, file, time.Now().Add(-npmAge))
	if err != nil {
		return toolRelease{}, fmt.Errorf("%s: %w", tool.Name, err)
	}
	return toolRelease{version, func(target string) error {
		archive := filepath.Join(dir, "package.tgz")
		if err := download(ctx, "https://github.com/"+tool.Github.Repo+"/releases/download/v"+version+"/"+file, archive, tool.Github.MaxMB); err != nil {
			return err
		}
		if err := checkSHA256(archive, sum); err != nil {
			return err
		}
		return unpackRelease(ctx, archive, target, 1)
	}}, nil
}

// githubNewest finds the highest finished version whose file has been out, and unchanged, for long enough.
func githubNewest(data []byte, file string, before time.Time) (newest, sum string, err error) {
	var releases []githubRelease
	if err := json.Unmarshal(data, &releases); err != nil {
		return "", "", err
	}
	for _, r := range releases {
		version, ok := strings.CutPrefix(r.Tag, "v")
		if !ok || r.Draft || r.Prerelease || !r.At.Before(before) || !finishedVersion.MatchString(version) || newest != "" && !olderVersion(newest, version) {
			continue
		}
		for _, a := range r.Assets {
			if digest, ok := strings.CutPrefix(a.Digest, "sha256:"); ok && a.Name == file && !a.At.IsZero() && a.At.Before(before) {
				newest, sum = version, digest
			}
		}
	}
	if newest == "" {
		return "", "", errors.New("GitHub has no version that has been out for 3 days")
	}
	return newest, sum, nil
}
