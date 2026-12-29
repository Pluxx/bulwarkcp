package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
)

// stackDocker is where the stack's Docker keeps everything, below the project folder.
const stackDocker = ".local/share/docker"

// StackDisk counts with du, which also works while the stack's Docker is off.
func (a *Agent) StackDisk(ctx context.Context, in ops.StackDiskIn) (out ops.StackDiskOut, err error) {
	s, err := findStack(in.Name)
	if err != nil {
		return out, err
	}
	return diskOfStack(ctx, s.home)
}

// diskOfStack lets du walk the project folder once and picks out the two folders in it. du follows no link there, also none that the
// stack's user puts in place meanwhile: a path of their own as an argument would have to be resolved by root.
func diskOfStack(ctx context.Context, home string) (out ops.StackDiskOut, err error) {
	sizes := map[string]int64{home: -1, home + "/" + stackDocker: 0, home + "/" + stackVolumes: 0}
	depth := strings.Count(stackVolumes, "/") + 1
	args := []string{"--null", "--max-depth=" + strconv.Itoa(depth), "--one-file-system", "--no-dereference", "--block-size=1", "--", home}
	err = pipe(func(w io.Writer) error {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.Du, Args: args, Stdout: w, OKExit: map[int]bool{1: true}}) // 1: a running game removed a file meanwhile
		return err
	}, func(r io.Reader) error { return readSizes(r, sizes) })
	if err == nil && sizes[home] < 0 {
		err = errors.New("du gave no size for the project folder")
	}
	if err != nil {
		return out, err
	}
	docker := sizes[home+"/"+stackDocker]
	out.Volumes = sizes[home+"/"+stackVolumes]
	out.Images, out.Project = docker-out.Volumes, sizes[home]-docker
	return out, nil
}

// readSizes fills in the wanted folders from what du writes: "bytes<tab>folder", each ended by a zero byte, as names may hold a line break.
func readSizes(from io.Reader, wanted map[string]int64) error {
	lines := bufio.NewReader(from)
	for {
		line, err := lines.ReadString(0)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		number, folder, _ := strings.Cut(strings.TrimSuffix(line, "\x00"), "\t")
		if _, ok := wanted[folder]; !ok {
			continue
		}
		if wanted[folder], err = strconv.ParseInt(number, 10, 64); err != nil {
			return fmt.Errorf("read the size of %s: %w", folder, err)
		}
	}
}

// StackClean never touches volumes or containers.
func (a *Agent) StackClean(ctx context.Context, in ops.StackCleanIn) (out ops.StackCleanOut, err error) {
	s, unlock, err := a.runningStack(ctx, in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	// Also the services of profiles that are off: their images belong to the project all the same.
	text, err := s.composeOutput(ctx, "--profile", "*", "config", "--format", "json")
	if err != nil {
		return out, err
	}
	images, err := parseProjectImages(text)
	if err != nil {
		return out, err
	}
	call := imagesCall{Action: "clean", Project: s.name, Images: images}
	open, err := recallUpdate(s.name) // one that was cut off and is still to be undone
	if err != nil {
		return out, err
	}
	if open != nil {
		for _, tag := range open.Old {
			call.IDs = append(call.IDs, tag.ID)
		}
	}
	answered := &tailBuffer{max: 4 << 10}
	if err := s.callImages(ctx, call, answered); err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(answered.String()), &out); err != nil || out.Freed < 0 {
		return out, errors.New("docker gave no valid answer about the cleanup")
	}
	return out, nil
}

// cleanImages runs in the helper, as the stack's user. keep are images that stay, whatever uses them.
func cleanImages(ctx context.Context, project string, wanted []projectImage, keep []string) (out ops.StackCleanOut, err error) {
	before, err := layersSize(ctx)
	if err != nil {
		return out, err
	}
	var images []storedImage
	if err := dockerJSON(ctx, "GET", "/images/json", nil, &images); err != nil {
		return out, fmt.Errorf("list the images: %w", err)
	}
	var containers []projectContainer
	if err := dockerJSON(ctx, "GET", "/containers/json?all=1", nil, &containers); err != nil {
		return out, fmt.Errorf("list the containers: %w", err)
	}
	for _, c := range containers {
		keep = append(keep, c.ImageID)
	}
	for _, image := range wanted {
		names := []string{image.Image}
		if image.Built {
			names = append(names, project+"-"+image.Service) // what Compose calls it without a name
		}
		for _, name := range names {
			found, err := inspectImage(ctx, name)
			if err != nil {
				return out, fmt.Errorf("look at the image %s: %w", name, err)
			}
			keep = append(keep, found.ID)
		}
	}
	var failed []error
	nameless := []string{}
	for _, image := range images {
		names, releases := imageNames(image)
		switch {
		case releases || slices.Contains(keep, image.ID): // releases of an app are its way back; its own job deletes them
		case len(names) == 0:
			nameless = append(nameless, image.ID)
		default:
			for _, name := range names {
				if err := dockerJSON(ctx, "DELETE", "/images/"+name, nil, nil); err != nil && !isGone(err) && !isConflict(err) {
					failed = append(failed, fmt.Errorf("delete %s: %w", name, err))
				}
			}
		}
	}
	failed = append(failed, removeImages(ctx, nameless))
	var cache struct{ SpaceReclaimed int64 }
	if err := dockerJSON(ctx, "POST", "/build/prune?all=1", nil, &cache); err != nil {
		failed = append(failed, fmt.Errorf("delete the build cache: %w", err))
	}
	after, err := layersSize(ctx)
	out.Freed = max(0, before-after) + cache.SpaceReclaimed
	return out, errors.Join(append(failed, err)...)
}

// imageNames are the tags and digests of an image, and whether it is a release of an app.
func imageNames(image storedImage) (names []string, release bool) {
	for _, name := range slices.Concat(image.RepoTags, image.RepoDigests) {
		if !imageName.MatchString(name) || strings.Contains(name, "..") || slices.Contains(names, name) { // such as "<none>:<none>"
			continue
		}
		names = append(names, name)
		release = release || strings.HasPrefix(name, "bulwarkcp/")
	}
	return names, release
}

func layersSize(ctx context.Context) (int64, error) {
	var used struct{ LayersSize int64 }
	if err := dockerJSON(ctx, "GET", "/system/df?type=image", nil, &used); err != nil {
		return 0, fmt.Errorf("ask for the size of the images: %w", err)
	}
	return used.LayersSize, nil
}
