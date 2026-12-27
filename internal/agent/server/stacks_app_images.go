package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

func init() {
	Helpers["stack-load"] = stackLoadHelper
	Helpers["stack-prune"] = stackPruneHelper
}

// loadedImage is the answer about an image that has arrived in the Docker of a stack.
type loadedImage struct {
	ID     string `json:"id"`
	Digest string `json:"digest,omitempty"` // as the registry knows it
	Size   int64  `json:"size"`
	Cut    bool   `json:"cut,omitempty"`
}

// check: the answer comes from a process of the stack's user.
func (i loadedImage) check() error {
	if i.Cut {
		return errImageCut
	}
	if !digest.MatchString(i.ID) || i.Digest != "" && !digest.MatchString(i.Digest) || i.Size < 0 {
		return errors.New("docker gave no valid answer about the image")
	}
	return nil
}

// askHelper is for helpers that work with the stack's Docker and answer once. Their errors can carry words of strangers.
func (s stack) askHelper(ctx context.Context, c exec.Cmd, out any, more ...string) error {
	reply := &limitedBuffer{max: proto.MaxFrame}
	if _, err := s.runUnit(ctx, c, reply, logLines(ctx), more...); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	return readAnswer(bytes.TrimSpace(reply.Bytes()), out)
}

// loadImage gives the archive of a build to the stack's Docker. A process of the stack reads it, not the agent.
func (s stack) loadImage(ctx context.Context, name string, maxBytes int64, archive *os.File) (image loadedImage, err error) {
	c := exec.Cmd{Bin: exec.Self, Args: []string{"stack-load", name, strconv.FormatInt(maxBytes, 10)}, Stdin: archive}
	if err := s.askHelper(ctx, c, &image); err != nil {
		return image, err
	}
	return image, image.check()
}

func stackLoadHelper(args []string) error {
	if len(args) != 2 || os.Geteuid() == 0 {
		return errors.New("usage, as a stack user: stack-load <image> <bytes>, with an archive on stdin")
	}
	maxBytes, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil {
		return err
	}
	ctx, cancel := helperContext()
	defer cancel()
	image, err := loadArchive(ctx, os.Stdin, args[0], maxBytes)
	if errors.Is(err, errImageCut) {
		return answer(loadedImage{Cut: true}, nil)
	}
	return answer(image, err)
}

// loadArchive breaks off the request to Docker when the filter stops, and Docker drops what it has got.
func loadArchive(ctx context.Context, archive io.Reader, name string, maxBytes int64) (image loadedImage, err error) {
	r, w := io.Pipe()
	filtered := make(chan error, 1)
	go func() {
		err := filterImage(archive, w, name, maxBytes)
		filtered <- err
		_ = w.CloseWithError(err)
	}()
	err = dockerStream(ctx, "/images/load?quiet=1", http.Header{"Content-Type": {"application/x-tar"}}, r)
	r.CloseWithError(errStopReading)
	if filterErr := <-filtered; filterErr != nil && !errors.Is(filterErr, errStopReading) && !errors.Is(filterErr, io.ErrClosedPipe) {
		return image, filterErr
	}
	if err != nil {
		return image, fmt.Errorf("load the image: %w", err)
	}
	return lookAtLoaded(ctx, name)
}

func lookAtLoaded(ctx context.Context, name string) (image loadedImage, err error) {
	var found struct {
		ID               string `json:"Id"`
		Size             int64
		Os, Architecture string
	}
	if err := dockerJSON(ctx, "GET", "/images/"+name+"/json", nil, &found); err != nil {
		return image, fmt.Errorf("look at the image: %w", err)
	}
	if found.Os != "linux" || found.Architecture != runtime.GOARCH {
		err := errOtherProcessor(found.Os + "/" + found.Architecture)
		return image, errors.Join(err, dockerJSON(ctx, "DELETE", "/images/"+name, nil, nil))
	}
	return loadedImage{ID: found.ID, Size: found.Size}, nil
}

func errOtherProcessor(platform string) error {
	return proto.Errorf("invalid", "the image is for %s, and this server needs linux/%s", clamped(platform), runtime.GOARCH)
}

type pruneCall struct {
	App         string
	Keep        []int
	DropDumps   bool  // the database is gone, so no copy of its data may stay
	ForgetDumps []int // of releases whose image is still in use
}

func (c pruneCall) keepsDump(number int) bool {
	return !c.DropDumps && slices.Contains(c.Keep, number) && !slices.Contains(c.ForgetDumps, number)
}

func (a *Agent) StackPrune(ctx context.Context, in ops.StackPruneIn) (out ops.StackPruneOut, err error) {
	s, unlock, err := a.runningStack(ctx, in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	c, err := helperCall("stack-prune", pruneCall{App: s.name, Keep: in.Keep, DropDumps: in.DropDumps, ForgetDumps: in.ForgetDumps})
	if err != nil {
		return out, err
	}
	return out, s.askHelper(ctx, c, &out)
}

// runningStack locks a stack whose Docker runs.
func (a *Agent) runningStack(ctx context.Context, name string) (s stack, unlock func(), err error) {
	if _, err := readyStack(name); err != nil {
		return s, nil, err
	}
	if unlock, err = a.locks.lock(ctx, "stack:"+name); err != nil {
		return s, nil, err
	}
	if s, err = findStack(name); err == nil && !s.daemonRuns(ctx) {
		err = proto.Errorf("conflict", "stack %s is not running", name)
	}
	if err != nil {
		unlock()
		return s, nil, err
	}
	return s, unlock, nil
}

func stackPruneHelper([]string) error {
	if os.Geteuid() == 0 {
		return errors.New("usage, as a stack user: stack-prune, with a call on stdin")
	}
	var call pruneCall
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		return fmt.Errorf("read the call: %w", err)
	}
	ctx, cancel := helperContext()
	defer cancel()
	return answer(pruneReleases(ctx, os.Getenv("HOME"), call))
}

type storedImage struct {
	ID          string `json:"Id"`
	RepoTags    []string
	RepoDigests []string
	Size        int64
}

func pruneReleases(ctx context.Context, home string, call pruneCall) (out ops.StackPruneOut, err error) {
	var images []storedImage
	if err := dockerJSON(ctx, "GET", "/images/json", nil, &images); err != nil {
		return out, fmt.Errorf("list the images: %w", err)
	}
	var containers []projectContainer
	if err := dockerJSON(ctx, "GET", "/containers/json?all=1", nil, &containers); err != nil {
		return out, fmt.Errorf("list the containers: %w", err)
	}
	project, err := readProject(home)
	if err != nil {
		return out, err
	}
	var failed []error
	for _, image := range images {
		if slices.ContainsFunc(containers, func(c projectContainer) bool { return c.ImageID == image.ID }) {
			continue
		}
		old, gone := unusedNames(image, project, call)
		for _, tag := range old {
			if err := dockerJSON(ctx, "DELETE", "/images/"+tag, nil, nil); err != nil && !isGone(err) {
				failed = append(failed, fmt.Errorf("delete %s: %w", tag, err))
			}
		}
		if gone {
			out.Freed += image.Size
		}
	}
	var pruned struct{ SpaceReclaimed int64 }
	nameless := url.QueryEscape(`{"dangling":["true"]}`)
	if err := dockerJSON(ctx, "POST", "/images/prune?filters="+nameless, nil, &pruned); err != nil {
		failed = append(failed, fmt.Errorf("delete images without a name: %w", err))
	}
	dumps, err := pruneDumps(home, call.keepsDump)
	out.Freed += pruned.SpaceReclaimed + dumps
	return out, errors.Join(append(failed, err)...)
}

func readProject(home string) (string, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", err
	}
	defer root.Close()
	project, err := root.ReadFile(composeFile)
	if err != nil {
		return "", fmt.Errorf("read the project: %w", err)
	}
	return string(project), nil
}

// unusedNames returns the names to delete, and whether the image goes with them. One with nothing but digests is left from a fetch that ended
// before it gave the image its own name. The project can name one like this, too, such as the database.
func unusedNames(image storedImage, project string, call pruneCall) (names []string, gone bool) {
	isDigest := func(name string) bool { return strings.Contains(name, "@") }
	tags := slices.DeleteFunc(slices.Clone(image.RepoTags), isDigest) // Docker lists digests here, too
	old := oldReleases(tags, call)
	if len(old) < len(tags) {
		return old, false
	}
	for _, name := range image.RepoDigests {
		if _, sum, ok := strings.Cut(name, "@"); !ok || strings.Contains(project, sum) {
			return old, false
		}
	}
	names = append(old, image.RepoDigests...)
	return names, len(names) > 0
}

// oldReleases picks the names of the panel among those of an image. Others are not its own.
func oldReleases(tags []string, call pruneCall) (old []string) {
	for _, tag := range tags {
		text, ours := strings.CutPrefix(tag, "bulwarkcp/"+call.App+":r")
		number, err := strconv.Atoi(text)
		if ours && err == nil && !slices.Contains(call.Keep, number) {
			old = append(old, tag)
		}
	}
	return old
}
