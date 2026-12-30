package recipes

import (
	"errors"
	"path"
	"slices"
	"strings"

	"bulwarkcp/internal/agent/validate"
)

// Savegame says where the game keeps the world that people can replace with an upload.
type Savegame struct {
	Volume string `yaml:"volume"`
	// Path in the volume. It may contain fields such as {{.world}}, and "*" as its last part for a folder that the game names itself.
	Path string `yaml:"path"`
	// Marker is a file that every world has. Without one the upload is a single file.
	Marker string `yaml:"marker"`
	// Siblings are endings of folders next to the world that belong to it.
	Siblings   []string `yaml:"siblings"`
	Extensions []string `yaml:"extensions"`
	Help       string   `yaml:"help"`
}

// PathFor fills in what somebody has chosen for the stack.
func (s Savegame) PathFor(values map[string]string) string {
	for name, value := range values {
		s.Path = strings.ReplaceAll(s.Path, "{{."+name+"}}", value)
	}
	return s.Path
}

// FileName is what a download is called.
func (s Savegame) FileName(stack string, values map[string]string) string {
	if s.Marker == "" {
		return path.Base(s.PathFor(values))
	}
	return stack + "-savegame.zip"
}

func (r *Recipe) checkSavegame() error {
	s := r.Savegame
	if s == nil {
		return nil
	}
	values, err := r.values(r.Example().Values)
	if err != nil {
		return err
	}
	at := s.PathFor(values)
	if strings.Contains(at, "{{") {
		return errors.New("savegame: unknown field in the path")
	}
	if err := errors.Join(validate.SaveVolume(s.Volume), validate.SavePath(at), validate.SaveMarker(s.Marker)); err != nil {
		return err
	}
	if !strings.Contains(r.Compose, "- "+s.Volume+":/") {
		return errors.New("savegame: no service mounts the volume")
	}
	if s.Help == "" || len(s.Extensions) == 0 || slices.ContainsFunc(s.Extensions, func(e string) bool { return !strings.HasPrefix(e, ".") }) {
		return errors.New("savegame: help or extensions are missing")
	}
	return nil
}
