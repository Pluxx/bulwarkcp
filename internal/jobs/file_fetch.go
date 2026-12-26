package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/netguard"
	"bulwarkcp/internal/store/db"
)

const (
	FetchKind = "file.fetch"

	fetchAnswer    = 30 * time.Second // until the server connects and sends its headers
	fetchRedirects = 5
	fetchChunk     = 512 << 10 // the most file.write takes
	fetchLeast     = 64 << 10  // has to arrive within fetchIdle, so that a trickle doesn't hold a place for other jobs
	fetchReserve   = 1 << 30   // stays free on the disk, because databases stop when it is full
	fetchRoomStep  = 64 << 20  // others fill the disk meanwhile
	fetchNews      = 5 * time.Second
	maxFetchName   = 200
)

var (
	fetchLimit = time.Hour
	fetchIdle  = time.Minute

	errFetchLimit = errors.New("the file didn't arrive within an hour")
	errFetchIdle  = errors.New("the server stopped sending or is too slow")
	errFetchSite  = errors.New("the site was deleted meanwhile")
)

// FetchArgs may hold a token in the address, so only its host may show up anywhere.
type FetchArgs struct {
	SiteID    int64  `json:"site_id"`
	URL       string `json:"url"`
	Folder    string `json:"folder"`
	Name      string `json:"name,omitempty"`
	Overwrite bool   `json:"overwrite,omitempty"`
	// Part is the unfinished file, noted for a worker that starts after this one was killed.
	Part string `json:"part,omitempty"`
}

// FetchLock lets everybody load one file at a time: a slow server then holds up neither other work on the site nor other people.
func FetchLock(userID int64) string { return fmt.Sprintf("fetch:%d", userID) }

func fetchFile(ctx context.Context, r *Run, a FetchArgs) error {
	site, err := r.Store.GetSite(ctx, a.SiteID)
	if err != nil {
		return err
	}
	if site.State == "trashed" || site.TrashID != "" {
		return fmt.Errorf("the site %s is in the trash", site.Name)
	}
	loading, cancel := context.WithTimeoutCause(ctx, fetchLimit, errFetchLimit)
	defer cancel()
	loading, stop := context.WithCancelCause(loading)
	defer stop(nil)
	res, err := openURL(loading, r, fetchClient(), a.URL)
	if err != nil {
		return fetchProblem(loading, err)
	}
	defer res.Body.Close()
	name, err := fetchName(a, res.Header.Get("Content-Disposition"))
	if err != nil {
		return err
	}
	f := &fetched{Run: r, args: a, site: site.Name, expect: res.ContentLength}
	if f.target, err = f.place(ctx, path.Join(a.Folder, name)); err != nil {
		return err
	}
	if f.limit, err = fetchRoom(ctx, r, a.SiteID); err != nil {
		return err
	}
	if f.expect > f.limit {
		return f.tooLarge()
	}
	idle := time.AfterFunc(fetchIdle, func() { stop(errFetchIdle) })
	idle.Stop() // until the first read
	if err := f.receive(loading, &watched{Reader: res.Body, idle: idle}); err != nil {
		f.discard(ctx)
		return fetchProblem(loading, err)
	}
	r.Result = fmt.Sprintf("%s, %s", f.target, bytesText(f.size))
	return nil
}

// fetchClient is replaced in tests.
var fetchClient = func() *http.Client {
	client := netguard.Client(netguard.Dialer{Timeout: fetchAnswer}, fetchRedirects)
	client.Timeout = 0 // it would count for the whole file
	return client
}

func openURL(ctx context.Context, r *Run, client *http.Client, address string) (*http.Response, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, errors.New("the address isn't valid") // the original error contains it
	}
	if err := netguard.CheckURL(u); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("the address isn't valid")
	}
	req.Header.Set("User-Agent", "BulwarkCP")
	req.Header.Set("Accept-Encoding", "identity") // else a small answer could unpack to a huge one
	check := client.CheckRedirect
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		next.Header.Del("Referer") // the address may hold a token
		return check(next, via)
	}
	r.Printf("Loading from %s", u.Hostname())
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, statusError(res.StatusCode)
	}
	if from := res.Request.URL.Hostname(); from != u.Hostname() {
		r.Printf("The file comes from %s", from)
	}
	return res, nil
}

type statusError int

func (e statusError) Error() string {
	return fmt.Sprintf("the server answers with status %d (%s) and not with a file", int(e), http.StatusText(int(e)))
}

// fetchProblem never passes on an error of the HTTP client as it is, because that contains the address.
func fetchProblem(ctx context.Context, err error) error {
	var request *url.Error
	var broken readError
	var status statusError
	cause := context.Cause(ctx)
	switch {
	case errors.Is(cause, errFetchLimit), errors.Is(cause, errFetchIdle):
		return cause
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &status):
		return status
	case errors.As(err, &request), errors.As(err, &broken) && !errors.Is(err, io.ErrUnexpectedEOF):
		return errors.New(netguard.Explain(err))
	case errors.As(err, &broken):
		return errors.New("the connection ended before the file was complete")
	}
	return err
}

// readError tells a problem with the other server from one with writing the file.
type readError struct{ error }

func (e readError) Unwrap() error { return e.error }

// watched ends the connection when too little arrives for a while.
type watched struct {
	io.Reader
	idle *time.Timer
	got  int // since the timer was set
}

func (w *watched) Read(p []byte) (int, error) {
	if w.got == 0 {
		w.idle.Reset(fetchIdle)
	}
	n, err := w.Reader.Read(p)
	if w.got += n; w.got >= fetchLeast || err != nil {
		w.pause()
	}
	if err != nil && !errors.Is(err, io.EOF) {
		err = readError{err}
	}
	return n, err
}

// pause is for the time in which the panel writes.
func (w *watched) pause() {
	w.idle.Stop()
	w.got = 0
}

// runnable files turn into code of the site, so nobody but the person who asked may choose such a name.
var runnable = regexp.MustCompile(`(?i)\.(?:php[0-9]*|phtml|phar|phps)$`)

// fetchName takes the name that was typed, else what the server suggests, else the end of the address. A server may not choose which
// file is overwritten.
func fetchName(a FetchArgs, disposition string) (string, error) {
	if a.Name != "" {
		return a.Name, nil
	}
	suggested := ""
	if _, params, err := mime.ParseMediaType(disposition); err == nil && !a.Overwrite {
		suggested = cleanName(params["filename"])
	}
	name := cmp.Or(suggested, addressName(a.URL), "download")
	if runnable.MatchString(name) {
		return "", fmt.Errorf("the file would be called %s, which the site could run. Enter this name if you want that", name)
	}
	return name, nil
}

func addressName(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return cleanName(u.Path)
}

// cleanName makes a plain, visible file name out of anything, or "".
func cleanName(s string) string {
	s = strings.ToValidUTF8(s[strings.LastIndexAny(s, `/\`)+1:], "")
	s = strings.Map(func(c rune) rune {
		switch {
		case unicode.IsLetter(c), unicode.IsDigit(c), unicode.Is(unicode.Mn, c), strings.ContainsRune(" ._-+()[]@,=", c):
			return c
		case unicode.IsControl(c), unicode.Is(unicode.Cf, c): // also what turns text around
			return -1
		}
		return '_'
	}, s)
	s = strings.TrimRight(strings.TrimLeft(s, " .-"), " .")
	if len(s) <= maxFetchName {
		return s
	}
	ending := path.Ext(s)
	if len(ending) > 20 {
		ending = ""
	}
	s = s[:maxFetchName-len(ending)]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + ending
}

// freeForFetch is replaced in tests.
var freeForFetch = func() (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs("/srv/sites", &st); err != nil {
		return 0, fmt.Errorf("measure the free space: %w", err)
	}
	return int64(st.Bavail)*st.Bsize - fetchReserve, nil
}

var errFetchDisk = errors.New("the disk of the server is nearly full")

// fetchRoom is what the disk and the customer who has the site have left.
func fetchRoom(ctx context.Context, r *Run, siteID int64) (int64, error) {
	room, err := freeForFetch()
	if err != nil {
		return 0, err
	}
	if room <= 0 {
		return 0, errFetchDisk
	}
	left, err := roomOfCustomer(ctx, r.Store.Queries, siteID)
	if err != nil {
		return 0, err
	}
	switch left {
	case 0: // no limit
		return room, nil
	case 1:
		return 0, errors.New("the storage of the customer who has this site is full")
	}
	return min(room, left), nil
}

// fetched is a file on its way into a site.
type fetched struct {
	*Run
	args   FetchArgs
	site   string
	target string
	expect int64 // -1 when the server doesn't say
	limit  int64
	size   int64
	told   time.Time
}

func (f *fetched) tooLarge() error {
	return fmt.Errorf("the file is larger than the %s that are left", bytesText(f.limit))
}

// place refuses a file that exists, or returns where it really is, so that its unfinished part can be found again.
func (f *fetched) place(ctx context.Context, target string) (string, error) {
	old, err := f.Agent.FileRead(ctx, ops.FileReadIn{Site: f.site, Path: target, Length: 1})
	switch {
	case ops.ErrorCode(err) == "not_found":
		return target, nil
	case err != nil:
		return "", err
	case !f.args.Overwrite:
		return "", fmt.Errorf("%s exists already. Choose another name, or allow to replace it", target)
	}
	return cmp.Or(old.Path, target), nil
}

func (f *fetched) receive(ctx context.Context, body *watched) error {
	if err := f.start(ctx); err != nil {
		return err
	}
	buf := make([]byte, fetchChunk)
	f.told = time.Now()
	for nextLook := int64(fetchRoomStep); ; {
		n, err := readChunk(body, buf)
		body.pause()
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if f.size+int64(n) > f.limit {
			return f.tooLarge()
		}
		if n > 0 {
			if err := f.write(ctx, buf[:n], false); err != nil {
				return err
			}
		}
		if err != nil {
			return f.write(ctx, nil, true)
		}
		if f.size >= nextLook {
			nextLook += fetchRoomStep
			if free, err := freeForFetch(); err != nil || free <= 0 {
				return cmp.Or(err, errFetchDisk)
			}
		}
		f.tell()
	}
}

// readChunk reads until the buffer is full or an error comes, which is io.EOF only at the real end.
func readChunk(from io.Reader, buf []byte) (n int, err error) {
	for n < len(buf) && err == nil {
		var more int
		more, err = from.Read(buf[n:])
		n += more
	}
	return n, err
}

func (f *fetched) start(ctx context.Context) error {
	f.args.Part = path.Join(path.Dir(f.target), ops.UploadName(path.Base(f.target)))
	sealed, err := f.Box.SealJSON(argsLabel, f.args)
	if err != nil {
		return err
	}
	if err := f.Store.SetRunningJobArgs(ctx, db.SetRunningJobArgsParams{ArgsEnc: sealed, ID: f.Job.ID}); err != nil {
		return err
	}
	err = f.write(ctx, nil, false)
	if ops.ErrorCode(err) == "not_found" {
		return fmt.Errorf("the folder %s doesn't exist", f.args.Folder)
	}
	return err
}

func (f *fetched) write(ctx context.Context, data []byte, final bool) error {
	// Within the hour somebody can delete the site, and another one can get its name.
	site, err := f.Store.GetSite(ctx, f.args.SiteID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (site.Name != f.site || site.State == "trashed" || site.TrashID != "") {
		return errFetchSite
	}
	if err != nil {
		return err
	}
	_, err = f.Agent.FileWrite(ctx, ops.FileWriteIn{Site: f.site, Path: f.target, Offset: f.size, Final: final, Exclusive: !f.args.Overwrite, Data: data})
	if err != nil {
		return err
	}
	f.size += int64(len(data))
	return nil
}

func (f *fetched) tell() {
	if time.Since(f.told) < fetchNews {
		return
	}
	f.told = time.Now()
	if f.expect > 0 {
		f.Printf("%s of %s", bytesText(f.size), bytesText(f.expect))
		return
	}
	f.Printf("%s", bytesText(f.size))
}

func (f *fetched) discard(ctx context.Context) {
	if err := dropFetched(ctx, f.Deps, f.site, f.args.Part); err != nil {
		f.Printf("The unfinished file %s could not be deleted: %v", f.args.Part, err)
	}
}

func dropFetched(ctx context.Context, d *Deps, site, part string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	_, err := d.Agent.FileDelete(ctx, ops.FileDeleteIn{Site: site, Path: part})
	if ops.ErrorCode(err) == "not_found" {
		return nil
	}
	return err
}

// dropInterruptedFetch deletes what a killed worker had loaded.
func dropInterruptedFetch(ctx context.Context, d *Deps, job db.Job) error {
	var a FetchArgs
	if err := d.Box.OpenJSON(argsLabel, job.ArgsEnc, &a); err != nil || a.Part == "" {
		return err
	}
	site, err := d.Store.GetSite(ctx, a.SiteID)
	if err != nil || site.State == "trashed" {
		return err
	}
	return dropFetched(ctx, d, site.Name, a.Part)
}

func init() { Handle(FetchKind, fetchFile) }
