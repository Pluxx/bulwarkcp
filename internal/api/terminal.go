package api

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/auth"
	"bulwarkcp/internal/features"
)

const (
	maxTerminals        = 16
	maxTerminalsPerUser = 4
	terminalIdle        = 30 * time.Minute // without input or output
	terminalAttach      = 20 * time.Second // until the browser reads
	terminalWrite       = 5 * time.Second
)

// terminalPlace is what a terminal shows: the shell of a site, which lives as long as the terminal, or a console, which goes on.
type terminalPlace struct{ site, console int64 }

func (p terminalPlace) feature() string {
	if p.console != 0 {
		return codingFeature
	}
	return "terminal"
}

// allowed is asked again and again while the terminal is open.
func (p terminalPlace) allowed(who *auth.Principal) bool {
	if p.console != 0 {
		return who.Role().Has(auth.RoleAdmin)
	}
	return who.Role().Has(auth.RoleDeveloper) && who.CanSite(p.site)
}

// terminal is the panel's end of a pseudo-terminal; the shell of a site has the other one.
type terminal struct {
	id      string
	place   terminalPlace
	owner   *auth.Principal
	site    string // its name
	opened  time.Time
	device  *os.File
	number  int // of the other end
	output  *terminalOutput
	read    atomic.Bool // a browser took the output at least once
	keep    atomic.Bool // put aside: goes on without a browser, and only a new reader can use it again
	used    atomic.Int64
	done    chan struct{}
	writing sync.Mutex // one request at a time
}

func (t *terminal) touch() { t.used.Store(time.Now().Unix()) }

// terminals holds the open ones. There are few, and none survives a restart of the panel.
type terminals struct {
	mu   sync.Mutex
	open map[string]*terminal
}

func (l *terminals) add(t *terminal) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	own := 0
	for _, other := range l.open {
		if other.owner.User.ID == t.owner.User.ID {
			own++
		}
	}
	if own >= maxTerminalsPerUser || len(l.open) >= maxTerminals {
		return problem(http.StatusTooManyRequests, "too_many", "Too many terminals are open. Close one first.")
	}
	if l.open == nil {
		l.open = map[string]*terminal{}
	}
	l.open[t.id] = t
	return nil
}

// find returns a terminal only to the browser session that opened it.
func (l *terminals) find(ctx context.Context, place terminalPlace, id string) (*terminal, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t, session := l.open[id], who(ctx).Session
	if t == nil || session == nil || t.place != place || t.owner.Session.ID != session.ID || !equal(string(t.owner.Session.TokenHash), string(session.TokenHash)) {
		return nil, problem(http.StatusNotFound, "not_found", "This terminal is closed.")
	}
	return t, nil
}

func (l *terminals) remove(t *terminal) (found bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, found = l.open[t.id]
	delete(l.open, t.id)
	return found
}

func (s *Server) closeTerminal(t *terminal) {
	if !s.shells.remove(t) {
		return
	}
	close(t.done)
	t.output.close()
	go s.endShell(t.device, t.number, t.owner.Name())
}

// endShell ends the shell first, also one that ignores the hangup. Until then the device stays open, so that no other
// terminal of the server gets its number.
func (s *Server) endShell(device *os.File, number int, actor string) {
	defer device.Close()
	if _, err := s.Agent.SiteTerminalEnd(ops.WithActor(context.Background(), actor), ops.SiteTerminalEndIn{Terminal: number}); err != nil {
		s.Log.Error("end a terminal", "terminal", number, "error", err)
	}
}

// openDevice returns the panel's end of a new pseudo-terminal and the number of the other end in /dev/pts.
func openDevice() (*os.File, int, error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, err
	}
	number, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if err == nil {
		err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0)
	}
	if err != nil {
		return nil, 0, errors.Join(err, unix.Close(fd))
	}
	return os.NewFile(uintptr(fd), "terminal"), int(number), nil
}

func resize(device *os.File, size apigen.TerminalSize) error {
	if size.Cols < 2 || size.Cols > 500 || size.Rows < 2 || size.Rows > 300 {
		return badInput("size", "This size isn't possible.")
	}
	conn, err := device.SyscallConn()
	if err != nil {
		return err
	}
	var failed error
	err = conn.Control(func(fd uintptr) {
		failed = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(size.Cols), Row: uint16(size.Rows)}) //nolint:gosec // checked above
	})
	return errors.Join(err, failed)
}

func (s *Server) OpenTerminal(ctx context.Context, in apigen.OpenTerminalRequestObject) (apigen.OpenTerminalResponseObject, error) {
	site, err := s.site(ctx, in.SiteID, false)
	if err != nil {
		return nil, err
	}
	t, err := s.openTerminal(ctx, terminalPlace{site: site.ID}, *in.Body, func(ctx context.Context, number int) error {
		_, err := s.Agent.SiteTerminal(ctx, ops.SiteTerminalIn{Name: site.Name, Terminal: number})
		return err
	})
	if err != nil {
		return nil, err
	}
	t.site = site.Name
	return apigen.OpenTerminal200JSONResponse{ID: t.id}, nil
}

// openTerminal lets start put a program on the other end. The browser has to read it soon.
func (s *Server) openTerminal(ctx context.Context, place terminalPlace, size apigen.TerminalSize, start func(ctx context.Context, number int) error) (*terminal, error) {
	if who(ctx).Session == nil {
		return nil, errDenied
	}
	device, number, err := openDevice()
	if err != nil {
		return nil, err
	}
	t := &terminal{
		id: rand.Text(), place: place, opened: time.Now(), owner: who(ctx), device: device, number: number,
		output: newTerminalOutput(), done: make(chan struct{}),
	}
	if err := s.shells.add(t); err != nil {
		_ = device.Close()
		return nil, err
	}
	err = resize(device, size)
	if err == nil {
		err = start(agentCtx(context.WithoutCancel(ctx)), number)
	}
	if err != nil {
		s.closeTerminal(t)
		return nil, err
	}
	t.touch()
	go s.readTerminal(t)
	go s.watchTerminal(context.WithoutCancel(ctx), t)
	time.AfterFunc(terminalAttach, func() {
		if !t.read.Load() {
			s.closeTerminal(t)
		}
	})
	return t, nil
}

func (s *Server) WriteTerminal(ctx context.Context, in apigen.WriteTerminalRequestObject) (apigen.WriteTerminalResponseObject, error) {
	t, err := s.shells.find(ctx, terminalPlace{site: in.SiteID}, in.Terminal)
	if err != nil {
		return nil, err
	}
	if deref(in.Body.Keep) { // only StreamTerminal takes it back, with a confirmed identity
		t.keep.Store(true)
	}
	return apigen.WriteTerminal204Response{}, t.input(*in.Body)
}

// input takes what somebody typed, and the size of the window.
func (t *terminal) input(in apigen.TerminalInput) error {
	data := deref(in.Data)
	if t.keep.Load() && (data != "" || in.Size != nil) { // its ID is in a list, and taking it back needs a confirmed identity
		return problem(http.StatusConflict, "conflict", "This terminal was put aside. Open it again first.")
	}
	t.touch()
	if in.Size != nil {
		if err := resize(t.device, *in.Size); err != nil {
			return err
		}
	}
	if data == "" {
		return nil
	}
	if !t.writing.TryLock() { // waiting ones would use up the connections of the panel
		return problem(http.StatusConflict, "conflict", "The program in the terminal doesn't read its input at the moment.")
	}
	defer t.writing.Unlock()
	_ = t.device.SetWriteDeadline(time.Now().Add(terminalWrite))
	if _, err := io.WriteString(t.device, data); errors.Is(err, os.ErrDeadlineExceeded) {
		return problem(http.StatusConflict, "conflict", "The program in the terminal doesn't read its input at the moment.")
	} else if err != nil {
		return problem(http.StatusNotFound, "not_found", "This terminal is closed.")
	}
	return nil
}

func (s *Server) ListTerminals(ctx context.Context, _ apigen.ListTerminalsRequestObject) (apigen.ListTerminalsResponseObject, error) {
	return apigen.ListTerminals200JSONResponse(mapAll(s.shells.kept(ctx), func(t *terminal) apigen.KeptTerminal {
		return apigen.KeptTerminal{ID: t.id, SiteID: t.place.site, Site: t.site, OpenedAt: t.opened.Unix()}
	})), nil
}

// kept lists the terminals that this browser session put aside, oldest first.
func (l *terminals) kept(ctx context.Context) []*terminal {
	l.mu.Lock()
	defer l.mu.Unlock()
	found, session := []*terminal{}, who(ctx).Session
	for _, t := range l.open {
		if session != nil && t.owner.Session.ID == session.ID && equal(string(t.owner.Session.TokenHash), string(session.TokenHash)) && t.keep.Load() && who(ctx).CanSite(t.place.site) {
			found = append(found, t)
		}
	}
	slices.SortFunc(found, func(a, b *terminal) int { return a.opened.Compare(b.opened) })
	return found
}

func (s *Server) EndTerminal(ctx context.Context, in apigen.EndTerminalRequestObject) (apigen.EndTerminalResponseObject, error) {
	t, err := s.shells.find(ctx, terminalPlace{site: in.SiteID}, in.Terminal)
	if err != nil {
		return nil, err
	}
	s.closeTerminal(t)
	return apigen.EndTerminal204Response{}, nil
}

func (s *Server) StreamTerminal(ctx context.Context, in apigen.StreamTerminalRequestObject) (apigen.StreamTerminalResponseObject, error) {
	t, err := s.shells.find(ctx, terminalPlace{site: in.SiteID}, in.Terminal)
	if err != nil {
		return nil, err
	}
	return s.stream(ctx, t), nil
}

func (s *Server) stream(ctx context.Context, t *terminal) terminalStream {
	t.read.Store(true)
	t.touch() // first, else it counts as unused
	t.keep.Store(false)
	return terminalStream{ctx: ctx, s: s, t: t}
}

type terminalStream struct {
	ctx context.Context
	s   *Server
	t   *terminal
}

func (st terminalStream) VisitStreamTerminalResponse(w http.ResponseWriter) error { return st.send(w) }
func (st terminalStream) VisitStreamConsoleResponse(w http.ResponseWriter) error  { return st.send(w) }

func (st terminalStream) send(w http.ResponseWriter) error {
	reader, old := st.t.output.attach()
	leave := func() {
		if st.t.output.detach(reader) && !st.t.keep.Load() {
			st.s.closeTerminal(st.t)
		}
	}
	defer leave()
	defer context.AfterFunc(st.ctx, leave)() // the browser is gone
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	_ = rc.SetReadDeadline(time.Time{}) // else the server ends the stream after its read timeout
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("X-Replay", strconv.Itoa(old))
	w.WriteHeader(http.StatusOK)
	if rc.Flush() != nil {
		return nil
	}
	buffer := make([]byte, 16<<10)
	for {
		n := st.t.output.next(reader, buffer)
		if n == 0 { // the shell has ended, or another page shows it now
			return nil
		}
		if _, err := w.Write(buffer[:n]); err != nil || rc.Flush() != nil {
			return nil
		}
	}
}

func (s *Server) readTerminal(t *terminal) {
	defer s.closeTerminal(t)
	buffer := make([]byte, 16<<10)
	for {
		n, err := t.device.Read(buffer)
		if n > 0 {
			t.touch()
			t.output.write(buffer[:n])
		}
		if err != nil { // the shell has ended, or the terminal was closed
			return
		}
	}
}

// watchTerminal closes the terminal when its owner lost the right to it or nobody uses it any more.
func (s *Server) watchTerminal(ctx context.Context, t *terminal) {
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-t.done:
			return
		case <-beat.C:
			p, err := s.Auth.Refresh(ctx, t.owner)
			idle := !t.keep.Load() && time.Since(time.Unix(t.used.Load(), 0)) > terminalIdle
			if err != nil || p == nil || idle || !t.place.allowed(p) || !features.Enabled(ctx, s.Store, t.place.feature()) {
				s.closeTerminal(t)
				return
			}
		}
	}
}
