package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
)

func init() { Helpers["stack-fetch-image"] = stackFetchImageHelper }

// The containers of a stack may talk to private networks (ADR 8), so its Docker can, too. Only the registry that somebody types in is
// checked, by its name and once: a private address is refused. It is no wall. A public registry can still send Docker to a private address,
// by a redirect, with its address for tokens or by changing its name in the DNS.

const (
	// credentialsDir is a tmpfs that only the unit sees and that goes with it.
	credentialsDir = "/mnt"
	hubKey         = "https://index.docker.io/v1/" // Docker's name for its hub in its settings
	roomPoll       = 250 * time.Millisecond        // a fast disk fills 1 GB, which is what stays free, in half a second
)

type fetchImageCall struct {
	Image, Name        string // to fetch, and what to call it here
	Username, Password string
	MaxBytes           int64
}

func (a *Agent) StackFetchImage(ctx context.Context, in ops.StackFetchImageIn) (out ops.StackFetchImageOut, err error) {
	if err := buildReady(); err != nil {
		return out, err
	}
	if (in.Username == "") != (in.Password == "") {
		return out, proto.Errorf("invalid", "a private registry needs a user name and a password")
	}
	s, err := a.wakeStack(ctx, in.Name)
	if err != nil {
		return out, err
	}
	size := int64(in.ImageMB) << 20
	if err := enoughDisk([]diskNeed{{stacksDir, int64(roomForImage(in.ImageMB)) << 20}}); err != nil {
		return out, err
	}
	call := fetchImageCall{Image: in.Image, Name: releaseImage(in.Name, in.Number), Username: in.Username, Password: in.Password, MaxBytes: size}
	c, err := helperCall("stack-fetch-image", call)
	if err != nil {
		return out, err
	}
	watched, stop := watchRoom(ctx, stacksDir)
	defer stop()
	var image loadedImage
	err = s.askHelper(watched, c, &image, fmt.Sprintf("TemporaryFileSystem=%s:size=1M,mode=0700,uid=%d,gid=%d", credentialsDir, s.uid, s.gid))
	if err == nil {
		err = image.check()
	}
	if full := context.Cause(watched); errors.Is(full, errDiskFull) {
		return out, imageLeftNoRoom()
	}
	return ops.StackFetchImageOut{Digest: image.Digest, ImageID: image.ID, Size: image.Size}, err
}

// wakeStack makes sure that the stack's Docker runs.
func (a *Agent) wakeStack(ctx context.Context, name string) (s stack, err error) {
	unlock, err := a.locks.lock(ctx, "stack:"+name)
	if err != nil {
		return s, err
	}
	defer unlock()
	if s, err = findStack(name); err != nil {
		return s, err
	}
	return s, s.startDaemon(ctx)
}

var errDiskFull = errors.New("the disk is nearly full")

// watchRoom ends work when the disk gets full: a layer can unpack to far more than the registry says about it.
func watchRoom(ctx context.Context, folder string) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		for sleep(ctx, roomPoll) == nil {
			if free, err := space(folder); err == nil && free < diskReserve {
				cancel(errDiskFull)
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

func stackFetchImageHelper([]string) error {
	if os.Geteuid() == 0 {
		return errors.New("usage, as a stack user: stack-fetch-image, with a call on stdin")
	}
	var call fetchImageCall
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		return errors.New("read the call: not valid")
	}
	ctx, cancel := helperContext()
	defer cancel()
	image, err := fetchImage(ctx, call)
	return answer(image, withoutPassword(err, call.Password))
}

func withoutPassword(err error, password string) error {
	if err == nil || password == "" || !strings.Contains(err.Error(), password) {
		return err
	}
	return proto.Errorf("failed", "%s", strings.ReplaceAll(err.Error(), password, "***"))
}

// fetchImage asks the registry how large the image is before anything of it arrives, and then gets exactly what the answer was about.
func fetchImage(ctx context.Context, call fetchImageCall) (image loadedImage, err error) {
	host, repository, _ := splitReference(call.Image)
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", hostWithoutPort(host))
	if err != nil {
		return image, proto.Errorf("failed", "there is no registry with the name %s", hostWithoutPort(host))
	}
	if err := siteops.CheckPublic(hostWithoutPort(host), addresses); err != nil {
		return image, err
	}
	if err := writeCredentials(host, call); err != nil {
		return image, err
	}
	about, err := askRegistry(ctx, host+"/"+repository, call.Image)
	if err != nil {
		return image, err
	}
	if about.size > call.MaxBytes {
		return image, proto.Errorf("invalid", "the image is %d MB to download, and the limit is %d MB", about.size>>20, call.MaxBytes>>20)
	}
	note("Fetching %s (%d MB)", about.digest, about.size>>20)
	exact := host + "/" + repository + "@" + about.exact
	query := url.Values{"fromImage": {exact}, "platform": {"linux/" + runtime.GOARCH}}
	if err := dockerStream(ctx, "/images/create?"+query.Encode(), registryAuth(host, call), nil); err != nil {
		return image, registryError(err.Error())
	}
	image, err = nameFetched(ctx, exact, call.Name, about.digest)
	if err == nil && image.Size > call.MaxBytes { // the registry only said what the download is
		err = proto.Errorf("invalid", "the image takes %d MB here, and the limit is %d MB", image.Size>>20, call.MaxBytes>>20)
		return loadedImage{}, errors.Join(err, dockerJSON(ctx, "DELETE", "/images/"+call.Name, nil, nil))
	}
	return image, err
}

// nameFetched gives the image its name here and takes away the one with the digest, which would keep it after stack.prune.
func nameFetched(ctx context.Context, exact, name, topDigest string) (image loadedImage, err error) {
	repository, tag := splitImage(name)
	query := url.Values{"repo": {repository}, "tag": {tag}}
	if err := dockerJSON(ctx, "POST", "/images/"+exact+"/tag?"+query.Encode(), nil, nil); err != nil {
		return image, fmt.Errorf("name the image: %w", err)
	}
	if err := dockerJSON(ctx, "DELETE", "/images/"+exact, nil, nil); err != nil && !isGone(err) {
		return image, fmt.Errorf("take the old name from the image: %w", err)
	}
	image, err = lookAtLoaded(ctx, name)
	image.Digest = topDigest
	return image, err
}

// splitReference fills in what Docker does: its hub, and "library" for the official images there. version is a tag or a digest.
func splitReference(image string) (host, repository, version string) {
	repository = image
	if first, rest, ok := strings.Cut(image, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		host, repository = first, rest
	}
	if name, sum, ok := strings.Cut(repository, "@"); ok { // the digest counts, a tag before it doesn't
		repository, version = name, "@"+sum
		if at := strings.LastIndexByte(repository, ':'); at >= 0 {
			repository = repository[:at]
		}
	} else if at := strings.LastIndexByte(repository, ':'); at >= 0 {
		repository, version = repository[:at], repository[at:]
	}
	if host == "" || host == "index.docker.io" || host == "registry-1.docker.io" {
		host = "docker.io"
	}
	if host == "docker.io" && !strings.Contains(repository, "/") {
		repository = "library/" + repository
	}
	return host, repository, version
}

func hostWithoutPort(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}
	return host
}

func credentialKey(host string) string {
	if host == "docker.io" {
		return hubKey
	}
	return host
}

func writeCredentials(host string, call fetchImageCall) error {
	folder, err := os.OpenRoot(credentialsDir)
	if err != nil {
		return err
	}
	defer folder.Close()
	auths := map[string]any{}
	if call.Username != "" {
		auths[credentialKey(host)] = map[string]string{"auth": base64.StdEncoding.EncodeToString([]byte(call.Username + ":" + call.Password))}
	}
	data, err := json.Marshal(map[string]any{"auths": auths})
	if err != nil {
		return err
	}
	return folder.WriteFile("config.json", data, 0o600)
}

func registryAuth(host string, call fetchImageCall) http.Header {
	if call.Username == "" {
		return nil
	}
	data, _ := json.Marshal(map[string]string{"username": call.Username, "password": call.Password, "serveraddress": credentialKey(host)}) // only texts
	return http.Header{"X-Registry-Auth": {base64.URLEncoding.EncodeToString(data)}}
}

type registryAnswer struct {
	digest string // of what the name stands for, maybe a list of images
	exact  string // of the one image for this server
	size   int64
}

// manifest is that of an image, or the list of images for several processors.
type manifest struct {
	Manifests []platformImage
	Config    struct{ Size int64 }
	Layers    []struct{ Size int64 }
}

type platformImage struct {
	Digest   string
	Platform struct{ OS, Architecture, Variant string }
}

// baseVariants run on every processor of a kind. Docker takes them for "linux/amd64" and "linux/arm64", but not amd64/v3.
var baseVariants = map[string][]string{"amd64": {"", "v1"}, "arm64": {"", "v8", "8"}}

// forServer picks the only image that Docker could mean. With two of them it would be a guess which one the size belongs to.
func (m manifest) forServer(arch string) (string, error) {
	fits := slices.DeleteFunc(slices.Clone(m.Manifests), func(i platformImage) bool {
		return i.Platform.OS != "linux" || i.Platform.Architecture != arch || !slices.Contains(baseVariants[arch], i.Platform.Variant)
	})
	if len(fits) == 0 || !digest.MatchString(fits[0].Digest) {
		return "", proto.Errorf("invalid", "the image doesn't exist for the processor of this server (linux/%s)", arch)
	}
	if len(fits) > 1 {
		return "", proto.Errorf("invalid", "the registry has %d images for linux/%s under this name. Use the digest of the right one", len(fits), arch)
	}
	return fits[0].Digest, nil
}

func askRegistry(ctx context.Context, name, image string) (about registryAnswer, err error) {
	_, _, version := splitReference(image)
	top, m, err := readManifest(ctx, name+version)
	if err != nil {
		return about, err
	}
	about.digest, about.exact = top, top
	if len(m.Manifests) > 0 {
		if about.exact, err = m.forServer(runtime.GOARCH); err != nil {
			return about, err
		}
		if _, m, err = readManifest(ctx, name+"@"+about.exact); err != nil {
			return about, err
		}
	}
	about.size, err = m.size()
	return about, err
}

func (m manifest) size() (int64, error) {
	const most = 1 << 50 // keeps the sum from running over
	if len(m.Layers) == 0 || len(m.Layers) > maxImageEntries {
		return 0, proto.Errorf("invalid", "the registry has no image under this name, but something else")
	}
	if m.Config.Size < 0 || m.Config.Size > most {
		return 0, proto.Errorf("invalid", "the registry gives no valid size of the image")
	}
	total := m.Config.Size
	for _, l := range m.Layers {
		if l.Size < 0 || l.Size > most {
			return 0, proto.Errorf("invalid", "the registry gives no valid size of the image")
		}
		total += l.Size
	}
	return total, nil
}

func readManifest(ctx context.Context, reference string) (sum string, m manifest, err error) {
	raw := &limitedBuffer{max: maxImageJSON}
	_, err = exec.Run(ctx, exec.Cmd{
		Bin: exec.Docker, Args: []string{"buildx", "imagetools", "inspect", "--raw", reference}, Stdout: raw,
		Env: []string{"HOME=" + credentialsDir, "DOCKER_CONFIG=" + credentialsDir, "BUILDX_CONFIG=" + credentialsDir + "/buildx", "DOCKER_HOST=" + os.Getenv("DOCKER_HOST")},
	})
	if failed, ok := errors.AsType[*exec.Error](err); ok {
		return "", m, registryError(failed.Output)
	}
	if err != nil {
		return "", m, err
	}
	if err := json.Unmarshal(raw.Bytes(), &m); err != nil {
		return "", m, proto.Errorf("failed", "the registry gave no valid answer")
	}
	hash := sha256.Sum256(raw.Bytes())
	return "sha256:" + hex.EncodeToString(hash[:]), m, nil
}

// registryError turns the usual answers into plain words. "Not found" comes last: some registries say "denied" for it.
func registryError(text string) error {
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(strings.ToLower(text), strings.ToLower(w)) })
	}
	switch {
	case has(rateLimited...):
		return errRateLimited()
	case has("unauthorized", "forbidden", "denied", "failed to authorize", "no basic auth", "authentication required", "incorrect username or password"):
		return proto.Errorf("denied", "the registry refused the sign-in, or the image doesn't exist. Check its name, the user name and the password")
	case has("no matching manifest", "no match for platform"):
		return proto.Errorf("invalid", "the image doesn't exist for the processor of this server (linux/%s)", runtime.GOARCH)
	case has("not found", "manifest unknown", "name unknown"):
		return proto.Errorf("not_found", "the registry has no image with this name and version")
	case has("no space left on device"):
		return proto.Errorf("failed", "the disk of the server is full")
	case has("no such host", "connection refused", "i/o timeout", "network is unreachable", "no route to host", "context deadline exceeded"):
		return proto.Errorf("failed", "the registry doesn't answer")
	case has("server gave HTTP response to HTTPS client", "certificate"):
		return proto.Errorf("failed", "the registry has no valid HTTPS")
	}
	return proto.Errorf("failed", "the registry gave an error: %s", clamped(strings.TrimSpace(text)))
}

func imageLeftNoRoom() error {
	return proto.Errorf("failed", "the image was refused, because it left less than %d MB free on the disk of the server", diskReserve>>20)
}
