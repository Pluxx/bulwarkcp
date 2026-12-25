package siteops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

// BuildIn describes the build of a release. It needs the network and runs as the site user.
type BuildIn struct {
	Site    string   `json:"site"`
	Release string   `json:"release"`
	Steps   []string `json:"steps"`
	PHP     string   `json:"php"`
}

// Build runs the build steps one after the other and stops at the first failure.
func Build(ctx context.Context, in BuildIn, log func(string)) error {
	bin, err := os.MkdirTemp("/tmp", "bin-") // private to the service, unlike what TMPDIR may name
	if err != nil {
		return err
	}
	defer os.RemoveAll(bin)
	// Scripts such as composer start "php" by name, so the site's version has to be first in PATH.
	if in.PHP != "" {
		if err := executable(PHPBinary(in.PHP)); err != nil {
			return err
		}
		if err := os.Symlink(PHPBinary(in.PHP), bin+"/php"); err != nil {
			return err
		}
	}
	home := HomeDir(in.Site)
	env := append(os.Environ(), "HOME="+home, "PATH="+SearchPath(bin), "COMPOSER_HOME="+home+"/.composer",
		"NPM_CONFIG_INCLUDE=dev") // build tools are dev dependencies, also when the site sets NODE_ENV=production
	for _, step := range in.Steps {
		command, ok := validate.BuildSteps[step]
		if !ok {
			return proto.Errorf("invalid", "unknown build step %s", step)
		}
		log("Build step: " + strings.Join(command, " "))
		if _, err := exec.Run(ctx, exec.Cmd{
			Bin: exec.Env, Args: command, Env: env, Log: log, Dir: path.Join(AppDir(in.Site), ReleaseDir(in.Release)),
		}); err != nil {
			var failed *exec.Error
			if errors.As(err, &failed) {
				failed.Name = step
			}
			return fmt.Errorf("build: %w", err)
		}
	}
	return nil
}
