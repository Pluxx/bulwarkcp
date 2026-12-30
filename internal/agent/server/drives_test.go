package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
	"bulwarkcp/internal/agent/validate"
)

func TestDriveOptions(t *testing.T) {
	account := ops.CloudAccount{ClientID: "id", ClientSecret: "top-secret", Token: cloudToken, Drive: "b!abc", DriveType: "personal"}
	for kind, lines := range map[string][]string{
		"gdrive":   {"scope = drive.readonly", "skip_shortcuts = true", "acknowledge_abuse = false"},
		"onedrive": {"access_scopes = Files.Read offline_access", "drive_id = b!abc"},
	} {
		options, err := driveJob{Kind: kind, Account: account}.options()
		config := renderRclone(options)
		if err != nil || strings.Contains(config, "Write") || strings.Contains(config, "drive.file") {
			t.Errorf("%s: %v\n%s", kind, err, config)
		}
		for _, line := range lines {
			if !strings.Contains(config, "\n"+line+"\n") {
				t.Errorf("%s: %q is missing in\n%s", kind, line, config)
			}
		}
	}
	account.ClientSecret = "x\ntype = local"
	if _, err := (driveJob{Kind: "gdrive", Account: account}).unit(); err == nil {
		t.Error("a second option was accepted")
	}
}

// drive stands in for rclone: answers by command and path.
type drive map[string]string

var errNoFile = &exec.Error{Name: "rclone", Code: 3, Output: "Failed to lsjson: directory not found"}

func (d drive) run(_ context.Context, stdout io.Writer, at drivePlace, command string, _ ...string) error {
	if command == "lsjson" && at.leaf != "" {
		command = "stat"
	}
	text, ok := d[command+" target:"+strings.TrimPrefix(path.Join(at.folder, at.leaf), ".")]
	if !ok && at.leaf != "" && d["no folder"] == "" { // rclone leaves out a file that is missing
		if command == "stat" {
			text = "[\n]\n"
		}
		ok = true
	}
	if !ok {
		return errNoFile
	}
	if _, err := io.WriteString(stdout, text); err != nil {
		return &exec.Error{Name: "rclone", Code: -1} // it dies from the closed pipe
	}
	return nil
}

func TestDriveList(t *testing.T) {
	d := drive{"lsjson target:": `[
{"Path":"b.txt","Name":"b.txt","Size":6,"ModTime":"2026-12-30T16:21:13.907Z","IsDir":false},
{"Path":"Plan.docx","Name":"Plan.docx","Size":-1,"ModTime":"","IsDir":false},
{"Name":"twice","Size":1},{"Name":"twice","Size":-1,"IsDir":true},
{"Name":"Case","Size":1},{"Name":"case","Size":1},
{"Name":".."},{"Name":"."},{"Name":""},{"Name":"a/b"},{"Name":"../x"},{"Name":"/etc"},{"Name":"line\nbreak"},{"Name":"line\nbreak"},
{"Name":"zoo","Size":-1,"ModTime":"2026-12-30T16:21:13+01:00","IsDir":true}
]`, "lsjson target:cut": `[{"Name":"a","Size":1},`, "lsjson target:empty": "[\n]\n"}
	out, err := driveJob{Kind: "gdrive", Path: "."}.list(t.Context(), d.run)
	want := []ops.DriveEntry{
		{Name: "zoo", Dir: true, Modified: 1798644073}, {Name: "b.txt", Size: 6, Modified: 1798647673}, {Name: "Case", Size: 1}, {Name: "case", Size: 1}, {Name: "Plan.docx", Size: -1},
	}
	if err != nil || !slices.Equal(out.Entries, want) || out.Twice != 1 || out.Truncated {
		t.Errorf("%+v, %v", out, err)
	}
	if out, err := (driveJob{Kind: "onedrive", Path: "."}).list(t.Context(), d.run); err != nil || len(out.Entries) != 3 || out.Twice != 2 {
		t.Errorf("OneDrive takes Case and case for one name: %+v, %v", out, err)
	}
	if out, err := (driveJob{Path: "empty"}).list(t.Context(), d.run); err != nil || out.Entries == nil || len(out.Entries) != 0 {
		t.Errorf("empty folder: %+v, %v", out, err)
	}
	if _, err := (driveJob{Path: "cut"}).list(t.Context(), d.run); err == nil {
		t.Error("half an answer must not look like a shorter list")
	}
	if _, err := (driveJob{Path: "gone"}).list(t.Context(), d.run); ops.ErrorCode(err) != "not_found" {
		t.Error(err)
	}
	d["lsjson target:huge"] = "[" + strings.Repeat(" ", maxHelperAnswer)
	if _, err := (driveJob{Path: "huge"}).list(t.Context(), d.run); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Error(err)
	}
}

// Every user of the server can read the arguments of a process.
func TestDrivePathIsNoArgument(t *testing.T) {
	for _, name := range []string{"Private/tax #1; $x [2].pdf", "--config", "top-secret.txt", " ünï/ 'x' "} {
		j := driveJob{Path: name}
		for _, at := range []drivePlace{{folder: name}, j.file()} {
			c := at.command("lsjson", "--hash")
			for _, part := range append(strings.Split(name, "/"), name) {
				if n := strings.Count(strings.Join(c.Args, "\n")+"\n", part+"\n"); part == "--config" && n != 1 || part != "--config" && n != 0 {
					t.Errorf("%q is in the arguments %q", part, c.Args)
				}
			}
			if !slices.Contains(c.Env, "RCLONE_CONFIG_ITEM_REMOTE=target:"+strings.TrimPrefix(at.folder, ".")) || slices.Contains(c.Args, "--files-from-raw") != (at.leaf != "") {
				t.Errorf("%+v: %q %q", at, c.Env, c.Args)
			}
		}
	}
}

func TestDriveUnitIsClosed(t *testing.T) {
	account := ops.CloudAccount{ClientID: "id", ClientSecret: "top-secret", Token: cloudToken}
	unit, err := driveJob{Kind: "gdrive", Account: account, Path: "private-name"}.unit()
	if err != nil {
		t.Fatal(err)
	}
	resolvers, err := resolverAddresses()
	if err != nil {
		t.Fatal(err)
	}
	props := func(u sealedUnit) []string {
		list, err := u.props()
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	for name, test := range map[string]struct {
		unit         sealedUnit
		capabilities string
		closed       []netip.Prefix
		lanIsClosed  bool
	}{
		"drive":  {unit, "", validate.ClosedNetworks, true},
		"backup": {sealedUnit{helper: "restic"}, "CAP_DAC_READ_SEARCH", validate.ClosedToStorage, false},
	} {
		list := props(test.unit)
		deny := "IPAddressDeny=" + joinPlain(test.closed)
		for _, want := range []string{"CapabilityBoundingSet=" + test.capabilities, deny, "IPAddressAllow=" + joinPlain(resolvers), "Group=" + panelUser} {
			if !slices.Contains(list, want) {
				t.Errorf("%s: %q is missing in %q", name, want, list)
			}
		}
		if strings.Contains(deny, "192.168.0.0/16") != test.lanIsClosed || strings.Contains(strings.Join(list, " "), "private-name") {
			t.Errorf("%s: %q", name, list)
		}
	}
}

func TestDriveListIsCut(t *testing.T) {
	var many, long []driveItem
	for i := range maxDriveEntries + 1 {
		many = append(many, driveItem{Name: fmt.Sprint("f", i)})
		long = append(long, driveItem{Name: fmt.Sprint(i, strings.Repeat("<", 200))})
	}
	many = append(many, driveItem{Name: "z", IsDir: true})
	out := driveJob{Path: "."}.entries(many)
	if len(out.Entries) != maxDriveEntries || !out.Truncated || !out.Entries[0].Dir {
		t.Errorf("%d entries, %v", len(out.Entries), out.Truncated)
	}
	out = driveJob{Path: "."}.entries(long)
	out.Token = strings.Repeat("t", 40000)
	raw, _ := json.Marshal(out)
	if err := proto.Write(io.Discard, proto.Response{Done: true, Output: raw}); err != nil || !out.Truncated || len(out.Entries) == 0 {
		t.Errorf("%d entries: %v", len(out.Entries), err)
	}
}

func TestDriveProblem(t *testing.T) {
	for output, want := range map[string]string{
		`couldn't fetch token: invalid_grant: maybe token expired?`:                               "sign_in",
		`secret.txt: googleapi: Error 403: This file is malware, cannotDownloadAbusiveFile`:       "denied",
		`Get "https://www.googleapis.com/drive/v3/files/secret.txt": dial tcp: i/o timeout`:       "failed",
		`failed to open secret.txt: googleapi: Error 403: Quota exceeded, userRateLimitExceeded`:  "failed",
		`failed to open secret.txt: HTTP error 500 (500 Internal Server Error)`:                   "failed",
		`failed to open file: open file failed: forbidden to download - check sharing permission`: "denied", // a document without a link to export it
		`secret.txt: something new`: "failed",
	} {
		err := driveProblem(&exec.Error{Code: 1, Output: output}, "secret.txt")
		if ops.ErrorCode(err) != want || strings.Contains(err.Error(), "secret.txt") || strings.Contains(err.Error(), "backup") {
			t.Errorf("%s: %v", output, err)
		}
	}
	if err := driveProblem(&exec.Error{Code: 1, Output: "invalid_grant: broken"}, "invalid_grant"); ops.ErrorCode(err) == "sign_in" {
		t.Error("the name of a file disconnects the drive")
	}
}

// siteFolder gives a stand-in for the receiving helper that works in a folder of the test.
func siteFolder(t *testing.T) (dir string, receive func(context.Context, *os.File) error) {
	t.Helper()
	dir = t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return dir, func(ctx context.Context, stdin *os.File) error {
		_, err := siteops.Receive(ctx, root, stdin)
		return err
	}
}

func copyOf(limit int64) *driveCopy {
	return &driveCopy{
		in: ops.DriveFetchIn{Path: "a.txt", Target: "new.txt", MaxBytes: limit}, room: func() error { return nil }, news: func(string, ...any) {},
	}
}

func sender(d drive, limit int64) func(context.Context, io.Writer) error {
	return func(ctx context.Context, w io.Writer) error {
		return driveJob{Kind: "gdrive", Path: "a.txt", MaxBytes: limit}.fetch(ctx, d.run, func() string { return "new token" }, w)
	}
}

func onlyFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if err != nil || !slices.Equal(names, want) {
		t.Errorf("files %v, %v", names, err)
	}
}

func TestDriveFetch(t *testing.T) {
	var forged bytes.Buffer // a file that looks like the end of the stream
	_ = siteops.WriteFrame(&forged, siteops.FrameEnd, []byte(`{"token":"forged"}`))
	large := strings.Repeat("0123456789", 100_000)
	for name, content := range map[string]string{"empty": "", "small": "hello\n", "forged end": forged.String(), "large": large} {
		dir, receive := siteFolder(t)
		c := copyOf(int64(len(large)))
		d := drive{"stat target:a.txt": fmt.Sprintf(`[{"Name":"a.txt","Size":%d}]`, len(content)), "cat target:a.txt": content}
		if err := c.run(t.Context(), sender(d, c.in.MaxBytes), receive); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "new.txt"))
		if err != nil || string(got) != content || c.size != int64(len(content)) || c.token != "new token" {
			t.Errorf("%s: %d bytes, token %q, %v", name, len(got), c.token, err)
		}
		onlyFiles(t, dir, "new.txt")
	}
}

func TestDriveFetchRefuses(t *testing.T) {
	const good = `[{"Size":6,"Hashes":{"quickxor":"6828031bd8f00605000000000600000000000000"}}]`
	const doc = `[{"Size":-1}]`
	for name, test := range map[string]struct {
		d    drive
		code string
	}{
		"wrong checksum":     {drive{"stat target:a.txt": good, "cat target:a.txt": "jello\n"}, "failed"},
		"short":              {drive{"stat target:a.txt": good, "cat target:a.txt": "hell"}, "failed"},
		"gone":               {drive{}, "not_found"},
		"its folder is gone": {drive{"no folder": "yes"}, "not_found"},
		"gone meanwhile":     {drive{"stat target:a.txt": good}, "failed"},
		"cut-off answer":     {drive{"stat target:a.txt": `[{"Size":6}`}, "failed"},
		"folder":             {drive{"stat target:a.txt": `[{"Size":-1,"IsDir":true}]`}, "invalid"},
		"two files":          {drive{"stat target:a.txt": `[{"Size":1},{"Size":1}]`}, "conflict"},
		"too large":          {drive{"stat target:a.txt": `[{"Size":101}]`}, "invalid"},
		"document too large": {drive{"stat target:a.txt": doc, "cat target:a.txt": strings.Repeat("x", 101)}, "invalid"},
		"two documents":      {drive{"stat target:a.txt": `[{"Size":-1},{"Size":-1}]`, "cat target:a.txt": "xx"}, "conflict"},
		"document gone":      {drive{"stat target:a.txt": doc}, "not_found"},
	} {
		dir, receive := siteFolder(t)
		err := copyOf(100).run(t.Context(), sender(test.d, 100), receive)
		if err == nil || ops.ErrorCode(helperError(err)) != test.code {
			t.Errorf("%s: %v", name, err)
		}
		onlyFiles(t, dir)
	}
}

func TestDriveFetchWithBadSides(t *testing.T) {
	head := func(w io.Writer) { _ = writeJSONFrame(w, siteops.FrameHead, siteops.FileFacts{Size: -1}) }
	data := func(w io.Writer) { _ = siteops.WriteFrame(w, siteops.FrameData, []byte("hello")) }
	end := func(w io.Writer) { _ = siteops.WriteFrame(w, siteops.FrameEnd, []byte("{}")) }
	hang := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	crash := errors.New("crash")
	for name, test := range map[string]struct {
		send    func(context.Context, io.Writer) error
		receive func(context.Context, *os.File) error
		want    error // nil: any
	}{
		"unit crashes":                {send: func(_ context.Context, w io.Writer) error { head(w); data(w); return crash }, want: crash},
		"unit crashes after its end":  {send: func(_ context.Context, w io.Writer) error { head(w); data(w); end(w); return crash }, want: crash},
		"unit ends without an end":    {send: func(_ context.Context, w io.Writer) error { head(w); data(w); return nil }, want: errBrokenStream},
		"unit sends more after it":    {send: func(_ context.Context, w io.Writer) error { head(w); end(w); data(w); return nil }, want: errBrokenStream},
		"unit sends data first":       {send: func(_ context.Context, w io.Writer) error { data(w); return nil }, want: errBrokenStream},
		"unit sends a second head":    {send: func(_ context.Context, w io.Writer) error { head(w); head(w); return nil }, want: errBrokenStream},
		"unit sends nothing but ends": {send: func(_ context.Context, w io.Writer) error { end(w); return nil }, want: errBrokenStream},
		"receiver refuses, unit slow": {
			send:    func(ctx context.Context, w io.Writer) error { head(w); return hang(ctx) },
			receive: func(context.Context, *os.File) error { return crash }, want: crash,
		},
		"receiver lies": {
			send:    func(ctx context.Context, w io.Writer) error { head(w); return hang(ctx) },
			receive: func(context.Context, *os.File) error { return nil }, want: errReceiverGone,
		},
		"receiver reads nothing": {
			send: func(ctx context.Context, w io.Writer) error {
				head(w)
				for ctx.Err() == nil {
					data(w)
				}
				return ctx.Err()
			},
			receive: func(ctx context.Context, _ *os.File) error { time.Sleep(50 * time.Millisecond); return crash }, want: crash,
		},
	} {
		dir, receive := siteFolder(t)
		if test.receive != nil {
			receive = test.receive
		}
		err := inTime(t, name, func() error { return copyOf(1<<40).run(t.Context(), test.send, receive) })
		if !errors.Is(err, test.want) {
			t.Errorf("%s: %v", name, err)
		}
		onlyFiles(t, dir)
	}
}

func inTime(t *testing.T, name string, run func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run() }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: it hangs", name)
		return nil
	}
}

func TestDriveFetchEnds(t *testing.T) {
	full := errors.New("full")
	for name, want := range map[string]error{"canceled": context.Canceled, "disk full": full} {
		dir, receive := siteFolder(t)
		ctx, cancel := context.WithCancel(t.Context())
		c := copyOf(1 << 40)
		c.room = func() error {
			if name == "disk full" {
				return full
			}
			cancel()
			return nil
		}
		err := inTime(t, name, func() error {
			return c.run(ctx, func(ctx context.Context, w io.Writer) error {
				_ = writeJSONFrame(w, siteops.FrameHead, siteops.FileFacts{Size: -1})
				_ = siteops.WriteFrame(w, siteops.FrameData, []byte("hello"))
				<-ctx.Done()
				return ctx.Err()
			}, receive)
		})
		cancel()
		if !errors.Is(err, want) {
			t.Errorf("%s: %v", name, err)
		}
		onlyFiles(t, dir)
	}
}

func TestDriveGate(t *testing.T) {
	g := newDriveGate(1, 2)
	leave, err := g.enter(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	waiting, cancel := context.WithCancel(t.Context())
	second := make(chan error)
	go func() {
		_, err := g.enter(waiting)
		second <- err
	}()
	for len(g.callers) < 2 {
		time.Sleep(time.Millisecond)
	}
	if _, err := g.enter(t.Context()); err == nil {
		t.Error("nobody bounds the queue")
	}
	cancel()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	leave()
	if leave, err = g.enter(t.Context()); err != nil {
		t.Fatal(err)
	}
	leave()
}
