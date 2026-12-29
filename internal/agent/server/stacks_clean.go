package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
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

// diskOfStack asks du once: it counts a file only for the first folder that has it, so the parts add up to the whole.
func diskOfStack(ctx context.Context, home string) (out ops.StackDiskOut, err error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return out, err
	}
	defer root.Close()
	folders := []string{}
	parts := []*int64{}
	for _, part := range []struct {
		path  string
		bytes *int64
	}{{stackVolumes, &out.Volumes}, {stackDocker, &out.Images}} {
		real, err := plainFolders(root, part.path)
		if err != nil {
			return out, err
		}
		if real {
			folders, parts = append(folders, home+"/"+part.path), append(parts, part.bytes)
		}
	}
	folders, parts = append(folders, home), append(parts, &out.Project)
	args := append([]string{"--summarize", "--one-file-system", "--no-dereference", "--block-size=1", "--"}, folders...)
	text, err := exec.Run(ctx, exec.Cmd{Bin: exec.Du, Args: args, OKExit: map[int]bool{1: true}}) // 1: a running game removed a file meanwhile
	if err != nil {
		return out, err
	}
	return out, readSizes(text, folders, parts)
}

// plainFolders is false if a part of the path is missing or a link: the stack's user must not make root count elsewhere.
func plainFolders(root *os.Root, path string) (bool, error) {
	for end := 0; end < len(path); {
		next := strings.IndexByte(path[end+1:], '/')
		if next < 0 {
			end = len(path)
		} else {
			end += next + 1
		}
		st, err := root.Lstat(path[:end])
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil || !st.IsDir() {
			return false, err
		}
	}
	return true, nil
}

// readSizes takes the lines "bytes<tab>folder" of du, among whatever it warned about.
func readSizes(text string, folders []string, parts []*int64) error {
	found := 0
	for line := range strings.Lines(text) {
		number, folder, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		i := slices.Index(folders, folder)
		if !ok || i < 0 {
			continue
		}
		size, err := strconv.ParseInt(number, 10, 64)
		if err != nil {
			return fmt.Errorf("read the size of %s: %w", folder, err)
		}
		*parts[i] = size
		found++
	}
	if found != len(folders) {
		return errors.New("du gave no size for every folder")
	}
	return nil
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
