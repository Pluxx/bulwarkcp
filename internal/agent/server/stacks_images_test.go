package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseProjectImages(t *testing.T) {
	images, err := parseProjectImages(`{"services":{
		"web":{"image":"registry.test:5000/a/web:2","build":null},
		"job":{"build":{"context":"."}},
		"db":{"image":"postgres@sha256:` + strings.Repeat("a", 64) + `"}}}`)
	if err != nil || len(images) != 3 {
		t.Fatal(images, err)
	}
	if db, job, web := images[0], images[1], images[2]; !db.pinned() || db.moves() || !job.Built || job.moves() || !web.moves() {
		t.Errorf("%+v", images)
	}
	for _, image := range []string{"", "../containers/x", "a/../../info", "a b", "-x", "a?b=c", "a#b", "a\nb"} {
		text, _ := json.Marshal(map[string]any{"services": map[string]any{"x": map[string]any{"image": image}}})
		if _, err := parseProjectImages(string(text)); err == nil {
			t.Errorf("accepted %q", image)
		}
	}
	if _, err := parseProjectImages(`{"services": hunter2`); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("shows the project: %v", err)
	}
}

func TestImageStates(t *testing.T) {
	look := func(image, newest string, digests ...string) imageLook {
		return imageLook{projectImage: projectImage{Service: "s", Image: image}, Newest: newest, Digests: digests}
	}
	built := look("mine", "")
	built.Built = true
	states := imageStates([]imageLook{
		look("a", "sha256:2", "a@sha256:1", "b@sha256:2"), look("b", "sha256:2", "b@sha256:1"), look("c", "", "c@sha256:1"),
		look("local", "sha256:9"), look("d@sha256:1", "", "d@sha256:1"), built, look("a", "sha256:2", "a@sha256:1"),
	})
	var got []string
	for _, s := range states {
		got = append(got, s.Image+" "+s.State)
	}
	want := []string{"a newer", "b newer", "c unknown", "local unknown", "d@sha256:1 pinned", "mine built"} // one of the two containers with "a" is behind
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestWhatToGoBackTo(t *testing.T) {
	looks := []imageLook{
		{projectImage: projectImage{Service: "web", Image: "web:1"}, Runs: true, Used: "old", Tagged: "pulled-by-hand"},
		{projectImage: projectImage{Service: "web2", Image: "web:1"}, Runs: true, Used: "old", Tagged: "pulled-by-hand"},
		{projectImage: projectImage{Service: "init", Image: "init:1"}, Tagged: "same"},
		{projectImage: projectImage{Service: "own", Image: "own", Built: true}, Runs: true, Used: "x", Tagged: "y"},
		{projectImage: projectImage{Service: "new", Image: "new:1"}},
	}
	old := usedTags(looks)
	if !slices.Equal(old, []imageTag{{"web:1", "old"}, {"init:1", "same"}}) {
		t.Errorf("old: %v", old)
	}
	ended := []imageLook{{projectImage: projectImage{Service: "job", Image: "web:1"}, Used: "ancient"}, looks[0]}
	if old := usedTags(ended); !slices.Equal(old, []imageTag{{"web:1", "old"}}) {
		t.Errorf("goes back to the image of a container that ended: %v", old)
	}
	if next := newTags(old, looks); !slices.Equal(next, []imageTag{{"web:1", "pulled-by-hand"}}) {
		t.Errorf("new: %v", next)
	}
	if running := runningServices(looks); !slices.Equal(running, []string{"web", "web2", "own"}) {
		t.Errorf("running: %v", running)
	}
}

func TestSplitImage(t *testing.T) {
	for image, want := range map[string]string{"nginx": "nginx latest", "a/b:2": "a/b 2", "host:5000/a": "host:5000/a latest", "host:5000/a:b": "host:5000/a b"} {
		if repository, tag := splitImage(image); repository+" "+tag != want {
			t.Errorf("%s: %s %s", image, repository, tag)
		}
	}
}

// dockerWith serves some addresses of the Docker API on a socket.
func dockerWith(t *testing.T, routes map[string]http.HandlerFunc) {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, h := range routes {
		mux.HandleFunc(pattern, h)
	}
	socket := filepath.Join(t.TempDir(), "d.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Close() })
	t.Setenv("DOCKER_HOST", "unix://"+socket)
}

func says(text string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, text) }
}

func fault(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { http.Error(w, `{"message":"no"}`, status) }
}

func TestLookAtProject(t *testing.T) {
	asked := 0
	dockerWith(t, map[string]http.HandlerFunc{
		"GET /containers/json": says(`[
			{"Id":"1","ImageID":"sha256:gone","State":"exited","Labels":{"com.docker.compose.service":"web"}},
			{"Id":"2","ImageID":"sha256:old","State":"running","Labels":{"com.docker.compose.service":"web"}}]`),
		"GET /images/team/web:1/json":    says(`{"Id":"sha256:new","RepoDigests":["team/web@sha256:2"]}`),
		"GET /images/sha256:old/json":    says(`{"Id":"sha256:old","RepoDigests":["team/web@sha256:1"]}`),
		"GET /images/private/json":       fault(404),
		"GET /distribution/private/json": fault(401),
		"GET /distribution/team/web:1/json": func(w http.ResponseWriter, _ *http.Request) {
			asked++
			fmt.Fprint(w, `{"Descriptor":{"digest":"sha256:2"}}`)
		},
	})
	call := imagesCall{Ask: true, Images: []projectImage{{Service: "web", Image: "team/web:1"}, {Service: "web2", Image: "team/web:1"}, {Service: "x", Image: "private"}}}
	looks, err := lookAtProject(t.Context(), call)
	if err != nil {
		t.Fatal(err)
	}
	if web := looks[0]; !web.Runs || web.Used != "sha256:old" || web.Tagged != "sha256:new" || web.state().State != "newer" {
		t.Errorf("%+v", web)
	}
	if private := looks[2]; private.Runs || private.state().State != "unknown" {
		t.Errorf("%+v", private)
	}
	if asked != 1 {
		t.Errorf("asked the registry %d times about one image", asked)
	}
}

func TestRemoveImagesKeepsWhatIsUsed(t *testing.T) {
	var removed []string
	remove := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Has("force") {
				t.Error("removes by force")
			}
			removed = append(removed, r.URL.Path)
			w.WriteHeader(status)
		}
	}
	dockerWith(t, map[string]http.HandlerFunc{
		"GET /images/named/json": says(`{"Id":"named","RepoTags":["mine:1"]}`), "GET /images/gone/json": fault(404),
		"GET /images/pinned/json": says(`{"Id":"pinned","RepoTags":["mine@sha256:1"]}`),
		"GET /images/used/json":   says(`{"Id":"used"}`), "DELETE /images/used": remove(409),
		"GET /images/old/json": says(`{"Id":"old"}`), "DELETE /images/old": remove(200),
	})
	if err := removeImages(t.Context(), []string{"named", "pinned", "gone", "used", "old"}); err != nil {
		t.Error(err)
	}
	if !slices.Equal(removed, []string{"/images/used", "/images/old"}) {
		t.Errorf("%v", removed)
	}
}

func TestTagImages(t *testing.T) {
	asked := ""
	dockerWith(t, map[string]http.HandlerFunc{"POST /images/sha256:old/tag": func(w http.ResponseWriter, r *http.Request) {
		asked = r.FormValue("repo") + " " + r.FormValue("tag")
		w.WriteHeader(http.StatusCreated)
	}})
	if err := tagImages(t.Context(), []imageTag{{"host:5000/a:b", "sha256:old"}}); err != nil || asked != "host:5000/a b" {
		t.Errorf("%q %v", asked, err)
	}
	if err := tagImages(t.Context(), []imageTag{{"a", "sha256:gone"}}); err == nil {
		t.Error("an image that is gone counts as brought back")
	}
}

func TestWaitForServices(t *testing.T) {
	for name, c := range map[string]struct {
		states []string // one after the other; the last one stays
		want   string
		ended  bool
	}{
		"runs":              {[]string{`{"State":{"Status":"running"}}`}, "", false},
		"becomes healthy":   {[]string{`{"State":{"Status":"running","Health":{"Status":"starting"}}}`, `{"State":{"Status":"running","Health":{"Status":"healthy"}}}`}, "", false},
		"healthy after bad": {[]string{`{"State":{"Status":"running","Health":{"Status":"unhealthy"}}}`, `{"State":{"Status":"running","Health":{"Status":"healthy"}}}`}, "", false},
		"exits":             {[]string{`{"State":{"Status":"running"}}`, `{"State":{"Status":"exited","ExitCode":3}}`}, "exit code 3", true},
		"crashes":           {[]string{`{"RestartCount":0,"State":{"Status":"restarting"}}`, `{"RestartCount":3,"State":{"Status":"running"}}`}, "over and over", true},
		"has a past":        {[]string{`{"RestartCount":9,"State":{"Status":"running"}}`}, "", false},
		"crashes with one":  {[]string{`{"RestartCount":9,"State":{"Status":"running"}}`, `{"RestartCount":12,"State":{"Status":"running"}}`}, "over and over", true},
		"never healthy":     {[]string{`{"State":{"Status":"running","Health":{"Status":"starting"}}}`}, "not healthy", false},
	} {
		step := 0
		dockerWith(t, map[string]http.HandlerFunc{
			"GET /containers/json": says(`[{"Id":"1","State":"running","Labels":{"com.docker.compose.service":"web"}},{"Id":"2","State":"exited","Labels":{"com.docker.compose.service":"init"}}]`),
			"GET /containers/1/json": func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, c.states[min(step, len(c.states)-1)])
				step++
			},
		})
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		err := waitForServices(ctx, "p", []string{"web"}, 20*time.Millisecond, 2*time.Millisecond)
		cancel()
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) || errors.Is(err, errEnded) != c.ended {
			t.Errorf("%s: %v", name, err)
		}
	}
	dockerWith(t, map[string]http.HandlerFunc{"GET /containers/json": says(`[]`)})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if err := waitForServices(ctx, "p", []string{"web"}, 0, time.Millisecond); !errors.Is(err, errEnded) {
		t.Errorf("a service without a container: %v", err)
	}
}

func TestNamesOfImagesAreRootsOwn(t *testing.T) {
	images := []projectImage{{Service: "db", Image: "db@sha256:1"}, {Service: "web", Image: "web:1"}}
	looks := []imageLook{{projectImage: projectImage{Service: "db", Image: "other:1"}}, {projectImage: projectImage{Service: "web", Image: "../x", Built: true}, Newest: "sha256:1\nforged"}}
	if err := takeNames(looks, images); err != nil || looks[0].projectImage != images[0] || looks[1].projectImage != images[1] {
		t.Errorf("%+v %v", looks, err)
	}
	if state := looks[1].state(); state.Newest != "" || state.State != "unknown" {
		t.Errorf("%+v", state)
	}
	if takeNames(looks[:1], images) == nil || takeNames([]imageLook{looks[1], looks[0]}, images) == nil {
		t.Error("took an answer about other services")
	}
}

func TestOpenUpdate(t *testing.T) {
	before := openUpdates
	openUpdates = t.TempDir()
	t.Cleanup(func() { openUpdates = before })
	if u, err := recallUpdate("web"); u != nil || err != nil {
		t.Errorf("%v %v", u, err)
	}
	want := openUpdate{Running: []string{"web"}, Old: []imageTag{{"web:1", "old"}}}
	data, err := json.Marshal(want) // remember itself needs root
	if err != nil {
		t.Fatal(err)
	}
	write(t, openUpdates+"/web", string(data), 0o600)
	if u, err := recallUpdate("web"); err != nil || u == nil || !slices.Equal(u.Old, want.Old) || !slices.Equal(u.Running, want.Running) {
		t.Errorf("%v %v", u, err)
	}
	if err := (pausedStack{stack: stack{name: "web"}}).forget(); err != nil { // as when somebody starts, stops or changes the stack
		t.Error(err)
	}
	if u, err := recallUpdate("web"); u != nil || err != nil {
		t.Errorf("still open: %v %v", u, err)
	}
	write(t, openUpdates+"/web", string(data), 0o600)
	failed := errors.New("the old images don't start either")
	if closeUpdate("web", &failed); !strings.Contains(failed.Error(), "either") || exists(openUpdates+"/web") {
		t.Errorf("an update that failed stays open, or hides why: %v", failed)
	}
	write(t, openUpdates+"/web", "{", 0o600)
	if _, err := recallUpdate("web"); err == nil || exists(openUpdates+"/web") {
		t.Errorf("a broken file stays: %v", err)
	}
}
