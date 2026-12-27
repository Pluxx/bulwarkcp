package server

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/render"
)

func init() { Helpers["stack-build"] = stackBuildHelper }

const (
	// panelDockerfile is put into the files of a repository. One of the same name in it is left out.
	panelDockerfile = ".bulwarkcp.Dockerfile"
	maxDockerfile   = 512 << 10
	daemonPatience  = time.Minute
	// buildCache is what Docker keeps on the disk of the app for the next build.
	buildCache = "2GB"
)

// buildCall comes as arguments, because stdin has the files. Everybody on the server can read it, and nothing in it is a secret.
type buildCall struct{ image, folder, dockerfile, goPackage string }

// stackBuildHelper is the first process of the build's unit: the files of a commit on stdin, the image on stdout, the log on stderr. When
// it ends, systemd ends everything else.
func stackBuildHelper(args []string) error {
	if len(args) != 4 || os.Geteuid() == 0 {
		return errors.New("usage, as the user of a build: stack-build <image> <folder> <dockerfile> <package>")
	}
	if err := protectHelper(); err != nil {
		return err
	}
	ctx, cancel := helperContext()
	defer cancel()
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if err := clearDisk(buildRoot); err != nil {
		return fmt.Errorf("clear the disk of the build: %w", err)
	}
	env := []string{
		"HOME=" + runtime, "XDG_RUNTIME_DIR=" + runtime, "DOCKER_CONFIG=" + runtime + "/client", "DOCKER_HOST=unix://" + runtime + "/docker.sock",
		"DOCKERD_ROOTLESS_ROOTLESSKIT_NET=pasta", "BUILDX_CONFIG=" + runtime + "/buildx",
	}
	if err := startBuildDaemon(ctx, cancel, runtime, env); err != nil {
		return err
	}
	return runBuild(ctx, buildCall{args[0], args[1], args[2], args[3]}, os.Stdin, os.Stdout, env)
}

// keptData is all that a build takes over from the last one: the layers and what belongs to them. dockerd reads the rest of its folder in
// the network of the server, and would start plugins and containers that it finds there.
var keptData = map[string]bool{"containerd": true, "buildkit": true}

// clearDisk leaves only the cache on the disk of the build.
func clearDisk(folder string) error {
	disk, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer disk.Close()
	if err := clearFolder(disk, ".", map[string]bool{"data": true, "lost+found": true}); err != nil {
		return err
	}
	if err := clearFolder(disk, "data", keptData); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func clearFolder(disk *os.Root, folder string, keep map[string]bool) error {
	entries, err := fs.ReadDir(disk.FS(), folder)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if keep[e.Name()] && e.IsDir() {
			continue
		}
		if err := disk.RemoveAll(path.Join(folder, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func buildDaemonConfig() ([]byte, error) {
	return json.Marshal(map[string]any{
		"data-root":  buildRoot + "/data",
		"log-driver": "none",
		"features":   map[string]bool{"containerd-snapshotter": true},
		"builder": map[string]any{
			"entitlements": map[string]bool{"network-host": false, "security-insecure": false},
			"gc":           map[string]any{"enabled": true, "defaultReservedSpace": buildCache},
		},
	})
}

// startBuildDaemon returns when Docker answers. If it ends later, stop ends the build.
func startBuildDaemon(ctx context.Context, stop func(), runtime string, env []string) error {
	config, err := buildDaemonConfig()
	if err != nil {
		return err
	}
	folder, err := os.OpenRoot(runtime)
	if err != nil {
		return err
	}
	defer folder.Close()
	if err := folder.WriteFile("daemon.json", config, 0o600); err != nil {
		return fmt.Errorf("write the settings of Docker: %w", err)
	}
	log, ended := &tailBuffer{max: 2 << 10}, make(chan error, 1)
	env = append(env, "BUILDKIT_STEP_LOG_MAX_SIZE=2097152", "BUILDKIT_STEP_LOG_MAX_SPEED=204800")
	go func() {
		_, err := exec.Run(ctx, exec.Cmd{Bin: exec.DockerdRootless, Args: []string{"--config-file=" + runtime + "/daemon.json"}, Env: env,
			Log: func(line string) { fmt.Fprintln(log, line) }})
		ended <- errors.Join(errors.New("Docker for the build ended"), err) //nolint:staticcheck // a name
		stop()
	}()
	if err := os.Setenv("DOCKER_HOST", "unix://"+runtime+"/docker.sock"); err != nil {
		return err
	}
	for deadline := time.Now().Add(daemonPatience); ; {
		if err := dockerJSON(ctx, "GET", "/version", nil, nil); err == nil {
			return nil
		}
		select {
		case err := <-ended:
			return fmt.Errorf("start Docker for the build: %w: %s", err, log)
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("docker for the build doesn't answer: %s", log)
		}
	}
}

// runBuild hands the files over as a stream, so that they need no room of their own.
func runBuild(ctx context.Context, call buildCall, code io.Reader, image io.Writer, env []string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r, w := io.Pipe()
	picked := make(chan error, 1)
	go func() {
		err := pickFiles(bufio.NewReaderSize(code, 256<<10), w, call)
		if err != nil {
			cancel()
		}
		picked <- errors.Join(err, w.CloseWithError(err))
	}()
	_, err := exec.Run(ctx, exec.Cmd{
		Bin: exec.Docker, Args: buildArgs(call), Env: env, Stdin: r, Stdout: image,
		Log: func(line string) { fmt.Fprintln(os.Stderr, line) },
	})
	r.CloseWithError(errStopReading)
	if pickErr := <-picked; pickErr != nil && !errors.Is(pickErr, errStopReading) {
		return pickErr
	}
	if failed, ok := errors.AsType[*exec.Error](err); ok { // its output is on stderr already
		return fmt.Errorf("docker buildx ended with the code %d", failed.Code)
	}
	return err
}

var errStopReading = errors.New("the build reads no more")

func buildArgs(call buildCall) []string {
	args := []string{
		"buildx", "build", "--progress=plain", "--provenance=false", "--sbom=false", "--pull=false", "--ulimit=nofile=65536",
		"--tag=docker.io/" + call.image, "--output=type=docker,dest=-,compression=uncompressed,force-compression=true",
	}
	if call.dockerfile == "" {
		args = append(args, "--file="+panelDockerfile, "--build-arg=BCP_PACKAGE="+call.goPackage)
	} else {
		args = append(args, "--file="+call.dockerfile)
	}
	return append(args, "-")
}

// pickFiles leaves only the folder of the app, as the root of the build. If nobody named a Dockerfile, panelDockerfile becomes a copy
// of the one that is there, or ours: Docker needs the name before the files have been seen. Naming a program asks for ours.
func pickFiles(code io.Reader, to io.Writer, call buildCall) error {
	end := &tarEnd{Reader: code}
	r, w := tar.NewReader(end), tar.NewWriter(to)
	found, copies := map[string]bool{}, map[string]string{}
	if call.dockerfile == "" && call.goPackage == "" {
		copies = map[string]string{"Dockerfile": panelDockerfile, "Dockerfile.dockerignore": panelDockerfile + ".dockerignore"}
	}
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read the files of the repository: %w", err)
		}
		name, inside := belowFolder(strings.TrimSuffix(h.Name, "/"), call.folder)
		if !inside || strings.HasPrefix(name, panelDockerfile) {
			continue
		}
		found["."], found[name] = true, true
		h.Name = name
		if h.Typeflag == tar.TypeDir {
			h.Name += "/"
		}
		var file io.Reader = r
		if copied := copies[name]; copied != "" && h.Typeflag != tar.TypeDir {
			content, err := io.ReadAll(io.LimitReader(r, maxDockerfile+1))
			if err != nil || len(content) > maxDockerfile {
				return errors.Join(fmt.Errorf("%s is larger than %d KB, or can't be read", name, maxDockerfile>>10), err)
			}
			twin := *h
			twin.Name = copied
			if err := writeFile(w, &twin, bytes.NewReader(content)); err != nil {
				return err
			}
			file, found[copied] = bytes.NewReader(content), true
		}
		if err := writeFile(w, h, file); err != nil {
			return err
		}
	}
	if call.dockerfile == "" && !found[panelDockerfile] {
		file := render.GoDockerfile()
		if err := writeFile(w, &tar.Header{Typeflag: tar.TypeReg, Name: panelDockerfile, Mode: 0o644, Size: int64(len(file))}, strings.NewReader(file)); err != nil {
			return err
		}
	}
	if _, err := io.Copy(io.Discard, end); err != nil {
		return err
	}
	switch {
	case !end.complete():
		return errors.New("the files of the repository are not complete")
	case !found["."] && call.folder != "":
		return errors.New(buildNote + "no folder")
	case call.dockerfile != "" && !found[call.dockerfile]:
		return errors.New(buildNote + "no Dockerfile")
	}
	return w.Close()
}

func writeFile(w *tar.Writer, h *tar.Header, content io.Reader) error {
	if err := w.WriteHeader(h); err != nil {
		return err
	}
	_, err := io.Copy(w, content) // nothing is unpacked, and the disk of the build has a limit
	return err
}

func belowFolder(name, folder string) (string, bool) {
	if folder == "" {
		return name, true
	}
	return strings.CutPrefix(name, folder+"/")
}
