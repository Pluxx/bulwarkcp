package jobs

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/netguard"
)

// fakeFiles stands in for the files of a site. parts are unfinished.
type fakeFiles struct{ done, parts map[string]string }

func newFakeFiles(agent *opsAgent, folder string) *fakeFiles {
	f := &fakeFiles{done: map[string]string{}, parts: map[string]string{}}
	agent.on("file.read", func(in map[string]any) (any, error) {
		name := in["path"].(string)
		if data, ok := f.done[name]; ok {
			return ops.FileReadOut{Path: name, Size: int64(len(data))}, nil
		}
		return nil, proto.Errorf("not_found", "no such file")
	})
	agent.on("file.write", func(in map[string]any) (any, error) {
		name := in["path"].(string)
		dir, base, _ := strings.Cut(name, "/")
		if dir != folder {
			return nil, proto.Errorf("not_found", "no such folder")
		}
		part := folder + "/" + ops.UploadName(base)
		text, _ := in["data"].(string)
		data, _ := base64.StdEncoding.DecodeString(text)
		if int(in["offset"].(float64)) != len(f.parts[part]) {
			return nil, proto.Errorf("conflict", "a part is missing")
		}
		f.parts[part] += string(data)
		if in["final"] == true {
			f.done[name] = f.parts[part]
			delete(f.parts, part)
		}
		return map[string]any{}, nil
	})
	agent.on("file.delete", func(in map[string]any) (any, error) {
		delete(f.parts, in["path"].(string))
		return map[string]any{}, nil
	})
	return f
}

func fetchFrom(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	s := httptest.NewServer(handler)
	client, free := fetchClient, freeForFetch
	t.Cleanup(func() {
		fetchClient, freeForFetch = client, free
		s.Close()
	})
	fetchClient = func() *http.Client {
		c := netguard.Client(netguard.Dialer{}, fetchRedirects)
		c.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
		}
		return c
	}
	freeForFetch = func() (int64, error) { return 2 << 20, nil }
}

func TestFetchFile(t *testing.T) {
	large := strings.Repeat("0123456789abcdef", 80_000) // more than two chunks
	referer := ""
	fetchFrom(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/large.bin":
			_, _ = w.Write([]byte(large))
		case "/empty.txt":
		case "/named":
			w.Header().Set("Content-Disposition", `attachment; filename="../../.x/report.pdf"`)
			_, _ = w.Write([]byte("pdf"))
		case "/code":
			w.Header().Set("Content-Disposition", `attachment; filename="shell.PHP"`)
		case "/away.txt":
			http.Redirect(w, req, "http://other.example/end.txt", http.StatusFound)
		case "/end.txt":
			referer = req.Referer()
			_, _ = w.Write([]byte("end"))
		case "/inside.txt":
			http.Redirect(w, req, "http://10.0.0.1/x", http.StatusFound)
		case "/login.txt":
			http.Redirect(w, req, "http://a:b@other.example/end.txt", http.StatusFound)
		case "/loop.txt":
			http.Redirect(w, req, "/loop.txt", http.StatusFound)
		case "/huge.bin":
			w.Header().Set("Content-Length", "3000000")
		case "/endless.bin":
			for range 200 {
				_, _ = w.Write(make([]byte, 64<<10))
			}
		case "/cut.bin":
			w.Header().Set("Content-Length", "900000")
			_, _ = w.Write(make([]byte, 600_000))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	r.Job.ID = enqueued(t, r, Spec{Kind: FetchKind, Args: FetchArgs{}})
	files := newFakeFiles(agent, "up")
	files.done["up/old.txt"], files.done["up/named"] = "old", "old"
	for _, c := range []struct {
		path, folder, name string
		overwrite          bool
		file, content      string
		fails              string
	}{
		{path: "/large.bin?token=s3cret", folder: "up", file: "up/large.bin", content: large},
		{path: "/empty.txt", folder: "up", file: "up/empty.txt"},
		{path: "/named", folder: "up", file: "up/report.pdf", content: "pdf"},
		{path: "/named", folder: "up", overwrite: true, file: "up/named", content: "pdf"}, // the server doesn't choose what is replaced
		{path: "/away.txt?token=s3cret", folder: "up", name: "new.php", file: "up/new.php", content: "end"},
		{path: "/end.txt", folder: "up", name: "old.txt", fails: "exists already"},
		{path: "/end.txt", folder: "up", name: "old.txt", overwrite: true, file: "up/old.txt", content: "end"},
		{path: "/end.txt", folder: "nowhere", fails: "doesn't exist"},
		{path: "/code", folder: "up", fails: "shell.PHP"},
		{path: "/get.php?token=s3cret", folder: "up", fails: "404"},
		{path: "/inside.txt?token=s3cret", folder: "up", fails: "private network"},
		{path: "/login.txt", folder: "up", fails: "connection failed"},
		{path: "/loop.txt", folder: "up", fails: "connection failed"},
		{path: "/huge.bin", folder: "up", fails: "larger than"},
		{path: "/endless.bin", folder: "up", fails: "larger than"},
		{path: "/cut.bin", folder: "up", fails: "before the file was complete"},
	} {
		before := len(files.done)
		err := fetchFile(t.Context(), r, FetchArgs{SiteID: site.ID, URL: "http://files.example" + c.path, Folder: c.folder, Name: c.name, Overwrite: c.overwrite})
		switch {
		case c.fails != "":
			if err == nil || !strings.Contains(err.Error(), c.fails) || strings.Contains(err.Error(), "s3cret") || len(files.done) != before {
				t.Errorf("%s: %v, %d files", c.path, err, len(files.done)-before)
			}
		case err != nil || files.done[c.file] != c.content:
			t.Errorf("%s: %v, %d bytes in %s", c.path, err, len(files.done[c.file]), c.file)
		}
		if len(files.parts) != 0 {
			t.Fatalf("%s left %d parts", c.path, len(files.parts))
		}
	}
	if referer != "" {
		t.Errorf("the next server learned the address: %s", referer)
	}
	r.flush()
	log, err := r.Store.JobLog(t.Context(), r.Job.ID)
	if text := fmt.Sprint(log); err != nil || strings.Contains(text, "s3cret") || !strings.Contains(text, "from other.example") {
		t.Errorf("log: %s %v", text, err)
	}
}

func TestFetchStops(t *testing.T) {
	limit, idle := fetchLimit, fetchIdle
	t.Cleanup(func() { fetchLimit, fetchIdle = limit, idle })
	sent := make(chan struct{}, 1)
	fetchFrom(t, func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write(make([]byte, 600_000))
		w.(http.Flusher).Flush()
		sent <- struct{}{}
		<-req.Context().Done()
	})
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	files := newFakeFiles(agent, "up")
	run := func(ctx context.Context) error {
		return fetchFile(ctx, r, FetchArgs{SiteID: site.ID, URL: "http://files.example/a.bin", Folder: "up"})
	}
	fetchIdle = 50 * time.Millisecond
	if err := run(t.Context()); !errors.Is(err, errFetchIdle) || len(files.parts) != 0 {
		t.Errorf("silent server: %v, %d parts", err, len(files.parts))
	}
	<-sent
	fetchIdle, fetchLimit = time.Minute, 200*time.Millisecond
	if err := run(t.Context()); !errors.Is(err, errFetchLimit) || len(files.parts) != 0 {
		t.Errorf("time limit: %v, %d parts", err, len(files.parts))
	}
	<-sent
	fetchLimit = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-sent; cancel() }()
	// Whichever call it hits: the runner goes by the context, not by the error.
	if err := run(ctx); err == nil || len(files.parts) != 0 || len(files.done) != 0 {
		t.Errorf("canceled: %v, %d parts", err, len(files.parts))
	}
}

// A byte now and then would hold a place for other jobs until the hour is over.
func TestFetchRefusesATrickle(t *testing.T) {
	idle := fetchIdle
	t.Cleanup(func() { fetchIdle = idle })
	fetchIdle = 100 * time.Millisecond
	fetchFrom(t, func(w http.ResponseWriter, req *http.Request) {
		for tick := time.NewTicker(10 * time.Millisecond); ; {
			select {
			case <-req.Context().Done():
				tick.Stop()
				return
			case <-tick.C:
				_, _ = w.Write([]byte("x"))
				w.(http.Flusher).Flush()
			}
		}
	})
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	files := newFakeFiles(agent, "up")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := fetchFile(ctx, r, FetchArgs{SiteID: site.ID, URL: "http://files.example/a.bin", Folder: "up"}); !errors.Is(err, errFetchIdle) || len(files.parts) != 0 {
		t.Errorf("%v, %d parts", err, len(files.parts))
	}
}

// Another site can have the name by the time the file arrives.
func TestFetchStaysWithItsSite(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	files := newFakeFiles(agent, "up")
	fetchFrom(t, func(w http.ResponseWriter, _ *http.Request) {
		if _, err := r.Store.DB.Exec("UPDATE sites SET name = 'other' WHERE id = ?", site.ID); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte("<?php"))
	})
	if err := fetchFile(t.Context(), r, FetchArgs{SiteID: site.ID, URL: "http://files.example/a.bin", Folder: "up"}); !errors.Is(err, errFetchSite) || len(files.done) != 0 {
		t.Errorf("%v, %d files", err, len(files.done))
	}
}

func TestInterruptedFetchLeavesNothing(t *testing.T) {
	r, agent := newRun(t)
	site := newSite(t, r, "shop")
	enqueued(t, r, Spec{Kind: FetchKind, SiteID: &site.ID, Args: FetchArgs{SiteID: site.ID, Folder: "up", Part: "up/.bcp-upload-1"}})
	if _, err := r.Store.ClaimJob(t.Context(), time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if err := pickUpInterrupted(t.Context(), r.Deps); err != nil {
		t.Fatal(err)
	}
	if got := agent.inputs("file.delete", "path"); len(got) != 1 || got[0] != "up/.bcp-upload-1" {
		t.Errorf("deleted %v", got)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"a.zip": "a.zip", "/x/y/": "", "..": "", "../../etc/passwd": "passwd", `C:\Temp\a b.txt`: "a b.txt", ".htaccess": "htaccess", "-rf": "rf", "a\x00b\nc": "abc",
		"txt.\u202egpj": "txt.gpj", "a\"b$c`d;e": "a_b_c_d_e", "Übersicht.pdf": "Übersicht.pdf", "shell.php. .": "shell.php", "\xff\xfe": "",
		strings.Repeat("ü", 300) + ".tar": strings.Repeat("ü", 98) + ".tar",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
