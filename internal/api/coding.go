package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/events"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	codingFeature = "coding"
	maxWorkspaces = 50
	maxConsoles   = 20 // in one workspace
)

func (s *Server) GetCoding(ctx context.Context, _ apigen.GetCodingRequestObject) (apigen.GetCodingResponseObject, error) {
	status, err := s.Agent.CodingStatus(ctx, ops.CodingStatusIn{})
	if err != nil {
		return nil, err
	}
	workspaces, err := s.Store.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	consoles, err := s.Store.ListConsoles(ctx)
	if err != nil {
		return nil, err
	}
	plans, err := s.consolePlans(ctx)
	if err != nil {
		return nil, err
	}
	awake := map[int64]*ops.CodingConsole{}
	for i, c := range status.Consoles {
		awake[c.ID] = &status.Consoles[i]
	}
	limits := coding.LimitsFor(status.TotalMB)
	out := apigen.GetCoding200JSONResponse{
		Tools: codingTools(status.Tools), Workspaces: []apigen.CodingWorkspace{},
		EnoughMemory: status.TotalMB >= coding.MinMemory, AvailableMb: status.AvailableMB, ConsoleMb: limits.Max, MaxAwake: limits.Awake,
	}
	for _, w := range workspaces {
		row := apigen.CodingWorkspace{ID: w.ID, Name: w.Name, State: apigen.CodingWorkspaceState(w.State), LastError: w.LastError, Board: w.Board != 0, Consoles: []apigen.CodingConsole{}}
		for _, c := range consoles {
			if c.WorkspaceID == w.ID {
				one := consoleOut(c, awake[c.ID])
				one.Plan = plans[c.ID]
				row.Consoles = append(row.Consoles, one)
			}
		}
		out.Workspaces = append(out.Workspaces, row)
	}
	return out, nil
}

func codingTools(installed []ops.CodingTool) []apigen.CodingTool {
	versions := map[string]string{}
	for _, t := range installed {
		versions[t.ID] = t.Version
	}
	return mapAll(coding.Tools, func(t coding.Tool) apigen.CodingTool {
		return apigen.CodingTool{ID: t.ID, Name: t.Name, Vendor: t.Vendor, AnyModel: t.AnyModel, License: t.License, DiskMb: t.DiskMB, MemoryMb: t.MemoryMB, Version: versions[t.ID], Builtin: t.ID == coding.Shell}
	})
}

func consoleOut(c db.CodingConsole, awake *ops.CodingConsole) apigen.CodingConsole {
	out := apigen.CodingConsole{State: apigen.CodingConsoleStateAsleep, ID: c.ID, Title: c.Title, Tool: c.Tool, Folder: c.Folder, SleepMinutes: int(c.SleepMinutes), Usage: []apigen.CodingUsage{}}
	if awake != nil {
		for _, u := range awake.Usage {
			if u.Tool == c.Tool {
				out.Usage = append(out.Usage, apigen.CodingUsage{Name: u.Name, Minutes: u.Minutes, Percent: u.Percent, ResetsAt: u.ResetsAt})
			}
		}
		out.State = consoleState(awake, time.Now().Unix())
		out.Replies = takesReply(c.Tool, awake, time.Now().Unix())
		out.Awake, out.StartedAt, out.MemoryMb = true, awake.StartedAt, awake.MemoryMB
	}
	return out
}

const (
	noteEvery = 15 // seconds between two looks at a console, see packaging/coding/console
	settling  = 5  // seconds in which a program may still draw after its call
)

// takesReply is false where Enter could accept a choice that the person hasn't seen, such as a permission.
func takesReply(id string, c *ops.CodingConsole, now int64) bool {
	tool, _ := coding.Find(id)
	return tool.EndOfTurn && !c.Asks && consoleState(c, now) == apigen.CodingConsoleStateWaiting
}

func consoleState(c *ops.CodingConsole, now int64) apigen.CodingConsoleState {
	switch {
	case c.WaitingAt > 0 && c.ActiveAt <= c.WaitingAt+settling:
		return apigen.CodingConsoleStateWaiting
	case now-c.ActiveAt <= 2*noteEvery, c.ActiveAt == 0 && now-c.StartedAt <= 2*noteEvery: // it hasn't been looked at yet
		return apigen.CodingConsoleStateWorking
	}
	return apigen.CodingConsoleStateIdle
}

// vendorTool finds one that can be installed.
func vendorTool(id string) (coding.Tool, error) {
	tool, found := coding.Find(id)
	if !found || tool.ID == coding.Shell {
		return tool, errNotFound
	}
	return tool, nil
}

func (s *Server) InstallCodingTool(ctx context.Context, in apigen.InstallCodingToolRequestObject) (apigen.InstallCodingToolResponseObject, error) {
	tool, err := vendorTool(in.Tool)
	if err != nil {
		return nil, err
	}
	ref, err := s.enqueue(ctx, jobs.CodingToolSpec(tool, false))
	return apigen.InstallCodingTool202JSONResponse(ref), err
}

func (s *Server) RemoveCodingTool(ctx context.Context, in apigen.RemoveCodingToolRequestObject) (apigen.RemoveCodingToolResponseObject, error) {
	tool, err := vendorTool(in.Tool)
	if err != nil {
		return nil, err
	}
	ref, err := s.enqueue(ctx, jobs.CodingToolSpec(tool, true))
	return apigen.RemoveCodingTool202JSONResponse(ref), err
}

func (s *Server) CreateWorkspace(ctx context.Context, in apigen.CreateWorkspaceRequestObject) (apigen.CreateWorkspaceResponseObject, error) {
	name := in.Body.Name
	if err := validate.WorkspaceName(name); err != nil {
		return nil, badInput("name", "%s", sentence(err))
	}
	note(ctx, "name", name)
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		all, err := q.ListWorkspaces(ctx)
		if err != nil {
			return 0, err
		}
		if len(all) >= maxWorkspaces {
			return 0, problem(http.StatusConflict, "too_many", "There are too many workspaces. Delete one first.")
		}
		row, err := q.CreateWorkspace(ctx, db.CreateWorkspaceParams{Name: name, CreatedAt: time.Now().Unix()})
		if store.IsUnique(err) {
			return 0, badInput("name", "A workspace with this name exists already.")
		}
		if err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.WorkspaceSpec(row, false))
	})
	return apigen.CreateWorkspace202JSONResponse(ref), err
}

func (s *Server) DeleteWorkspace(ctx context.Context, in apigen.DeleteWorkspaceRequestObject) (apigen.DeleteWorkspaceResponseObject, error) {
	ref, err := s.enqueueTx(ctx, func(q *db.Queries) (int64, error) {
		row, err := q.GetWorkspace(ctx, in.ID)
		if err != nil {
			return 0, notFoundOr(err)
		}
		note(ctx, "name", row.Name)
		if _, err := q.SetWorkspaceState(ctx, db.SetWorkspaceStateParams{State: jobs.WorkspaceDeleting, ID: row.ID}); err != nil {
			return 0, err
		}
		if err := jobs.CancelReviews(ctx, q, row.ID); err != nil {
			return 0, err
		}
		return s.enqueueIn(ctx, q, jobs.WorkspaceSpec(row, true))
	})
	return apigen.DeleteWorkspace202JSONResponse(ref), err
}

func (s *Server) CreateConsole(ctx context.Context, in apigen.CreateConsoleRequestObject) (apigen.CreateConsoleResponseObject, error) {
	tool, found := coding.Find(in.Body.Tool)
	if !found {
		return nil, badInput("tool", "Choose one of the tools.")
	}
	folder := path.Clean(in.Body.Folder)
	if err := validate.RelPath(folder); err != nil || in.Body.Folder == "" {
		return nil, badInput("folder", "Use a folder inside the workspace, such as shop or clients/shop.")
	}
	task := ""
	if in.Body.Task != nil && *in.Body.Task != "" {
		task = *in.Body.Task
		if tool.ID == coding.Shell {
			return nil, badInput("task", "A shell takes no task. Choose an agent.")
		}
		if err := validate.LongText(task); err != nil {
			return nil, badInput("task", "%s", sentence(err))
		}
		if err := s.recentlyConfirmed(ctx, who(ctx)); err != nil { // like a text for a console that runs
			return nil, err
		}
	}
	var row db.CodingConsole
	err := s.Store.Tx(ctx, func(q *db.Queries) error {
		w, err := q.GetWorkspace(ctx, in.ID)
		if err != nil {
			return notFoundOr(err)
		}
		if w.State != jobs.WorkspaceReady {
			return errWorkspaceBusy
		}
		all, err := q.ListConsoles(ctx)
		if err != nil {
			return err
		}
		own := 0
		for _, c := range all {
			if c.WorkspaceID == w.ID {
				own++
			}
		}
		if own >= maxConsoles {
			return problem(http.StatusConflict, "too_many", "This workspace has too many consoles. Remove one first.")
		}
		note(ctx, "name", w.Name)
		note(ctx, "tool", tool.ID)
		row, err = q.CreateConsole(ctx, db.CreateConsoleParams{WorkspaceID: w.ID, Tool: tool.ID, Folder: folder, SleepMinutes: int64(in.Body.SleepMinutes), CreatedAt: time.Now().Unix(), Task: task})
		if store.IsUnique(err) {
			return badInput("folder", "This tool has a console in this folder already. Two would mix up their conversations.")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.CreateConsole200JSONResponse(consoleOut(row, nil)), nil
}

var errWorkspaceBusy = problem(http.StatusConflict, "conflict", "This workspace is not ready.")

func (s *Server) console(ctx context.Context, id int64) (db.GetConsoleRow, error) {
	row, err := s.Store.GetConsole(ctx, id)
	if err != nil {
		return row, notFoundOr(err)
	}
	note(ctx, "name", row.Workspace)
	note(ctx, "tool", row.Tool)
	return row, nil
}

func (s *Server) ListConsoleScreens(ctx context.Context, _ apigen.ListConsoleScreensRequestObject) (apigen.ListConsoleScreensResponseObject, error) {
	out, err := s.Agent.CodingScreens(agentCtx(ctx), ops.CodingScreensIn{})
	if err != nil {
		return nil, err
	}
	return apigen.ListConsoleScreens200JSONResponse(mapAll(out.Screens, func(c ops.CodingScreen) apigen.ConsoleScreen {
		return apigen.ConsoleScreen{ID: c.ID, At: c.At, Text: c.Text}
	})), nil
}

func (s *Server) UpdateConsole(ctx context.Context, in apigen.UpdateConsoleRequestObject) (apigen.UpdateConsoleResponseObject, error) {
	row, err := s.console(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Body.Title)
	if strings.ContainsFunc(title, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) }) {
		return nil, badInput("title", "Use a name in one line.")
	}
	n, err := s.Store.UpdateConsole(ctx, db.UpdateConsoleParams{Title: title, SleepMinutes: int64(in.Body.SleepMinutes), ID: row.ID})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errNotFound
	}
	s.codingChanged(ctx)
	return apigen.UpdateConsole204Response{}, nil
}

func (s *Server) DeleteConsole(ctx context.Context, in apigen.DeleteConsoleRequestObject) (apigen.DeleteConsoleResponseObject, error) {
	row, err := s.console(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if _, err := s.Agent.CodingConsoleStop(agentCtx(ctx), ops.CodingConsoleStopIn{ID: row.ID}); err != nil {
		return nil, err
	}
	if err := s.Store.DeleteConsole(ctx, row.ID); err != nil {
		return nil, err
	}
	// Again, for one that somebody opened in between.
	if _, err := s.Agent.CodingConsoleStop(agentCtx(context.WithoutCancel(ctx)), ops.CodingConsoleStopIn{ID: row.ID}); err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.DeleteConsole204Response{}, nil
}

func (s *Server) SleepConsole(ctx context.Context, in apigen.SleepConsoleRequestObject) (apigen.SleepConsoleResponseObject, error) {
	row, err := s.console(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if _, err := s.Agent.CodingConsoleStop(agentCtx(ctx), ops.CodingConsoleStopIn{ID: row.ID}); err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.SleepConsole204Response{}, nil
}

// OpenConsole wakes the console, which goes on when this terminal closes.
func (s *Server) OpenConsole(ctx context.Context, in apigen.OpenConsoleRequestObject) (apigen.OpenConsoleResponseObject, error) {
	row, err := s.console(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if row.WorkspaceState != jobs.WorkspaceReady {
		return nil, errWorkspaceBusy
	}
	t, err := s.openTerminal(ctx, terminalPlace{console: row.ID}, *in.Body, func(ctx context.Context, number int) error {
		start := ops.CodingConsoleStartIn{ID: row.ID, Workspace: row.Workspace, Tool: row.Tool, Folder: row.Folder, SleepMinutes: int(row.SleepMinutes), Resume: row.Started != 0, Task: row.Task}
		out, err := s.Agent.CodingConsoleStart(ctx, start)
		if err != nil {
			return err
		}
		mark := s.Store.MarkConsoleStarted // its first task waits for the next start
		if out.Started {
			mark = s.Store.SetConsoleStarted
		}
		if n, err := mark(ctx, row.ID); err != nil {
			return err
		} else if n == 0 { // deleted meanwhile, and nothing in the panel would show it any more
			_, err := s.Agent.CodingConsoleStop(ctx, ops.CodingConsoleStopIn{ID: row.ID})
			return errors.Join(errNotFound, err)
		}
		if _, err = s.Agent.CodingConsoleView(ctx, ops.CodingConsoleViewIn{ID: row.ID, Workspace: row.Workspace, Terminal: number}); err != nil {
			return err
		}
		// Whoever looks takes over from a planned run, which then has no end any more.
		return s.Store.SetCodingPlanStop(ctx, db.SetCodingPlanStopParams{ConsoleID: row.ID})
	})
	if err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.OpenConsole200JSONResponse{ID: t.id}, nil
}

func (s *Server) SendToConsole(ctx context.Context, in apigen.SendToConsoleRequestObject) (apigen.SendToConsoleResponseObject, error) {
	if err := validate.LongText(in.Body.Text); err != nil {
		return nil, badInput("text", "%s", sentence(err))
	}
	row, err := s.console(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	status, err := s.Agent.CodingStatus(ctx, ops.CodingStatusIn{})
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(status.Consoles, func(c ops.CodingConsole) bool { return c.ID == row.ID })
	if i < 0 {
		return nil, problem(http.StatusConflict, "conflict", "This console sleeps. Open it first.")
	}
	if !takesReply(row.Tool, &status.Consoles[i], time.Now().Unix()) {
		return nil, problem(http.StatusConflict, "conflict", "This console doesn't wait for a message right now. Open it to see what it needs.")
	}
	if _, err := s.Agent.CodingConsoleSend(agentCtx(ctx), ops.CodingConsoleSendIn{ID: row.ID, Workspace: row.Workspace, Text: in.Body.Text}); err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.SendToConsole204Response{}, nil
}

func (s *Server) StreamConsole(ctx context.Context, in apigen.StreamConsoleRequestObject) (apigen.StreamConsoleResponseObject, error) {
	t, err := s.shells.find(ctx, terminalPlace{console: in.ID}, in.Terminal)
	if err != nil {
		return nil, err
	}
	return s.stream(ctx, t), nil
}

func (s *Server) WriteConsole(ctx context.Context, in apigen.WriteConsoleRequestObject) (apigen.WriteConsoleResponseObject, error) {
	t, err := s.shells.find(ctx, terminalPlace{console: in.ID}, in.Terminal)
	if err != nil {
		return nil, err
	}
	return apigen.WriteConsole204Response{}, t.input(*in.Body)
}

// codingChanged tells other open pages; a lost event is no reason to report a failure.
func (s *Server) codingChanged(ctx context.Context) {
	_ = events.Publish(ctx, s.Store, events.Event{Type: "coding", AdminOnly: true})
}
