package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/jobs"
)

func blocksOf(t *testing.T, content []byte) []byte {
	t.Helper()
	var stream bytes.Buffer
	out := blockWriter{&stream}
	if _, err := out.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := out.end(); err != nil {
		t.Fatal(err)
	}
	return stream.Bytes()
}

func TestBlocksTellAnEndFromABreak(t *testing.T) {
	content := bytes.Repeat([]byte("bulwark"), maxBlock/3) // more than one block
	stream := blocksOf(t, content)
	if got, err := io.ReadAll(&blockReader{from: bytes.NewReader(stream)}); err != nil || !bytes.Equal(got, content) {
		t.Fatal(len(got), err)
	}
	for _, length := range []int{0, 1, 4, 5, maxBlock + 4, maxBlock + 6, len(stream) - 5, len(stream) - 4, len(stream) - 1} {
		if _, err := io.ReadAll(&blockReader{from: bytes.NewReader(stream[:length])}); !errors.Is(err, errBrokenOff) {
			t.Errorf("cut after %d bytes: %v", length, err)
		}
	}
	if _, err := io.ReadAll(&blockReader{from: strings.NewReader("\xff\xff\xff\xffx")}); err == nil {
		t.Error("a block of 4 GB was accepted")
	}
}

func TestRestoreRefusesIncompleteArchives(t *testing.T) {
	home := stackHome(t, map[string]string{"compose.yaml": "", ".env": "", "a/one": "1", "b/two": "2"})
	var whole bytes.Buffer
	if err := packStack(context.Background(), home, false, &whole); err != nil {
		t.Fatal(err)
	}
	archive, err := io.ReadAll(&blockReader{from: &whole})
	if err != nil {
		t.Fatal(err)
	}
	last := bytes.LastIndex(archive, []byte("b/two\x00"))
	if last < 0 {
		t.Fatal("b/two is not in the archive")
	}
	between := last &^ 511 // tar alone finds nothing wrong with this one
	for name, stream := range map[string][]byte{
		"no end mark":          bytes.TrimSuffix(blocksOf(t, archive), []byte{0, 0, 0, 0}),
		"cut between files":    blocksOf(t, archive[:between]),
		"cut inside of a file": blocksOf(t, archive[:last]),
		"empty":                blocksOf(t, nil),
	} {
		if _, err := unpackStack(context.Background(), home, bytes.NewReader(stream)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := unpackStack(context.Background(), home, bytes.NewReader(blocksOf(t, archive))); err != nil {
		t.Error("the whole archive:", err)
	}
}

func stackHome(t *testing.T, files map[string]string) *os.Root {
	t.Helper()
	home, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { home.Close() })
	fill(t, home, files)
	return home
}

func fill(t *testing.T, home *os.Root, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := errors.Join(home.MkdirAll(filepath.Dir(name), 0o755), home.WriteFile(name, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
}

func filesIn(t *testing.T, home *os.Root) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(home.Name(), func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		name, _ := filepath.Rel(home.Name(), p)
		data, err := os.ReadFile(p)
		found[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestSwapReplacesAllOrNothing(t *testing.T) {
	const nameless = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	volume := func(name, file string) string { return volumePath(name) + "/" + file }
	files := map[string]string{
		"compose.yaml": "new", ".env": "new", ".bulwarkcp/override.yaml": "new", ".local/share/docker/image": "layer",
		"data/changed": "new", "data/added": "new", "added": "new",
		volume("db", "changed"): "new", volume("db", "added"): "new", volume("later", "file"): "new", volume(nameless, "file"): "new",
	}
	stored := map[string]string{
		"compose.yaml": "old", ".env": "old", ".hidden": "old", "data/changed": "old", "data/deleted": "old", "deleted": "old",
		volume("db", "changed"): "old", volume("db", "deleted"): "old", volume("gone", "file"): "old",
	}
	home := stackHome(t, files)
	source := stackHome(t, stored)
	var archive bytes.Buffer
	if err := packStack(context.Background(), source, false, &archive); err != nil {
		t.Fatal(err)
	}
	fill(t, home, map[string]string{restoreFolder + "/leftover": "of an interrupted restore"})
	missing, err := unpackStack(context.Background(), home, &archive)
	if err != nil || !slices.Equal(missing, []string{"gone"}) {
		t.Fatal(missing, err)
	}
	fill(t, home, map[string]string{volume("created", "file"): "from the image"}) // by Compose
	before := filesIn(t, home)
	if half, err := tradeAll(home, []string{"added", "data", "deleted", volumePath("db"), "neither"}); err == nil || half {
		t.Fatal("something that doesn't exist was replaced, or the rest not brought back:", half, err)
	}
	if after := filesIn(t, home); !equalFiles(before, after) {
		t.Fatalf("after a failure: %v", after)
	}

	answer := swapStack(home)
	if answer.Failed != "" || !slices.Equal(answer.Skipped, []string{"gone"}) {
		t.Fatalf("%+v", answer)
	}
	if old, err := home.ReadFile(restoreFolder + "/data/added"); err != nil || string(old) != "new" {
		t.Error("the old files are gone before the result is known:", err)
	}
	if err := home.RemoveAll(restoreFolder); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"compose.yaml": "new", ".env": "new", ".bulwarkcp/override.yaml": "new", ".local/share/docker/image": "layer",
		"data/changed": "old", "data/deleted": "old", "deleted": "old",
		volume("db", "changed"): "old", volume("db", "deleted"): "old", volume(nameless, "file"): "new",
		volume("created", "file"): "from the image",
	}
	if after := filesIn(t, home); !equalFiles(want, after) {
		t.Errorf("after the swap: %v", after)
	}
	if entries, err := os.ReadDir(home.Name() + "/" + volumePath("later")); err != nil || len(entries) != 0 {
		t.Error("the volume that is newer than the backup is not empty:", entries, err)
	}
}

func equalFiles(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for name, content := range a {
		if other, ok := b[name]; !ok || other != content {
			return false
		}
	}
	return true
}

// Whoever controls the stack can put links everywhere.
func TestSwapStaysInTheStack(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(outside+"/file", []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{panelFolder, restoreFolder, stackVolumes, volumePath("db")} {
		home := stackHome(t, map[string]string{"compose.yaml": "", ".env": ""})
		if err := errors.Join(home.MkdirAll(filepath.Dir(link), 0o755), home.Symlink(outside, link)); err != nil {
			t.Fatal(err)
		}
		_, unpacked := unpackStack(context.Background(), home, bytes.NewReader(nil))
		swapped := swapStack(home)
		if unpacked == nil || swapped.Failed == "" && link != restoreFolder { // that link is deleted, not followed
			t.Errorf("%s: %v, %v", link, unpacked, swapped)
		}
		if data, err := os.ReadFile(outside + "/file"); err != nil || string(data) != "other" {
			t.Errorf("%s: %q, %v", link, data, err)
		}
	}
}

func TestOnlyUserNamespacesMayWorkOnStacks(t *testing.T) {
	for ids, mapped := range map[string]bool{
		"         0          0 4294967295\n": false, "": false,
		"         0       1001          1\n         1     165536      65536\n": true,
		"      1000       1000          1\n":                                   false,
	} {
		if isMapped(ids) != mapped {
			t.Errorf("%q: %v", ids, !mapped)
		}
	}
	if err := stackDataHelper([]string{"clean"}); err == nil {
		t.Error("the helper ran outside of a user namespace")
	}
}

func TestStartOrder(t *testing.T) {
	order := func(list ...pausedContainer) string {
		var steps []string
		for _, step := range startOrder(list) {
			var ids []string
			for _, c := range step {
				ids = append(ids, c.ID)
			}
			steps = append(steps, strings.Join(ids, "+"))
		}
		return strings.Join(steps, " ")
	}
	container := func(id, needs string) pausedContainer {
		return toPause(dockerContainer{ID: id, Labels: map[string]string{"com.docker.compose.service": id, "com.docker.compose.depends_on": needs}})
	}
	web := container("web", "app:service_healthy:false,off:service_started:true")
	app := container("app", "db:service_healthy:true,cache:service_started:false")
	if len(app.Needs) != 2 || !app.Needs[0].Healthy || app.Needs[1].Healthy {
		t.Errorf("%+v", app.Needs)
	}
	if got := order(web, app, container("db", ""), container("cache", "")); got != "db+cache app web" {
		t.Error(got)
	}
	if got := order(container("a", "b:service_started:false"), container("b", "a:service_started:false"), container("self", "self::")); got != "self a+b" {
		t.Error(got)
	}
}

// The job waits for exactly this line, see jobs.StackSwapStarts.
func TestTheJobKnowsWhenTheSwapStarts(t *testing.T) {
	if swapStarts != jobs.StackSwapStarts {
		t.Errorf("%q, %q", swapStarts, jobs.StackSwapStarts)
	}
}

func TestFilePipeDoesNotWaitForTheSlowSide(t *testing.T) {
	sent := make(chan struct{})
	err := filePipe(func(w *os.File) error {
		_, err := w.WriteString("the end")
		close(sent)
		return err
	}, func(r *os.File) error {
		<-sent
		if text, err := io.ReadAll(r); err != nil || string(text) != "the end" {
			t.Error(string(text), err)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	refused := errors.New("refused")
	err = filePipe(func(w *os.File) error {
		_, err := io.Copy(w, rand.Reader)
		return err
	}, func(*os.File) error { return refused })
	if !errors.Is(err, refused) || !errors.Is(err, syscall.EPIPE) {
		t.Error(err)
	}
}

func TestStreamWatch(t *testing.T) {
	const limit = 20 * time.Millisecond
	silent, w := io.Pipe()
	defer w.Close()
	ctx, watch := watchStream(t.Context(), limit, false)
	watch.Reader = silent
	go func() { _, _ = watch.Read(make([]byte, 1)) }()
	<-ctx.Done()
	if err := watch.verdict(ctx, ctx.Err()); !strings.Contains(fmt.Sprint(err), "stood still") {
		t.Error(err)
	}
	for _, tail := range []bool{false, true} { // restic may work for hours after the end, the process of a stack may not
		ctx, watch := watchStream(t.Context(), limit, tail)
		watch.Reader = strings.NewReader("x")
		if _, err := io.ReadAll(watch); err != nil {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			if !tail {
				t.Error("ended after the end of the stream")
			}
		case <-time.After(5 * limit):
			if tail {
				t.Error("a process that never ends was not noticed")
			}
		}
	}
}

func TestDeclaredVolumes(t *testing.T) {
	names, err := declaredVolumes(`{"name":"x","volumes":{"db":{"name":"x_db"},"other":{"name":"theirs","external":true}}}`)
	if err != nil || !slices.Equal(names, []string{"x_db"}) {
		t.Error(names, err)
	}
	if names, err := declaredVolumes(`{"name":"x"}`); err != nil || names != nil {
		t.Error(names, err)
	}
}

// Not every machine that runs the tests has restic; the VM test covers the same.
func TestBrokenArchiveLeavesNoSnapshot(t *testing.T) {
	if _, err := osexec.LookPath(exec.Restic.String()); err != nil {
		t.Skip("restic is missing")
	}
	folder := t.TempDir()
	job := resticJob{Stack: "demo", Repository: folder, Password: "secret"}
	ctx := context.Background()
	if _, err := job.restic(ctx, nil, nil, "init"); err != nil {
		t.Fatal(err)
	}
	stream := blocksOf(t, bytes.Repeat([]byte("x"), 3<<20))
	if _, err := job.saveArchive(ctx, &blockReader{from: bytes.NewReader(stream[:len(stream)-4])}); !errors.Is(err, errBrokenOff) {
		t.Error(err)
	}
	if list, err := job.snapshots(ctx); err != nil || len(list) != 0 {
		t.Error(list, err)
	}
	result, err := job.saveArchive(ctx, &blockReader{from: bytes.NewReader(stream)})
	if err != nil || result.Bytes != 3<<20 {
		t.Error(result, err)
	}
	if list, err := job.snapshots(ctx); err != nil || len(list) != 1 {
		t.Error(list, err)
	}
}
