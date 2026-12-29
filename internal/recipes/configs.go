package recipes

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/validate"
)

// Config is a settings file of the app that people may edit in the panel.
type Config struct {
	Volume string `yaml:"volume"`
	Path   string `yaml:"path"`
	Help   string `yaml:"help"`
}

func (r *Recipe) checkConfigs() error {
	seen := map[string]bool{}
	for _, c := range r.Configs {
		if seen[c.Path] || strings.Contains(c.Path, "*") {
			return fmt.Errorf("configs: %s is there twice or not a file", c.Path)
		}
		seen[c.Path] = true
		if err := errors.Join(validate.SaveVolume(c.Volume), validate.SavePath(c.Path)); err != nil {
			return fmt.Errorf("configs: %s: %w", c.Path, err)
		}
		if !strings.Contains(r.Compose, "- "+c.Volume+":/") {
			return fmt.Errorf("configs: %s: no service mounts the volume", c.Path)
		}
	}
	return nil
}

func (r *Recipe) Config(path string) (Config, bool) {
	at := slices.IndexFunc(r.Configs, func(c Config) bool { return c.Path == path })
	if at < 0 {
		return Config{}, false
	}
	return r.Configs[at], true
}
