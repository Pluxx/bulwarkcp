package server

import (
	"errors"
	"net/http"
	"os"
	"slices"
	"testing"

	"bulwarkcp/internal/agent/exec"
)

func TestCleanImagesKeepsWhatTheProjectNeeds(t *testing.T) {
	var removed []string
	remove := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("force") {
			t.Error("removes by force")
		}
		removed = append(removed, r.URL.Path)
	}
	sizes := []string{`{"LayersSize":100}`, `{"LayersSize":40}`}
	dockerWith(t, map[string]http.HandlerFunc{
		"GET /system/df": func(w http.ResponseWriter, r *http.Request) {
			says(sizes[0])(w, r)
			sizes = sizes[1:]
		},
		"GET /images/json": says(`[
			{"Id":"used","RepoTags":["web:1"]},
			{"Id":"named","RepoDigests":["db@sha256:aa"]},
			{"Id":"release","RepoTags":["bulwarkcp/shop:r3"]},
			{"Id":"update","RepoTags":[]},
			{"Id":"old","RepoTags":["web:0"],"RepoDigests":["web@sha256:bb"]},
			{"Id":"dangling","RepoTags":["<none>:<none>"]}]`),
		"GET /containers/json":          says(`[{"Id":"1","ImageID":"used","State":"exited"}]`),
		"GET /images/db@sha256:aa/json": says(`{"Id":"named"}`),
		"GET /images/dangling/json":     says(`{"Id":"dangling"}`),
		"GET /images/shop-worker/json":  fault(404),
		"GET /images/worker/json":       fault(404),
		"DELETE /images/web:0":          remove, "DELETE /images/web@sha256:bb": remove, "DELETE /images/dangling": remove,
		"POST /build/prune": says(`{"SpaceReclaimed":5}`),
	})
	out, err := cleanImages(t.Context(), "shop", []projectImage{{Service: "db", Image: "db@sha256:aa"}, {Service: "worker", Image: "worker", Built: true}}, []string{"update"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(removed)
	if want := []string{"/images/dangling", "/images/web:0", "/images/web@sha256:bb"}; !slices.Equal(removed, want) || out.Freed != 65 {
		t.Errorf("%v %d", removed, out.Freed)
	}
}

func TestDiskOfStackAddsUp(t *testing.T) {
	if _, err := os.Stat(exec.Du.String()); err != nil {
		t.Skip("no du")
	}
	home := t.TempDir()
	write := func(path string, size int) {
		t.Helper()
		if err := os.MkdirAll(home+"/"+path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(home+"/"+path+"/file", make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(stackVolumes+"/data/_data", 1<<20)
	write(stackDocker+"/overlay2", 2<<20)
	write("files", 1<<19)
	out, err := diskOfStack(t.Context(), home)
	if err != nil {
		t.Fatal(err)
	}
	near := func(got, want int64) bool { return got >= want && got < want+(1<<18) }
	if !near(out.Volumes, 1<<20) || !near(out.Images, 2<<20) || !near(out.Project, 1<<19) {
		t.Errorf("%+v", out)
	}
}

func TestDiskOfStackFollowsNoLink(t *testing.T) {
	if _, err := os.Stat(exec.Du.String()); err != nil {
		t.Skip("no du")
	}
	home, other := t.TempDir(), t.TempDir()
	err := errors.Join(
		os.MkdirAll(other+"/share/docker/volumes", 0o700), os.WriteFile(other+"/share/docker/volumes/big", make([]byte, 4<<20), 0o600),
		os.Symlink(other, home+"/.local"),
		os.Mkdir(home+"/x\n9\t"+"y", 0o700), // a name that looks like a line of du
	)
	if err != nil {
		t.Fatal(err)
	}
	out, err := diskOfStack(t.Context(), home)
	if err != nil || out.Volumes != 0 || out.Images != 0 || out.Project > 1<<20 {
		t.Errorf("%+v %v", out, err)
	}
}
