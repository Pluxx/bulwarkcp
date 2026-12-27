package server

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"bulwarkcp/internal/agent/validate"
)

func TestSplitReference(t *testing.T) {
	sum := "@sha256:" + strings.Repeat("a", 64)
	for image, want := range map[string][3]string{
		"postgres:18":                     {"docker.io", "library/postgres", ":18"},
		"acme/shop":                       {"docker.io", "acme/shop", ""},
		"docker.io/acme/shop:1":           {"docker.io", "acme/shop", ":1"},
		"index.docker.io/postgres:1":      {"docker.io", "library/postgres", ":1"},
		"ghcr.io/acme/shop:1" + sum:       {"ghcr.io", "acme/shop", sum},
		"registry.example:5000/a/b/c:1.2": {"registry.example:5000", "a/b/c", ":1.2"},
		"registry.example:5000/a" + sum:   {"registry.example:5000", "a", sum},
		"localhost/a":                     {"localhost", "a", ""},
	} {
		host, repository, version := splitReference(image)
		if got := [3]string{host, repository, version}; got != want {
			t.Errorf("%s: got %q, want %q", image, got, want)
		}
	}
}

func TestRegistryError(t *testing.T) {
	for text, want := range map[string]string{
		"toomanyrequests: You have reached your pull rate limit":              "failed: the registry allows no more",
		"failed to authorize: failed to fetch anonymous token: 403 Forbidden": "denied: the registry refused",
		"ERROR: ghcr.io/a/b:1: not found":                                     "not_found: the registry has no image",
		"pull access denied for x, repository does not exist or not found":    "denied: ",
		"no matching manifest for linux/amd64":                                "invalid: the image doesn't exist for the processor",
		"write: no space left on device":                                      "failed: the disk",
		"dial tcp: connect: connection refused":                               "failed: the registry doesn't answer",
		"tls: failed to verify certificate: x509":                             "failed: the registry has no valid HTTPS",
		"something else": "failed: the registry gave an error: something else",
	} {
		if err := registryError(text); !strings.HasPrefix(codeOf(err)+": "+err.Error(), want) {
			t.Errorf("%s: got %v, want %s", text, err, want)
		}
	}
	if err := withoutPassword(errors.New("login of s3cret failed"), "s3cret"); strings.Contains(err.Error(), "s3cret") {
		t.Errorf("the password is in %v", err)
	}
	if err := withoutPassword(nil, "s3cret"); err != nil {
		t.Error(err)
	}
}

func TestManifestSize(t *testing.T) {
	layers := func(sizes ...int64) (m manifest) {
		m.Config.Size = 1
		for _, s := range sizes {
			m.Layers = append(m.Layers, struct{ Size int64 }{s})
		}
		return m
	}
	if got, err := layers(10, 20).size(); err != nil || got != 31 {
		t.Errorf("%d, %v", got, err)
	}
	for name, m := range map[string]manifest{"none": layers(), "negative": layers(5, -5), "overflow": layers(1<<62, 1<<62), "many": layers(make([]int64, maxImageEntries+1)...)} {
		if got, err := m.size(); err == nil {
			t.Errorf("%s: accepted with %d", name, got)
		}
	}
}

func TestLoadedImageCheck(t *testing.T) {
	id := "sha256:" + strings.Repeat("a", 64)
	if err := (loadedImage{ID: id, Digest: id, Size: 1}).check(); err != nil {
		t.Error(err)
	}
	if err := (loadedImage{Cut: true}).check(); !errors.Is(err, errImageCut) {
		t.Errorf("cut: %v", err)
	}
	for _, bad := range []loadedImage{{}, {ID: "x"}, {ID: id, Digest: "x"}, {ID: id, Size: -1}} {
		if bad.check() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestRenderRun(t *testing.T) {
	command := []string{"/app", "a$b", "${HOME}", "- x: 1\n", "", `"'`}
	text, err := renderRun("app-a", command)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Services map[string]struct{ Command []string }
	}
	if err := yaml.Unmarshal([]byte(text), &got); err != nil || len(got.Services) != 1 {
		t.Fatalf("%v\n%s", err, text)
	}
	for i, arg := range got.Services["app-a"].Command {
		if strings.ReplaceAll(arg, "$$", "$") != command[i] || strings.Count(arg, "$")%2 != 0 {
			t.Errorf("argument %d: %q", i, arg)
		}
	}
}

func TestSplitRun(t *testing.T) {
	result, lines, ended := splitRun("one\n\x1b[31mtwo\n" + runResultMark + `{"exit_code":7}`)
	if !ended || result.ExitCode != 7 || !slices.Equal(lines, []string{"one", "two"}) {
		t.Errorf("%+v %q %v", result, lines, ended)
	}
	for _, text := range []string{"one\n", "", runResultMark, runResultMark + "x"} {
		if _, _, ended := splitRun(text); ended {
			t.Errorf("%q has a result", text)
		}
	}
	if _, lines, _ := splitRun(strings.Repeat("x\n", 1000)); len(lines) != maxRunLines {
		t.Errorf("%d lines", len(lines))
	}
}

func TestOldReleases(t *testing.T) {
	tags := []string{"bulwarkcp/shop:r1", "bulwarkcp/shop:r2", "bulwarkcp/shop2:r1", "bulwarkcp/shop:latest", "bulwarkcp/shop:r1x", "postgres:18", "x.example/bulwarkcp/shop:r1"}
	if got := oldReleases(tags, pruneCall{App: "shop", Keep: []int{2}}); !slices.Equal(got, tags[:1]) {
		t.Errorf("%q", got)
	}
}

func TestPruneKeepsDump(t *testing.T) {
	kept := pruneCall{Keep: []int{2}}
	if !kept.keepsDump(2) || kept.keepsDump(3) {
		t.Error("the dumps don't follow the releases")
	}
	kept.ForgetDumps = []int{2, 99}
	if kept.keepsDump(2) || len(oldReleases([]string{"bulwarkcp/shop:r2"}, pruneCall{App: "shop", Keep: kept.Keep, ForgetDumps: kept.ForgetDumps})) != 0 {
		t.Error("a forgotten dump must go, and the image of its release stay")
	}
	kept.ForgetDumps, kept.DropDumps = nil, true
	if kept.keepsDump(2) {
		t.Error("a dump outlives its database")
	}
}

func TestDumpFiles(t *testing.T) {
	folder := t.TempDir()
	home, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer home.Close()
	if numbers, err := listDumps(home); err != nil || len(numbers) != 0 {
		t.Errorf("without a folder: %v, %v", numbers, err)
	}
	if err := home.MkdirAll(dumpsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"r1.dump", "r7.dump", "r8.dump", "r9.dump", "part", "r0.dump", "r2.dump.bak", "mine.dump"} {
		if err := home.WriteFile(dumpsDir+"/"+name, []byte("xx"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for keep, want := range map[int][]int{0: {1}, 1: {1}, 3: {1, 9, 8}, 99: {1, 9, 8, 7}} { // release 1 again, after a rollback
		if got, err := newestDumps(home, 1, keep); err != nil || !slices.Equal(got, want) {
			t.Errorf("keep %d: %v, %v", keep, got, err)
		}
	}
	freed, err := pruneDumps(folder, func(n int) bool { return n == 8 })
	if left, _ := listDumps(home); err != nil || freed != 6 || !slices.Equal(left, []int{8}) {
		t.Errorf("freed %d, left %v, %v", freed, left, err)
	}
	if _, err := home.Stat(unfinishedDump); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an unfinished dump stayed: %v", err)
	}
	if _, err := home.Stat(dumpsDir + "/mine.dump"); err != nil {
		t.Errorf("a file that is no dump of a release: %v", err)
	}
}

func TestPostgresFrom(t *testing.T) {
	for _, c := range []struct {
		env  string
		want appDatabase
	}{
		{"", appDatabase{"c", "postgres", "", "postgres"}},
		{"POSTGRES_USER=app POSTGRES_PASSWORD=a=b", appDatabase{"c", "app", "a=b", "app"}},
		{"POSTGRES_USER=app POSTGRES_DB=shop", appDatabase{"c", "app", "", "shop"}},
	} {
		if got := postgresFrom("c", strings.Fields(c.env)); got != c.want {
			t.Errorf("%s: %+v", c.env, got)
		}
	}
	if (appDatabase{database: "postgres"}).maintenance() == "postgres" {
		t.Error("a database can't be renamed over a connection to itself")
	}
}

func TestSplitFrames(t *testing.T) {
	frame := func(stream byte, text string) []byte {
		return append(binary.BigEndian.AppendUint32([]byte{stream, 0, 0, 0}, uint32(len(text))), text...)
	}
	var stdout, stderr bytes.Buffer
	stream := slices.Concat(frame(1, "a"), frame(2, "warning"), frame(1, "b"))
	if err := splitFrames(&stdout, &stderr, bytes.NewReader(stream)); err != nil || stdout.String() != "ab" || stderr.String() != "warning" {
		t.Errorf("%q %q %v", stdout.String(), stderr.String(), err)
	}
	for _, cut := range []int{len(stream) - 1, len(stream) - 4} { // a dump that ends early is not a dump
		if err := splitFrames(&stdout, &stderr, bytes.NewReader(stream[:cut])); err == nil {
			t.Errorf("cut at %d: accepted", cut)
		}
	}
}

func TestRenderOverrideVolumes(t *testing.T) {
	volumes := []validate.AppVolume{{Key: "data", Name: "shop_data", Mounts: []validate.VolumeMount{{Service: "app-a", Target: "/data"}, {Service: "app-b", Target: "/data", ReadOnly: true}}}}
	got, err := renderOverride([]validate.ComposeService{{Name: "app-a"}, {Name: "database"}}, volumes)
	want := `# Generated by BulwarkCP. Changes are lost.
services:
    app-a:
        security_opt:
            - no-new-privileges:true
        volumes:
            - type: volume
              source: data
              target: /data
              volume:
                nocopy: true
    database:
        security_opt:
            - no-new-privileges:true
`
	if err != nil || got != want {
		t.Errorf("%v\n%s", err, got)
	}
}

func TestOwnVolumesNeedsFolders(t *testing.T) {
	folder := t.TempDir()
	home, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer home.Close()
	if err := ownVolumes(home, []string{"../../etc"}); err == nil {
		t.Error("a name with a path was accepted")
	}
	if err := ownVolumes(home, []string{"missing"}); err == nil {
		t.Error("a volume that is missing was accepted")
	}
	if err := home.MkdirAll(volumePath("v"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := home.Remove(volumePath("v")); err != nil {
		t.Fatal(err)
	}
	if err := home.Symlink(".", volumePath("v")); err != nil {
		t.Fatal(err)
	}
	if err := ownVolumes(home, []string{"v"}); err == nil {
		t.Error("a link in the place of a volume was followed")
	}
}

func TestManifestForServer(t *testing.T) {
	id := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	image := func(c, os, arch, variant string) (i platformImage) {
		i.Digest = id(c)
		i.Platform.OS, i.Platform.Architecture, i.Platform.Variant = os, arch, variant
		return i
	}
	for name, c := range map[string]struct {
		arch   string
		images []platformImage
		want   string // digest or error
	}{
		"plain":            {"amd64", []platformImage{image("a", "linux", "arm64", "v8"), image("b", "linux", "amd64", "")}, id("b")},
		"attestation":      {"amd64", []platformImage{image("a", "linux", "amd64", ""), image("b", "unknown", "unknown", "")}, id("a")},
		"newer processors": {"amd64", []platformImage{image("a", "linux", "amd64", "v3"), image("b", "linux", "amd64", "")}, id("b")},
		"only newer ones":  {"amd64", []platformImage{image("a", "linux", "amd64", "v3")}, "doesn't exist"},
		"ARM":              {"arm64", []platformImage{image("a", "linux", "arm64", "v8"), image("b", "linux", "arm", "v7")}, id("a")},
		"twice":            {"amd64", []platformImage{image("a", "linux", "amd64", ""), image("b", "linux", "amd64", "")}, "2 images"},
		"the same variant": {"arm64", []platformImage{image("a", "linux", "arm64", ""), image("b", "linux", "arm64", "v8")}, "2 images"},
		"Windows":          {"amd64", []platformImage{image("a", "windows", "amd64", "")}, "doesn't exist"},
		"no digest":        {"amd64", []platformImage{{Platform: image("a", "linux", "amd64", "").Platform}}, "doesn't exist"},
	} {
		got, err := (manifest{Manifests: c.images}).forServer(c.arch)
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: got %s", name, got)
		}
	}
}

func TestUnusedNames(t *testing.T) {
	const project = "image: postgres:18-alpine@sha256:aaa"
	call := pruneCall{App: "shop", Keep: []int{2}}
	for name, c := range map[string]struct {
		tags, digests string
		want          string
		gone          bool
	}{
		// Docker with containerd repeats the digest among the tags.
		"left by a fetch":              {"x.example/a@sha256:bbb", "x.example/a@sha256:bbb", "x.example/a@sha256:bbb", true},
		"left by a fetch, older store": {"", "x.example/a@sha256:bbb", "x.example/a@sha256:bbb", true},
		"database of the project":      {"postgres@sha256:aaa", "postgres@sha256:aaa", "", false},
		"old release":                  {"bulwarkcp/shop:r1", "bulwarkcp/shop@sha256:bbb", "bulwarkcp/shop:r1 bulwarkcp/shop@sha256:bbb", true},
		"old release, half named":      {"bulwarkcp/shop:r1 x.example/a@sha256:bbb", "x.example/a@sha256:bbb", "bulwarkcp/shop:r1 x.example/a@sha256:bbb", true},
		"kept release":                 {"bulwarkcp/shop:r2", "bulwarkcp/shop@sha256:bbb", "", false},
		"old and kept":                 {"bulwarkcp/shop:r1 bulwarkcp/shop:r2", "bulwarkcp/shop@sha256:bbb", "bulwarkcp/shop:r1", false},
		"of somebody else":             {"mine:1", "mine@sha256:bbb", "", false},
		"without a name":               {"", "", "", false},
	} {
		names, gone := unusedNames(storedImage{RepoTags: strings.Fields(c.tags), RepoDigests: strings.Fields(c.digests)}, project, call)
		if got := strings.Join(names, " "); got != c.want || gone != c.gone {
			t.Errorf("%s: %q, %v", name, got, gone)
		}
	}
}
