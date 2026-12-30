package jobs

import (
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/store/db"
)

// fakeReleases is an agent that keeps the releases of one site.
type fakeReleases struct {
	mu       sync.Mutex
	releases []string // newest first
	current  string
	deploys  []ops.SiteDeployIn
	stuck    bool // no way back
	deleted  []string
}

func (f *fakeReleases) answer(req proto.Request) (any, *proto.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch req.Op {
	case "site.releases":
		return ops.SiteReleasesOut{Releases: slices.Clone(f.releases), Current: f.current}, nil
	case "site.deploy":
		var in ops.SiteDeployIn
		_ = json.Unmarshal(req.Input, &in)
		f.deploys = append(f.deploys, in)
		f.releases = append([]string{in.Release}, f.releases...)
		f.releases = f.releases[:min(len(f.releases), in.Keep)]
		f.current = in.Release
		return ops.SiteDeployOut{Commit: "new"}, nil
	case "site.rollback":
		var in ops.SiteRollbackIn
		_ = json.Unmarshal(req.Input, &in)
		if f.stuck || !slices.Contains(f.releases, in.Release) {
			return nil, proto.Errorf("not_found", "no such release")
		}
		f.current = in.Release
	case "file.delete":
		var in ops.FileDeleteIn
		_ = json.Unmarshal(req.Input, &in)
		f.deleted = append(f.deleted, in.Path)
	}
	return struct{}{}, nil
}

func startReleases(t *testing.T, d *Deps, f *fakeReleases) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "a.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			var req proto.Request
			if proto.Read(conn, &req) == nil {
				out, failed := f.answer(req)
				raw, _ := json.Marshal(out)
				_ = proto.Write(conn, proto.Response{Done: true, Output: raw, Error: failed})
			}
			conn.Close()
		}
	}()
	d.Agent = &ops.Client{Socket: socket}
}

func TestDeployCheck(t *testing.T) {
	const old = "20260101000000"
	for name, c := range map[string]struct {
		path          string
		releases      []string
		current       string
		stuck         bool
		broken        func(current string) bool
		live          string // "" is the new one
		commit, error string
		alert         string
	}{
		"fine":              {path: "/shop", releases: []string{old}, current: old, commit: "new"},
		"no check":          {releases: []string{old}, current: old, broken: func(string) bool { return true }, commit: "new"},
		"goes back":         {path: "/shop", releases: []string{old}, current: old, broken: func(c string) bool { return c != old }, live: old, commit: "old", error: "is live again", alert: "keeps running the release from before"},
		"failed before":     {path: "/shop", releases: []string{old}, current: old, broken: func(string) bool { return true }, commit: "new", error: "it did before this deploy", alert: "did not go back"},
		"first deploy":      {path: "/shop", broken: func(string) bool { return true }, commit: "new", error: "no release from before", alert: "did not go back"},
		"no way back":       {path: "/shop", releases: []string{old}, current: old, stuck: true, broken: func(c string) bool { return c != old }, commit: "new", error: "is still live", alert: "did not go back"},
		"newer ones around": {path: "/shop", releases: []string{"20260103000000", "20260102000000", old}, current: old, broken: func(c string) bool { return c != old }, live: old, commit: "old", error: "is live again", alert: "keeps running"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDeps(t)
			site := staticSite(t, d, "shop")
			f := &fakeReleases{releases: c.releases, current: c.current, stuck: c.stuck}
			startReleases(t, d, f)
			answerPages(t, func(w http.ResponseWriter, _ *http.Request) {
				f.mu.Lock()
				defer f.mu.Unlock()
				if c.broken != nil && c.broken(f.current) {
					w.WriteHeader(http.StatusInternalServerError)
				}
			})
			pageCheckPause = time.Hour // no second try
			// "keep" is 1, and yet the release from before has to survive.
			if err := d.Store.SaveGitDeploy(t.Context(), db.SaveGitDeployParams{SiteID: site.ID, Repository: "https://github.com/a/b", Ref: "main", Build: "[]", Shared: "[]", Keep: 1, WebhookEnc: []byte{}}); err != nil {
				t.Fatal(err)
			}
			if err := d.Store.SetDeployOptions(t.Context(), db.SetDeployOptionsParams{CheckPath: c.path, SiteID: site.ID}); err != nil {
				t.Fatal(err)
			}
			if c.current != "" {
				if _, _, err := recordDeploy(t.Context(), &Run{Deps: d}, site.ID, "old"); err != nil {
					t.Fatal(err)
				}
			}
			r := &Run{Deps: d}
			err := handlers["site.deploy"](t.Context(), r, []byte(`{"site_id":1}`))
			if c.error == "" && err != nil || c.error != "" && (err == nil || !strings.Contains(err.Error(), c.error)) {
				t.Fatalf("error: %v", err)
			}
			if (r.Result != "") != (err == nil) {
				t.Errorf("result %q with %v", r.Result, err)
			}
			if want := c.live; want != "" && f.current != want || want == "" && f.current != f.deploys[0].Release {
				t.Errorf("live is %s", f.current)
			}
			if gone := slices.Contains(f.deleted, "releases/"+f.deploys[0].Release); gone != (c.live != "") {
				t.Errorf("deleted: %q", f.deleted)
			}
			if c.path == "" && f.deploys[0].Keep != 1 {
				t.Errorf("keep %d without a check", f.deploys[0].Keep)
			}
			if got, err := d.Store.GetGitDeploy(t.Context(), site.ID); err != nil || got.LastCommit != c.commit {
				t.Errorf("stored commit: %q %v", got.LastCommit, err)
			}
			a, err := d.Store.OpenAlert(t.Context(), DeployAlertKey(site.ID))
			if (err == nil) != (c.alert != "") || !strings.Contains(a.Detail, c.alert) {
				t.Errorf("alert: %q %v", a.Detail, err)
			}
		})
	}
}
