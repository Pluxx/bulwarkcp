package server

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/render"
)

func TestPickFiles(t *testing.T) {
	repository := packed(t,
		entry("README", "x"), tarFile{Header: tar.Header{Name: "service/", Typeflag: tar.TypeDir}}, entry("service/go.mod", "module x"),
		entry("service/"+panelDockerfile, "FROM evil"), entry("service/deploy/Dockerfile", "FROM scratch"), entry("services/other", "x"),
		tarFile{Header: tar.Header{Name: "service/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}})
	for _, c := range []struct {
		folder, dockerfile string
		archive            []byte
		names, want        string
	}{
		{"", "", repository, "README service/ service/go.mod service/" + panelDockerfile + " service/deploy/Dockerfile services/other service/link " + panelDockerfile, ""},
		{"service", "", repository, "go.mod deploy/Dockerfile link " + panelDockerfile, ""},
		{"service", "deploy/Dockerfile", repository, "go.mod deploy/Dockerfile link", ""},
		{"serv", "", repository, "", "no folder"},
		{"README", "", repository, "", "no folder"},
		{"service", "Dockerfile", repository, "", "no Dockerfile"},
		{"service", "", repository[:2000], "", "read the files"},
		{"service", "", repository[:len(repository)-1024], "", "not complete"},
	} {
		var out bytes.Buffer
		err := pickFiles(bytes.NewReader(c.archive), &out, buildCall{folder: c.folder, dockerfile: c.dockerfile})
		if c.want != "" {
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%+v: got %v, want %q", c.folder, err, c.want)
			}
			continue
		}
		names, last := []string{}, ""
		for r := tar.NewReader(&out); ; {
			h, err := r.Next()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(r)
			last = string(data)
			names = append(names, h.Name)
		}
		if got := strings.Join(names, " "); err != nil || got != c.names {
			t.Errorf("folder %q: %v\n got %s\nwant %s", c.folder, err, got, c.names)
		}
		if c.dockerfile == "" && last != render.GoDockerfile() {
			t.Errorf("folder %q: our Dockerfile is not the last file", c.folder)
		}
	}
}

func TestPickFilesTakesTheDockerfileThatIsThere(t *testing.T) {
	link := tarFile{Header: tar.Header{Name: "linked/Dockerfile", Typeflag: tar.TypeSymlink, Linkname: "deploy/Dockerfile"}}
	repository := packed(t, entry("Dockerfile", "FROM theirs"), entry("Dockerfile.dockerignore", "secret"), entry("sub/Dockerfile", "FROM sub"), link,
		entry("large/Dockerfile", strings.Repeat("#", maxDockerfile+1)))
	for _, c := range []struct{ folder, goPackage, want string }{
		{"", "", "FROM theirs|secret"}, {"sub", "", "FROM sub|"}, {"linked", "", "-> deploy/Dockerfile|"}, {"", "./cmd/a", render.GoDockerfile() + "|"}, {"large", "", ""},
	} {
		var out bytes.Buffer
		err := pickFiles(bytes.NewReader(repository), &out, buildCall{folder: c.folder, goPackage: c.goPackage})
		if c.want == "" {
			if err == nil || !strings.Contains(err.Error(), "larger than") {
				t.Errorf("%q: %v", c.folder, err)
			}
			continue
		}
		files := map[string]string{}
		for r := tar.NewReader(&out); ; {
			h, err := r.Next()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(r)
			if files[h.Name] = string(data); h.Linkname != "" {
				files[h.Name] = "-> " + h.Linkname
			}
		}
		if got := files[panelDockerfile] + "|" + files[panelDockerfile+".dockerignore"]; err != nil || got != c.want {
			t.Errorf("%q %q: %v, got %.60q", c.folder, c.goPackage, err, got)
		}
	}
}

func TestBuildArgs(t *testing.T) {
	ours := buildArgs(buildCall{image: "bulwarkcp/shop:r3", goPackage: "./cmd/a"})
	if !slices.Contains(ours, "--build-arg=BCP_PACKAGE=./cmd/a") || !slices.Contains(ours, "--file="+panelDockerfile) {
		t.Errorf("our Dockerfile: %q", ours)
	}
	theirs := buildArgs(buildCall{image: "bulwarkcp/shop:r3", dockerfile: "--allow=x"})
	if !slices.Contains(theirs, "--file=--allow=x") || slices.ContainsFunc(theirs, func(a string) bool { return strings.HasPrefix(a, "--build-arg") }) {
		t.Errorf("their Dockerfile: %q", theirs)
	}
	for _, args := range [][]string{ours, theirs} {
		if args[len(args)-1] != "-" || !slices.Contains(args, "--tag=docker.io/bulwarkcp/shop:r3") || strings.Contains(strings.Join(args, " "), "--allow ") {
			t.Errorf("%q", args)
		}
	}
}

func TestBuildLog(t *testing.T) {
	var lines []string
	log := &buildLog{out: func(l string) { lines = append(lines, l) }, left: 40}
	for _, raw := range []string{"\x1b[31mred\x1b[0m", "", "#5 sha256:abc 1.0MB / 9.0MB 0.2s", "#6 extracting sha256:abc", "#7 ...", "#7 [1/2] RUN true"} {
		log.line(raw)
	}
	if got := strings.Join(lines, "|"); got != "red|#7 [1/2] RUN true" {
		t.Errorf("lines: %q", got)
	}
	for range 100 {
		log.line("0123456789")
	}
	log.line("last")
	log.end()
	if len(lines) > 2+1+1+lastBuild || lines[len(lines)-1] != "last" || !strings.Contains(strings.Join(lines, "|"), "too long") {
		t.Errorf("a long log: %d lines, %q", len(lines), lines)
	}
	lines, log.left = nil, 1000
	log.line(strings.Repeat("ä", 5000))
	if len(lines) != 1 || len(lines[0]) > maxBuildLine+10 {
		t.Errorf("a long line was not cut")
	}
}

func TestBuildLogExplains(t *testing.T) {
	in := ops.StackBuildIn{Folder: "app", Dockerfile: "deploy/Dockerfile", MemoryMB: 512, DiskMB: 3072}
	for line, want := range map[string]string{
		"bulwarkcp-agent: BCP: no folder":                                "invalid: the repository has no folder app",
		"ERROR: failed to solve: failed to read dockerfile: open x":      "invalid: there is no file deploy/Dockerfile",
		"#9 0.1 BCP: no go.mod":                                          "invalid: there is no go.mod",
		`  11 | >>> [ -f go.mod ] || { echo "BCP: no go.mod"; exit 1; }`: "failed: the build failed: ended",
		"#9 0.1 a.go:4:2: missing go.sum entry for module providing":     "invalid: go.mod or go.sum is not complete",
		"#9 0.1 BCP: no program":                                         "invalid: the Go module has no program",
		"#9 0.1 BCP: several programs: ./cmd/a ./cmd/b ../x $(id)":       "invalid: the Go module has several programs. Choose one: ./cmd/a, ./cmd/b",
		"#9 fatal: could not read Username for 'https://github.com'":     "failed: a Go module comes from a private repository",
		"ERROR: 429 Too Many Requests":                                   "failed: the registry allows no more downloads",
		"dd: error writing '/x': No space left on device":                "failed: the build needs more than the 3072 MB of disk",
		"write /x: no space left on device":                              "failed: the build needs more than the 3072 MB of disk",
		"ERROR: process \"/bin/sh\" did not complete: exit code: 137":    "failed: the build needs more than its 512 MB of memory",
		"ERROR: x: no match for platform in manifest":                    "failed: an image that the Dockerfile uses doesn't exist for the processor",
		"ERROR: pull access denied, repository does not exist":           "failed: an image that the Dockerfile uses doesn't exist or is private",
		"ERROR: failed to solve: process \"/bin/sh -c x\" exit code: 7":  "failed: the build failed: failed to solve",
		"ERROR: failed to resolve source metadata for x.example/a:1: unexpected status from HEAD request to https://x.example/v2/a/manifests/1: 401 Unauthorized": "failed: an image that the Dockerfile uses doesn't exist or is private",
		"ERROR: failed to resolve source metadata for docker.io/library/nosuch:1: docker.io/library/nosuch:1: not found":                                          "failed: an image that the Dockerfile uses doesn't exist or is private",
		"#9 0.1 go: reading https://proxy.example/x.zip: 401 Unauthorized":                                                                                        "failed: the build failed: ended",
		"nothing that is known": "failed: the build failed: ended",
	} {
		log := &buildLog{out: func(string) {}, left: 1000}
		log.line(line)
		if err := log.explain(in, errors.New("ended")); !strings.HasPrefix(codeOf(err)+": "+err.Error(), want) {
			t.Errorf("%s:\n got %v\nwant %s", line, err, want)
		}
	}
	log := &buildLog{out: func(string) {}}
	log.line("write /x: no space left on device") // the first reason counts, also after the limit of the log
	log.line("signal: killed")
	if err := log.explain(in, nil); !strings.Contains(err.Error(), "disk") {
		t.Errorf("the first reason: %v", err)
	}
	if err := (&buildLog{}).explain(in, nil); !strings.Contains(err.Error(), "without an image") {
		t.Errorf("no reason: %v", err)
	}
}

func TestBuildSlot(t *testing.T) {
	var slot buildSlot
	ctx, release, err := slot.take(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := slot.take(t.Context(), "b"); codeOf(err) != "conflict" {
		t.Errorf("a second build: %v", err)
	}
	if err := slot.end(t.Context(), "b"); err != nil || ctx.Err() != nil {
		t.Errorf("the end of another app: %v, %v", err, ctx.Err())
	}
	go func(release func()) {
		<-ctx.Done()
		release()
		release()
	}(release)
	if err := slot.end(t.Context(), "a"); err != nil || !errors.Is(context.Cause(ctx), errBuildEnded) {
		t.Errorf("the end: %v, %v", err, context.Cause(ctx))
	}
	_, release, err = slot.take(t.Context(), "b")
	if err != nil {
		t.Fatalf("after the end: %v", err)
	}
	defer release()
	impatient, cancel := context.WithCancel(t.Context())
	cancel()
	if err := slot.end(impatient, "b"); !errors.Is(err, context.Canceled) {
		t.Errorf("waiting without a context: %v", err)
	}
}

func TestBuildRoom(t *testing.T) {
	if err := enoughMemory(1<<30, 1<<30); err != nil {
		t.Error(err)
	}
	if err := enoughMemory(1<<30-1, 1<<30); err == nil || !strings.Contains(err.Error(), "1024 MB") {
		t.Errorf("memory: %v", err)
	}
	folder := t.TempDir()
	free, err := space(folder)
	if err != nil {
		t.Fatal(err)
	}
	half := max(free-buildReserve, 0)/2 + 64<<20
	if err := enoughDisk([]diskNeed{{folder, half}, {folder, half}}); codeOf(err) != "conflict" {
		t.Errorf("two needs on one disk: %v", err)
	}
	if err := enoughDisk([]diskNeed{{folder + "/missing", 0}}); err == nil {
		t.Error("a folder that is missing")
	}
}

func TestBuilderNumbers(t *testing.T) {
	last := builder{uid: lastBuildUID}
	if got := (builder{uid: firstBuildUID}).subIDSpan(); got != "2068000000-2068065535" {
		t.Errorf("first: %s", got)
	}
	if got := last.subIDSpan(); got != "2133470464-2133535999" { // below 2^31
		t.Errorf("last: %s", got)
	}
	got, err := parseTenants("b_shop:x:66000:66000::"+buildsDir+"/shop:/usr/sbin/nologin\nb_person:x:1000:1000::/home/b_person:/bin/sh\n", "b_shop:2068000000:65536\n")
	if err != nil || len(got) != 1 || !got[0].build || got[0].stack || got[0].uid != 66000 || len(got[0].extra) != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
	rules := localPorts(nil, got, nil, 0)
	if len(rules.Builds) != 2 || len(rules.Stacks)+len(rules.Sites) != 0 {
		t.Errorf("rules: %+v", rules)
	}
}

func TestStackPortsNext(t *testing.T) {
	a, b, c := publishedPort{Protocol: "tcp", Port: 8080}, publishedPort{Protocol: "tcp", Port: 8081}, publishedPort{Protocol: "udp", Port: 53}
	// b was public and becomes private; the old version still offers it to everybody.
	next := stackPorts{Current: []publishedPort{a, b, c}, Loopback: []publishedPort{a}}.next([]publishedPort{a, b}, []publishedPort{a, b})
	if !slices.Equal(next.closed(), []publishedPort{a}) || !slices.Equal(next.Open, []publishedPort{b}) || !slices.Equal(next.Old, []publishedPort{c}) {
		t.Errorf("%+v", next)
	}
	if settled := (stackPorts{Current: next.Current, Loopback: next.Loopback}); !slices.Equal(settled.closed(), []publishedPort{a, b}) {
		t.Errorf("settled: %+v", settled)
	}
	if public := next.next([]publishedPort{a}, nil); public.Loopback == nil || len(public.closed()) != 0 {
		t.Errorf("a port that becomes public: %+v", public)
	}
	if fresh := (stackPorts{}).next([]publishedPort{a}, []publishedPort{a}); !slices.Equal(fresh.closed(), []publishedPort{a}) {
		t.Errorf("a new stack: %+v", fresh)
	}
}

func TestFittingDisk(t *testing.T) {
	for _, c := range []struct{ wanted, room, want int }{{6144, 50000, 6144}, {6144, 5500, 5120}, {6144, 5130, 5120}, {6144, 1000, 3072}, {6144, -500, 3072}, {3072, 50000, 3072}} {
		if got := fittingDisk(c.wanted, c.room); got != c.want {
			t.Errorf("fittingDisk(%d, %d) = %d, want %d", c.wanted, c.room, got, c.want)
		}
	}
}

func TestSizeForBuild(t *testing.T) {
	for name, c := range map[string]struct{ kept, wanted, room, want int }{
		"none":                {0, 6144, 50000, 6144},
		"kept":                {4096, 6144, 50000, 4096},
		"kept, just enough":   {4096, 6144, 4096, 4096},
		"kept, no room":       {6144, 6144, 5130, 5120},
		"kept, hardly room":   {6144, 6144, 1000, 3072},
		"larger than allowed": {6144, 4096, 50000, 4096},
		"too small":           {1024, 6144, 50000, 6144},
	} {
		if got := sizeForBuild(c.kept, c.wanted, c.room); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

func TestLoopUses(t *testing.T) {
	devices := t.TempDir()
	for name, file := range map[string]string{"loop0": "/var/lib/a.img\n", "loop1": buildsDir + "/shop.busy\n"} {
		if err := os.MkdirAll(devices+"/"+name+"/loop", 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(devices+"/"+name+"/loop/backing_file", []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for file, want := range map[string]bool{buildsDir + "/shop.busy": true, buildsDir + "/shop": false, buildsDir + "/other.busy": false} {
		if got, err := loopUses(devices, file); err != nil || got != want {
			t.Errorf("%s: %v, %v", file, got, err)
		}
	}
}

func TestClearDisk(t *testing.T) {
	folder := t.TempDir()
	disk, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.Close()
	if err := clearDisk(folder); err != nil {
		t.Errorf("a new disk: %v", err)
	}
	outside := t.TempDir()
	for _, name := range []string{"data/containerd/x", "data/buildkit/x", "data/plugins/x", "data/containers/x", "buildx/instances", ".config/cdi", "lost+found"} {
		if err := disk.MkdirAll(name, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(disk.Symlink(outside, "data/volumes"), disk.WriteFile("daemon.json", nil, 0o600), os.WriteFile(outside+"/kept", nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := clearDisk(folder); err != nil {
		t.Fatal(err)
	}
	var left []string
	err = fs.WalkDir(disk.FS(), ".", func(path string, _ fs.DirEntry, err error) error {
		left = append(left, path)
		return err
	})
	if want := []string{".", "data", "data/buildkit", "data/buildkit/x", "data/containerd", "data/containerd/x", "lost+found"}; err != nil || !slices.Equal(left, want) {
		t.Errorf("left: %q, %v", left, err)
	}
	if !exists(outside + "/kept") {
		t.Error("a link was followed")
	}
	if err := errors.Join(disk.RemoveAll("data"), disk.Symlink(outside, "data")); err != nil {
		t.Fatal(err)
	}
	if err := clearDisk(folder); err != nil || !exists(outside+"/kept") || exists(folder+"/data") {
		t.Errorf("a link in the place of the cache: %v", err)
	}
}

func TestSweepWaitsForTheStack(t *testing.T) {
	a := &Agent{}
	unlock, err := a.locks.lock(t.Context(), "stack:nosuchstack")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := a.sweepBuilder(ctx, "nosuchstack"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a builder went while its stack was being made: %v", err)
	}
	unlock()
	if err := a.sweepBuilder(t.Context(), "nosuchstack"); err != nil {
		t.Errorf("a builder without a stack: %v", err)
	}
}
