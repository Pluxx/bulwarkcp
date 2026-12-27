package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
)

func init() { Helpers["stack-volumes"] = stackVolumesHelper }

// appUser is the user of an app inside its container, also in our Dockerfile and in many images without a system.
const appUser = 65532

type volumesCall struct {
	Project string
	Volumes []validate.AppVolume
}

// giveAppVolumes makes volumes that the app's user can write to before anything of the app has run. No container of root is needed for it.
func (s stack) giveAppVolumes(ctx context.Context, volumes []validate.AppVolume) error {
	if len(volumes) == 0 {
		return nil
	}
	c, err := helperCall("stack-volumes", volumesCall{Project: s.name, Volumes: volumes})
	if err != nil {
		return err
	}
	if _, err := s.runUnit(ctx, c, nil, nil); err != nil {
		return fmt.Errorf("make the volumes of the app: %w", err)
	}
	var names strings.Builder
	for _, v := range volumes {
		names.WriteString(v.Name + "\n")
	}
	if err := s.runData(ctx, "own", strings.NewReader(names.String()), io.Discard); err != nil {
		return fmt.Errorf("give the volumes to the user of the app: %w", err)
	}
	return nil
}

// overrideMount is a volume as Compose reads it. Without "nocopy", Docker would give an empty volume the owner of the image's folder each
// time a container is made.
type overrideMount struct {
	Type     string          `yaml:"type"`
	Source   string          `yaml:"source"`
	Target   string          `yaml:"target"`
	ReadOnly bool            `yaml:"read_only,omitempty"`
	Volume   map[string]bool `yaml:"volume"`
}

func appMounts(service string, volumes []validate.AppVolume) (mounts []overrideMount) {
	for _, v := range volumes {
		for _, m := range v.Mounts {
			if m.Service == service {
				mounts = append(mounts, overrideMount{Type: "volume", Source: v.Key, Target: m.Target, ReadOnly: m.ReadOnly, Volume: map[string]bool{"nocopy": true}})
			}
		}
	}
	return mounts
}

func stackVolumesHelper([]string) error {
	if os.Geteuid() == 0 {
		return errors.New("usage, as a stack user: stack-volumes, with a call on stdin")
	}
	var call volumesCall
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		return fmt.Errorf("read the call: %w", err)
	}
	ctx, cancel := helperContext()
	defer cancel()
	for _, v := range call.Volumes {
		// Docker leaves one that exists as it is. Compose takes a volume for its own by these labels.
		err := dockerJSON(ctx, "POST", "/volumes/create", map[string]any{"Name": v.Name, "Labels": map[string]string{
			"com.docker.compose.project": call.Project, "com.docker.compose.volume": v.Key,
		}}, nil)
		if err != nil {
			return fmt.Errorf("make the volume %s: %w", v.Key, err)
		}
	}
	return nil
}

// ownVolumes runs as root of the stack's user namespace. What an app has given to somebody else stays, and so does everything inside.
func ownVolumes(home *os.Root, names []string) error {
	for _, name := range names {
		if !volumeName.MatchString(name) {
			return fmt.Errorf("%q is not a volume", name)
		}
		// os.Root follows links below itself, whatever the flags say.
		if st, err := home.Lstat(volumePath(name)); err == nil && !st.IsDir() {
			return fmt.Errorf("the volume %s is not a folder", name)
		}
		folder, err := home.OpenFile(volumePath(name), os.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return fmt.Errorf("open the volume %s: %w", name, err)
		}
		err = ownFolder(folder, appUser)
		folder.Close()
		if err != nil {
			return fmt.Errorf("give away the volume %s: %w", name, err)
		}
	}
	return nil
}

func ownFolder(folder *os.File, uid int) error {
	st, err := folder.Stat()
	if err != nil {
		return err
	}
	if owner, ok := st.Sys().(*syscall.Stat_t); !ok || owner.Uid != 0 {
		return nil
	}
	return folder.Chown(uid, uid)
}

func appVolumes(compose, project string, keys []string) ([]validate.AppVolume, error) {
	volumes, err := validate.ComposeVolumes(compose, project, keys)
	if err != nil {
		return nil, proto.Errorf("invalid", "app_volumes: %v", err)
	}
	return volumes, nil
}
