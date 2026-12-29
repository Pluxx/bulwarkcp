package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/fsx"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/lazyre"
)

func init() { Helpers["stack-images"] = stackImagesHelper }

const (
	registryTimeout = 20 * time.Second // for one image
	registriesTime  = 4 * time.Minute  // for all, which leaves time to answer
	updatePatience  = 5 * time.Minute  // until all containers run and are healthy
	updateSettle    = 10 * time.Second // a program that crashes at its start does so within this time
	updatePoll      = time.Second
	updateRestarts  = 3
	goBackTimeout   = 15 * time.Minute
)

// projectImage is what the Compose file says about a service.
type projectImage struct {
	Service, Image string
	Built          bool
}

func (p projectImage) pinned() bool { return strings.Contains(p.Image, "@") }

// moves: a pull can bring another image under the same name.
func (p projectImage) moves() bool { return !p.Built && !p.pinned() }

// imageLook is what the stack's Docker knows about the image of a service.
type imageLook struct {
	projectImage
	Runs    bool
	Used    string   // ID of the image that the container was made from
	Digests []string // of that image, as "name@sha256:…"
	Tagged  string   // ID of the image that has the name now
	Newest  string   // digest at the registry, if asked for
}

type imagesCall struct {
	Action   string // look, wait, tag, remove, drop or clean
	Project  string
	Images   []projectImage
	Ask      bool     // the registries, too
	Services []string // to wait for
	Tags     []imageTag
	IDs      []string
}

type imageTag struct{ Image, ID string }

func (a *Agent) StackImages(ctx context.Context, in ops.StackImagesIn) (out ops.StackImagesOut, err error) {
	out.Images = []ops.ImageState{}
	s, err := readyStack(in.Name)
	if err != nil {
		return out, err
	}
	if !s.daemonRuns(ctx) {
		return out, errStackOff(in.Name)
	}
	looks, err := s.lookAtImages(ctx, true)
	if err != nil {
		return out, err
	}
	out.Images = imageStates(looks)
	return out, nil
}

func errStackOff(name string) error {
	return proto.Errorf("conflict", "the stack %s is stopped; start it first", name)
}

// StackUpdate goes back to the images that ran before if the new ones don't work. What the new version did to its data stays.
func (a *Agent) StackUpdate(ctx context.Context, in ops.StackUpdateIn) (out ops.StackUpdateOut, err error) {
	out.Changed = []string{}
	s, err := readyStack(in.Name)
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "stack:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if !s.daemonRuns(ctx) {
		return out, errStackOff(in.Name)
	}
	before, err := s.lookAtImages(ctx, false)
	if err != nil {
		return out, err
	}
	running := runningServices(before)
	if len(running) == 0 {
		return out, errStackOff(in.Name)
	}
	if err := (pausedStack{stack: s}).forget(); err != nil { // what somebody wants now counts, see StackControl
		return out, err
	}
	old := usedTags(before)
	if err := (openUpdate{Running: running, Old: old}).remember(s.name); err != nil {
		return out, err
	}
	defer closeUpdate(s.name, &err)
	if _, err := s.compose(ctx, "pull", "--ignore-buildable"); err != nil {
		return out, errors.Join(err, s.forgetPull(ctx, old))
	}
	pulled, err := s.lookAtImages(ctx, false)
	if err != nil {
		return out, errors.Join(err, s.forgetPull(ctx, old))
	}
	next := newTags(old, pulled)
	if len(next) == 0 {
		return out, nil
	}
	for _, tag := range next {
		out.Changed = append(out.Changed, tag.Image)
	}
	progress(ctx, "Starting with newer versions of %s", strings.Join(out.Changed, ", "))
	if failed := s.startImages(ctx, running); failed != nil {
		return s.goBack(ctx, out, failed, running, old, next)
	}
	if err := forgetUpdate(s.name); err != nil { // already here: the old images go now
		return out, err
	}
	s.removeUnused(ctx, old)
	return out, a.settleStackPorts(ctx, s.user)
}

// StackDropOldImages is for the images that a stack names by their digest: after a change of the project nothing leads to the old ones.
func (a *Agent) StackDropOldImages(ctx context.Context, in ops.StackDropOldImagesIn) (out ops.StackDropOldImagesOut, err error) {
	s, err := readyStack(in.Name)
	if err != nil {
		return out, err
	}
	unlock, err := a.locks.lock(ctx, "stack:"+in.Name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if !s.daemonRuns(ctx) {
		return out, errStackOff(in.Name)
	}
	return out, s.callImages(ctx, imagesCall{Action: "drop"}, nil)
}

func (s stack) goBack(ctx context.Context, out ops.StackUpdateOut, cause error, running []string, old, next []imageTag) (ops.StackUpdateOut, error) {
	canceled := ctx.Err()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), goBackTimeout)
	defer cancel()
	progress(ctx, "The new images don't work: %v", cause)
	if err := s.startOld(ctx, running, old, next); err != nil {
		return out, proto.Errorf("failed", "the new images don't work: %v; and the stack doesn't run with its previous images either: %v", cause, err)
	}
	out.WentBack = true
	if canceled != nil {
		return out, fmt.Errorf("the update was cut off, the stack has its previous images again: %w", canceled)
	}
	return out, nil
}

func (s stack) startOld(ctx context.Context, running []string, old, next []imageTag) error {
	progress(ctx, "Going back to the previous images")
	if err := s.callImages(ctx, imagesCall{Action: "tag", Tags: old}, nil); err != nil {
		return err
	}
	if err := s.startImages(ctx, running); err != nil {
		return err
	}
	s.removeUnused(ctx, next)
	return nil
}

// forgetPull gives the names back to the images that run: otherwise the next start would take what was pulled halfway.
func (s stack) forgetPull(ctx context.Context, old []imageTag) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), answerTimeout)
	defer cancel()
	pulled, err := s.lookAtImages(ctx, false)
	if err != nil {
		return err
	}
	if next := newTags(old, pulled); len(next) > 0 {
		if err := s.callImages(ctx, imagesCall{Action: "tag", Tags: old}, nil); err != nil {
			return err
		}
		s.removeUnused(ctx, next)
	}
	return nil
}

// openUpdates has a file per stack for as long as its update works, however that ends. One that is there when the agent starts belongs to
// an agent that was killed: systemd gives it less time for its end than containers may need.
var openUpdates = "/var/lib/bulwarkcp-updating"

type openUpdate struct {
	Running []string
	Old     []imageTag
}

func (u openUpdate) remember(name string) error {
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(openUpdates, 0o700); err != nil {
		return err
	}
	if err := fsx.WriteFile(openUpdates+"/"+name, data, 0o600, 0); err != nil {
		return fmt.Errorf("remember the running images: %w", err)
	}
	return nil
}

// recallUpdate returns nil if no update is open.
func recallUpdate(name string) (*openUpdate, error) {
	data, err := os.ReadFile(openUpdates + "/" + name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var u openUpdate
	if err := json.Unmarshal(data, &u); err != nil {
		return nil, errors.Join(fmt.Errorf("read the open update of %s: %w", name, err), forgetUpdate(name))
	}
	return &u, nil
}

func closeUpdate(name string, err *error) { *err = errors.Join(*err, forgetUpdate(name)) }

func forgetUpdate(name string) error {
	if err := os.Remove(openUpdates + "/" + name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("forget the open update: %w", err)
	}
	return nil
}

// undoOpenUpdates goes back where the last agent could not finish.
func (a *Agent) undoOpenUpdates(ctx context.Context, audit *slog.Logger) {
	files, _ := os.ReadDir(openUpdates) // missing: there was no update yet
	var each sync.WaitGroup
	for _, f := range files {
		each.Go(func() {
			if err := a.undoOpenUpdate(ctx, f.Name()); err != nil {
				audit.Error("go back after an interrupted update of the images", "stack", f.Name(), "error", clipText(err.Error()))
			}
		})
	}
	each.Wait()
}

func (a *Agent) undoOpenUpdate(ctx context.Context, name string) (err error) {
	unlock, err := a.locks.lock(ctx, "stack:"+name)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := findStack(name)
	if isNotFound(err) {
		return forgetUpdate(name)
	}
	if err != nil {
		return err
	}
	u, err := recallUpdate(name)
	if err != nil || u == nil { // nil: somebody started or stopped the stack meanwhile
		return err
	}
	defer func() {
		if ctx.Err() == nil { // otherwise this agent has to end as well, and the next one tries it again
			closeUpdate(name, &err)
		}
	}()
	limited, cancel := context.WithTimeout(ctx, goBackTimeout)
	defer cancel()
	return s.undoUpdate(limited, *u)
}

func (s stack) undoUpdate(ctx context.Context, u openUpdate) error {
	if err := s.startDaemon(ctx); err != nil {
		return err
	}
	pulled, err := s.lookAtImages(ctx, false)
	if err != nil {
		return err
	}
	return s.startOld(ctx, u.Running, u.Old, newTags(u.Old, pulled))
}

// startImages never pulls: a "pull_policy" in the project would otherwise bring the new image back while going to the old one.
func (s stack) startImages(ctx context.Context, running []string) error {
	if _, err := s.compose(ctx, "up", "--detach", "--remove-orphans", "--pull", "never"); err != nil {
		return err
	}
	progress(ctx, "Waiting until all containers run")
	return s.callImages(ctx, imagesCall{Action: "wait", Project: s.name, Services: running}, nil)
}

// removeUnused is only about disk space, so a failure is no reason to call the update failed.
func (s stack) removeUnused(ctx context.Context, tags []imageTag) {
	ids := []string{}
	for _, tag := range tags {
		if !slices.Contains(ids, tag.ID) {
			ids = append(ids, tag.ID)
		}
	}
	if err := s.callImages(ctx, imagesCall{Action: "remove", IDs: ids}, nil); err != nil {
		progress(ctx, "Images that nothing uses any more could not be deleted: %v", err)
	}
}

func (s stack) callImages(ctx context.Context, call imagesCall, out *tailBuffer) error {
	var err error
	if out == nil {
		_, err = s.runHelper(ctx, "stack-images", call, nil, logLines(ctx))
	} else {
		_, err = s.runHelper(ctx, "stack-images", call, out, logLines(ctx))
	}
	if failed, ok := errors.AsType[*exec.Error](err); ok {
		failed.Name = "Docker"
	}
	return err
}

func (s stack) lookAtImages(ctx context.Context, ask bool) (looks []imageLook, err error) {
	text, err := s.composeOutput(ctx, "config", "--format", "json")
	if err != nil {
		return nil, err
	}
	images, err := parseProjectImages(text)
	if err != nil {
		return nil, err
	}
	out := &tailBuffer{max: 8 << 20}
	if err := s.callImages(ctx, imagesCall{Action: "look", Project: s.name, Images: images, Ask: ask}, out); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(out.String()), &looks); err != nil {
		return nil, fmt.Errorf("read the images: %w", err)
	}
	return looks, takeNames(looks, images)
}

// takeNames puts root's own reading of the project over what came back from the side of the stack.
func takeNames(looks []imageLook, images []projectImage) error {
	if len(looks) != len(images) {
		return errors.New("read the images: the answer is about other services")
	}
	for i := range looks {
		if looks[i].Service != images[i].Service {
			return errors.New("read the images: the answer is about other services")
		}
		looks[i].projectImage = images[i]
	}
	return nil
}

// imageName leaves no way out of the path of a request to Docker.
var imageName = lazyre.New(`\A[a-zA-Z0-9][a-zA-Z0-9_./:@-]{0,300}\z`)

var digest = lazyre.New(`\Asha(256|512):[0-9a-f]{1,128}\z`)

// parseProjectImages reads what Compose makes of the project, with all variables filled in.
func parseProjectImages(text string) ([]projectImage, error) {
	var project struct {
		Services map[string]struct {
			Image string
			Build json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(text), &project); err != nil {
		return nil, errors.New("read the project: Compose gave no valid answer") // the text has the secrets of the stack
	}
	images := []projectImage{}
	for service, def := range project.Services {
		image := projectImage{Service: service, Image: def.Image, Built: len(def.Build) > 0 && string(def.Build) != "null"}
		if image.Built && image.Image == "" {
			image.Image = service
		}
		if !imageName.MatchString(image.Image) || strings.Contains(image.Image, "..") {
			return nil, proto.Errorf("invalid", "the service %q has no valid image name", service)
		}
		images = append(images, image)
	}
	slices.SortFunc(images, func(a, b projectImage) int { return strings.Compare(a.Service, b.Service) })
	return images, nil
}

func runningServices(looks []imageLook) (services []string) {
	for _, l := range looks {
		if l.Runs {
			services = append(services, l.Service)
		}
	}
	return services
}

// usedTags is what to go back to: the images of the containers, not those that have the names. Somebody may have pulled since. If services
// with the same image differ, one that runs counts more than what is left of one that ended.
func usedTags(looks []imageLook) (tags []imageTag) {
	add := func(l imageLook, id string) {
		if l.moves() && id != "" && !slices.ContainsFunc(tags, func(t imageTag) bool { return t.Image == l.Image }) {
			tags = append(tags, imageTag{Image: l.Image, ID: id})
		}
	}
	for _, l := range looks {
		if l.Runs {
			add(l, l.Used)
		}
	}
	for _, l := range looks {
		add(l, cmp.Or(l.Used, l.Tagged))
	}
	return tags
}

func newTags(old []imageTag, looks []imageLook) (next []imageTag) {
	for _, tag := range old {
		i := slices.IndexFunc(looks, func(l imageLook) bool { return l.Image == tag.Image })
		if i >= 0 && looks[i].Tagged != "" && looks[i].Tagged != tag.ID {
			next = append(next, imageTag{Image: tag.Image, ID: looks[i].Tagged})
		}
	}
	return next
}

// imageStates has one entry for each image. If services with the same one differ, the older one counts.
func imageStates(looks []imageLook) []ops.ImageState {
	states := []ops.ImageState{}
	for _, l := range looks {
		state := l.state()
		i := slices.IndexFunc(states, func(s ops.ImageState) bool { return s.Image == state.Image })
		switch {
		case i < 0:
			states = append(states, state)
		case state.State == "newer":
			states[i] = state
		}
	}
	return states
}

func (l imageLook) state() ops.ImageState {
	state := ops.ImageState{Image: l.Image, State: "unknown"}
	if digest.MatchString(l.Newest) {
		state.Newest = l.Newest
	}
	digests := []string{}
	for _, d := range l.Digests {
		if _, own, _ := strings.Cut(d, "@"); digest.MatchString(own) {
			digests = append(digests, own)
		}
	}
	if len(digests) > 0 {
		state.Running = digests[0]
	}
	switch {
	case l.Built:
		state.State = "built"
	case l.pinned():
		state.State = "pinned"
	case state.Newest == "" || len(digests) == 0:
	case slices.Contains(digests, state.Newest):
		state.State, state.Running = "current", state.Newest
	default:
		state.State = "newer"
	}
	return state
}

// stackImagesHelper talks to the Docker of the stack, as the stack's user. The registries are asked by that Docker, too.
func stackImagesHelper([]string) error {
	if os.Geteuid() == 0 {
		return errors.New("usage, as a stack user: stack-images, with a call on stdin")
	}
	var call imagesCall
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		return fmt.Errorf("read the images: %w", err)
	}
	ctx, cancel := helperContext()
	defer cancel()
	switch call.Action {
	case "look":
		looks, err := lookAtProject(ctx, call)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(looks)
	case "tag":
		return tagImages(ctx, call.Tags)
	case "wait":
		ctx, cancel := context.WithTimeout(ctx, updatePatience)
		defer cancel()
		return waitForServices(ctx, call.Project, call.Services, updateSettle, updatePoll)
	case "clean":
		out, err := cleanImages(ctx, call.Project, call.Images, call.IDs)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(out)
	case "drop":
		return dropOldImages(ctx)
	case "remove":
		return removeImages(ctx, call.IDs)
	}
	return errors.New("unknown action")
}

type projectContainer struct {
	ID      string `json:"Id"`
	ImageID string
	State   string
	Labels  map[string]string
}

func (c projectContainer) service() string { return c.Labels["com.docker.compose.service"] }

// projectContainers also lists those that don't run.
func projectContainers(ctx context.Context, project string) (list []projectContainer, err error) {
	filters, err := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + project, "com.docker.compose.oneoff=False"}})
	if err != nil {
		return nil, err
	}
	err = dockerJSON(ctx, "GET", "/containers/json?all=1&filters="+url.QueryEscape(string(filters)), nil, &list)
	return list, err
}

func lookAtProject(ctx context.Context, call imagesCall) ([]imageLook, error) {
	containers, err := projectContainers(ctx, call.Project)
	if err != nil {
		return nil, err
	}
	asking, cancel := context.WithTimeout(ctx, registriesTime)
	defer cancel()
	newest := map[string]string{}
	looks := []imageLook{}
	for _, image := range call.Images {
		look := imageLook{projectImage: image}
		for _, c := range containers {
			if c.service() == image.Service && (look.Used == "" || !look.Runs && c.State == "running") {
				look.Used, look.Runs = c.ImageID, c.State == "running"
			}
		}
		tagged, err := inspectImage(ctx, image.Image)
		if err != nil {
			return nil, err
		}
		look.Tagged, look.Digests = tagged.ID, tagged.RepoDigests
		if look.Used != "" && look.Used != tagged.ID {
			used, err := inspectImage(ctx, look.Used)
			if err != nil {
				return nil, err
			}
			look.Digests = used.RepoDigests
		}
		if call.Ask && image.moves() {
			if _, asked := newest[image.Image]; !asked {
				newest[image.Image] = registryDigest(asking, image.Image)
			}
			look.Newest = newest[image.Image]
		}
		looks = append(looks, look)
	}
	return looks, nil
}

type localImage struct {
	ID                    string `json:"Id"`
	RepoTags, RepoDigests []string
}

// inspectImage returns nothing for an image that isn't there.
func inspectImage(ctx context.Context, name string) (image localImage, err error) {
	err = dockerJSON(ctx, "GET", "/images/"+name+"/json", nil, &image)
	if isGone(err) {
		return localImage{}, nil
	}
	return image, err
}

// registryDigest is empty if the registry gives no answer: it may be out of reach or want a login.
func registryDigest(ctx context.Context, image string) string {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	var found struct{ Descriptor struct{ Digest string } }
	if err := dockerJSON(ctx, "GET", "/distribution/"+image+"/json", nil, &found); err != nil {
		fmt.Fprintf(os.Stderr, "The registry gives no answer about %s\n", image)
		return ""
	}
	return found.Descriptor.Digest
}

// splitImage finds the tag behind the last colon, unless that belongs to the port of a registry.
func splitImage(image string) (repository, tag string) {
	if at := strings.LastIndexByte(image, ':'); at > strings.LastIndexByte(image, '/') {
		return image[:at], image[at+1:]
	}
	return image, "latest"
}

func tagImages(ctx context.Context, tags []imageTag) error {
	var failed []error
	for _, t := range tags {
		repository, tag := splitImage(t.Image)
		path := "/images/" + t.ID + "/tag?" + url.Values{"repo": {repository}, "tag": {tag}}.Encode()
		if err := dockerJSON(ctx, "POST", path, nil, nil); err != nil {
			failed = append(failed, fmt.Errorf("give %s its previous image: %w", t.Image, err))
		}
	}
	return errors.Join(failed...)
}

// removeImages leaves an image that a container uses or that has a name. One that was pulled by its digest has that as its name.
func removeImages(ctx context.Context, ids []string) error {
	var failed []error
	for _, id := range ids {
		image, err := inspectImage(ctx, id)
		if err == nil && (image.ID == "" || len(image.RepoTags) > 0) {
			continue
		}
		if err == nil {
			err = dockerJSON(ctx, "DELETE", "/images/"+id, nil, nil)
		}
		var refused *dockerError
		if errors.As(err, &refused) && (refused.Status == http.StatusConflict || refused.Status == http.StatusNotFound) {
			continue
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// dropOldImages removes what an earlier version of the project named by its digest. Docker refuses to delete what a container uses.
func dropOldImages(ctx context.Context) error {
	var images []localImage
	if err := dockerJSON(ctx, "GET", "/images/json", nil, &images); err != nil {
		return err
	}
	var used []projectContainer
	if err := dockerJSON(ctx, "GET", "/containers/json?all=1", nil, &used); err != nil {
		return err
	}
	old := []string{}
	for _, image := range images {
		if !slices.ContainsFunc(used, func(c projectContainer) bool { return c.ImageID == image.ID }) {
			old = append(old, image.ID)
		}
	}
	return removeImages(ctx, old)
}

// errEnded: waiting longer won't help.
var errEnded = errors.New("ended")

// waitForServices returns when every service has run without a break for as long as settle.
func waitForServices(ctx context.Context, project string, services []string, settle, poll time.Duration) error {
	var fineSince time.Time
	restarts, reason := -1, errors.New("the containers don't come to rest")
	before := map[string]int{}
	deadline, limited := ctx.Deadline()
	if !limited {
		return errors.New("waiting for containers needs a limit")
	}
	for {
		count, err := checkServices(ctx, project, services, before)
		if ctx.Err() != nil || deadline.Before(time.Now()) { // then err is only about that; a connection can notice it before ctx
			return fmt.Errorf("gave up waiting: %w", reason)
		}
		if errors.Is(err, errEnded) {
			return err
		}
		if err != nil {
			fineSince, reason = time.Time{}, err
		} else if fineSince.IsZero() || count != restarts {
			fineSince, restarts = time.Now(), count
		}
		if err == nil && time.Since(fineSince) >= settle {
			return nil
		}
		_ = sleep(ctx, poll)
	}
}

// checkServices counts how often Docker has started containers again. before gets the count of the first look at each: one that the update
// left alone brings its past along.
func checkServices(ctx context.Context, project string, services []string, before map[string]int) (restarts int, err error) {
	containers, err := projectContainers(ctx, project)
	if err != nil {
		return 0, err
	}
	for _, service := range services {
		if !slices.ContainsFunc(containers, func(c projectContainer) bool { return c.service() == service }) {
			return 0, fmt.Errorf("the service %s has no container: %w", service, errEnded)
		}
	}
	for _, c := range containers {
		if !slices.Contains(services, c.service()) { // such as one that only prepares something
			continue
		}
		again, err := checkContainer(ctx, c, before)
		if err != nil {
			return 0, err
		}
		restarts += again
	}
	return restarts, nil
}

func checkContainer(ctx context.Context, c projectContainer, before map[string]int) (restarts int, err error) {
	var now struct {
		RestartCount int
		State        struct {
			Status   string
			ExitCode int
			Health   *struct{ Status string }
		}
	}
	if err := dockerJSON(ctx, "GET", "/containers/"+c.ID+"/json", nil, &now); err != nil {
		return 0, err
	}
	if _, seen := before[c.ID]; !seen {
		before[c.ID] = now.RestartCount
	}
	restarts = now.RestartCount - before[c.ID]
	switch {
	case now.State.Status == "exited" || now.State.Status == "dead":
		return 0, fmt.Errorf("the service %s stopped with exit code %d: %w", c.service(), now.State.ExitCode, errEnded)
	case restarts >= updateRestarts:
		return 0, fmt.Errorf("the service %s crashes over and over, last with exit code %d: %w", c.service(), now.State.ExitCode, errEnded)
	case now.State.Status != "running":
		return 0, fmt.Errorf("the service %s is %s", c.service(), now.State.Status)
	case now.State.Health != nil && now.State.Health.Status != "healthy" && now.State.Health.Status != "none":
		return 0, fmt.Errorf("the service %s is not healthy: %s", c.service(), now.State.Health.Status)
	}
	return restarts, nil
}
