package api

import (
	"context"
	"database/sql"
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
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/issues"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

const (
	maxCards  = 200 // in one workspace
	cardSleep = 60  // minutes, for a console that a card makes
)

var (
	errBoardOff    = problem(http.StatusConflict, "conflict", "Switch on the board of this workspace first.")
	errCardChanged = problem(http.StatusConflict, "changed", "This task was changed or started meanwhile. Look at it again.")
	errTooMany     = problem(http.StatusConflict, "too_many", "This board has %d tasks, which is the limit. Delete some that are done.", maxCards)
)

func cardOut(c db.CodingCard) apigen.BoardCard {
	return apigen.BoardCard{
		ID: c.ID, Title: c.Title, Tool: c.Tool, Folder: c.Folder, State: apigen.BoardCardState(c.State), Version: c.Version, ConsoleID: c.ConsoleID,
		Link: c.Link, Hidden: c.Hidden != 0, Cut: c.Cut != 0, CreatedAt: c.CreatedAt, StartedAt: c.StartedAt, DoneAt: c.DoneAt,
	}
}

// cardTask is what the agent gets. The first word keeps a title such as "/clear" or "!rm" from being a command of the tool.
func cardTask(c db.CodingCard) string {
	parts := []string{strings.Join([]string{"Task:", c.Title}, " ")}
	if c.Text != "" {
		parts = append(parts, c.Text)
	}
	if c.Link != "" {
		parts = append(parts, c.Link)
	}
	return strings.Join(parts, "\n\n")
}

// board finds a workspace whose board is on.
func (s *Server) board(ctx context.Context, id int64) (db.CodingWorkspace, error) {
	w, err := s.readyWorkspace(ctx, id)
	if err == nil && w.Board == 0 {
		err = errBoardOff
	}
	return w, err
}

func (s *Server) card(ctx context.Context, id int64) (db.CodingCard, db.CodingWorkspace, error) {
	c, err := s.Store.GetCard(ctx, id)
	if err != nil {
		return c, db.CodingWorkspace{}, notFoundOr(err)
	}
	note(ctx, "card", c.ID)
	w, err := s.board(ctx, c.WorkspaceID)
	return c, w, err
}

func (s *Server) GetBoard(ctx context.Context, in apigen.GetBoardRequestObject) (apigen.GetBoardResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.GetBoard200JSONResponse{Enabled: w.Board != 0, Cards: []apigen.BoardCard{}, Sources: []apigen.BoardSource{}}
	if !out.Enabled {
		return out, nil
	}
	cards, err := s.Store.ListCards(ctx, w.ID)
	if err != nil {
		return nil, err
	}
	sources, err := s.Store.ListSources(ctx, w.ID)
	out.Cards, out.Sources = mapAll(cards, cardOut), mapAll(sources, sourceOut)
	return out, err
}

func (s *Server) SetBoard(ctx context.Context, in apigen.SetBoardRequestObject) (apigen.SetBoardResponseObject, error) {
	w, err := s.readyWorkspace(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	note(ctx, "enabled", in.Body.Enabled)
	if err := s.Store.SetBoard(ctx, db.SetBoardParams{Board: flag(in.Body.Enabled), ID: w.ID}); err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.SetBoard204Response{}, nil
}

func checkCard(title, text, tool, folder string) (db.UpdateCardParams, error) {
	out := db.UpdateCardParams{Title: strings.TrimSpace(title), Text: strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), Tool: tool, Folder: path.Clean(folder)}
	switch {
	case out.Title == "" || strings.ContainsFunc(out.Title, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) }):
		return out, badInput("title", "Give the task a title in one line.")
	case validate.OptionalText(out.Text) != nil || len(out.Text) > 19_000: // the title and a link also have to fit
		return out, badInput("text", "Use up to 19000 bytes of text without control characters.")
	case validate.RelPath(out.Folder) != nil || folder == "":
		return out, badInput("folder", "Use a folder inside the workspace, such as shop or clients/shop.")
	}
	return out, checkCardTool(tool)
}

func checkCardTool(id string) error {
	if tool, found := coding.Find(id); !found || tool.ID == coding.Shell {
		return badInput("tool", "Choose one of the agents.")
	}
	return nil
}

func createCard(ctx context.Context, q *db.Queries, card db.CreateCardParams) (db.CodingCard, error) {
	there, err := q.CountCards(ctx, card.WorkspaceID)
	if err != nil {
		return db.CodingCard{}, err
	}
	if there >= maxCards {
		return db.CodingCard{}, errTooMany
	}
	card.CreatedAt = clock.Now().Unix()
	return q.CreateCard(ctx, card)
}

// sourceOf finds the connection of a folder, a repository before a Trello board because of the link to a pull request; 0: none.
func sourceOf(ctx context.Context, q *db.Queries, workspace int64, folder string) (int64, error) {
	sources, err := q.ListSources(ctx, workspace)
	slices.SortStableFunc(sources, func(a, b db.CodingSource) int {
		return int(flag(a.Kind == issues.Trello) - flag(b.Kind == issues.Trello))
	})
	if i := slices.IndexFunc(sources, func(s db.CodingSource) bool { return s.Folder == folder }); i >= 0 {
		return sources[i].ID, err
	}
	return 0, err
}

// movedSource finds the connection of a card for the folder it gets.
func (s *Server) movedSource(ctx context.Context, c db.CodingCard, folder string) (int64, error) {
	if folder == c.Folder {
		return c.SourceID, nil
	}
	source, err := sourceOf(ctx, s.Store.Queries, c.WorkspaceID, folder)
	if err != nil || source != 0 || !strings.HasPrefix(folder, c.Folder+"-") {
		return source, err
	}
	// A branch of its own has a folder beside the project, see CreateWorktree, and belongs to the same repository.
	if c.SourceID != 0 {
		return c.SourceID, nil
	}
	return sourceOf(ctx, s.Store.Queries, c.WorkspaceID, c.Folder)
}

func (s *Server) CreateCard(ctx context.Context, in apigen.CreateCardRequestObject) (apigen.CreateCardResponseObject, error) {
	c, err := checkCard(in.Body.Title, in.Body.Text, in.Body.Tool, in.Body.Folder)
	if err != nil {
		return nil, err
	}
	w, err := s.board(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	var row db.CodingCard
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		source, err := sourceOf(ctx, q, w.ID, c.Folder)
		if err != nil {
			return err
		}
		row, err = createCard(ctx, q, db.CreateCardParams{WorkspaceID: w.ID, Title: c.Title, Text: c.Text, Tool: c.Tool, Folder: c.Folder, SourceID: source})
		return err
	})
	if err != nil {
		return nil, err
	}
	note(ctx, "card", row.ID)
	s.codingChanged(ctx)
	return apigen.CreateCard201JSONResponse(cardOut(row)), nil
}

func (s *Server) GetCard(ctx context.Context, in apigen.GetCardRequestObject) (apigen.GetCardResponseObject, error) {
	c, _, err := s.card(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetCard200JSONResponse{Card: cardOut(c), Text: c.Text, Task: cardTask(c)}, nil
}

func (s *Server) UpdateCard(ctx context.Context, in apigen.UpdateCardRequestObject) (apigen.UpdateCardResponseObject, error) {
	change, err := checkCard(in.Body.Title, in.Body.Text, in.Body.Tool, in.Body.Folder)
	if err != nil {
		return nil, err
	}
	c, _, err := s.card(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	change.ID, change.Version = c.ID, in.Body.Version
	if change.SourceID, err = s.movedSource(ctx, c, change.Folder); err != nil {
		return nil, err
	}
	n, err := s.Store.UpdateCard(ctx, change)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errCardChanged
	}
	s.codingChanged(ctx)
	return apigen.UpdateCard204Response{}, nil
}

func (s *Server) DeleteCard(ctx context.Context, in apigen.DeleteCardRequestObject) (apigen.DeleteCardResponseObject, error) {
	c, _, err := s.card(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	n, err := s.Store.DeleteCard(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, problem(http.StatusConflict, "conflict", "This task has started. Finish it or put it back first.")
	}
	s.codingChanged(ctx)
	return apigen.DeleteCard204Response{}, nil
}

// StartCard claims the card before the agent starts anything, so that two clicks can't start it twice.
func (s *Server) StartCard(ctx context.Context, in apigen.StartCardRequestObject) (apigen.StartCardResponseObject, error) {
	c, w, err := s.card(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	status, err := s.Agent.CodingStatus(ctx, ops.CodingStatusIn{})
	if err != nil {
		return nil, err
	}
	var console db.CodingConsole
	err = s.Store.Tx(ctx, func(q *db.Queries) (err error) {
		if c, err = q.GetCard(ctx, c.ID); err != nil {
			return notFoundOr(err)
		}
		if c.State != jobs.CardTodo || c.Version != in.Body.Version {
			return errCardChanged
		}
		held, err := jobs.FolderHeld(ctx, q, w.ID, c.Folder)
		if err != nil {
			return err
		}
		if held {
			return problem(http.StatusConflict, "conflict", "Another task has this folder until it is finished or put back. Use a branch of its own to work side by side.")
		}
		if console, err = cardConsole(ctx, q, c, status.Consoles); err != nil {
			return err
		}
		n, err := q.StartCard(ctx, db.StartCardParams{ConsoleID: console.ID, StartedAt: clock.Now().Unix(), ID: c.ID, Version: c.Version})
		if err == nil && n == 0 {
			return errCardChanged
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	note(ctx, "tool", c.Tool)
	note(ctx, "folder", c.Folder)
	defer s.codingChanged(context.WithoutCancel(ctx))
	if err := s.startCard(wholeCtx(ctx), w, c, console); err != nil {
		return nil, err
	}
	return apigen.StartCard200JSONResponse{ConsoleID: console.ID}, nil
}

// cardConsole finds or makes the console of this agent and folder. An agent that is awake there would change the same files.
func cardConsole(ctx context.Context, q *db.Queries, c db.CodingCard, awake []ops.CodingConsole) (out db.CodingConsole, err error) {
	all, err := q.ListConsoles(ctx)
	if err != nil {
		return out, err
	}
	own := 0
	for _, one := range all {
		if one.WorkspaceID != c.WorkspaceID {
			continue
		}
		own++
		if one.Tool == c.Tool && one.Folder == c.Folder {
			out = one
		}
		if one.Tool != coding.Shell && jobs.FoldersOverlap(one.Folder, c.Folder) && slices.ContainsFunc(awake, func(a ops.CodingConsole) bool { return a.ID == one.ID }) {
			return out, problem(http.StatusConflict, "conflict", "An agent is awake in this folder. Put its console to sleep first, or use a branch of its own.")
		}
	}
	if out.Task != "" {
		return out, problem(http.StatusConflict, "conflict", "The console of this agent has a first task that hasn't begun. Open that console or remove it first.")
	}
	if out.ID != 0 {
		return out, nil
	}
	if own >= maxConsoles {
		return out, problem(http.StatusConflict, "too_many", "This workspace has too many consoles. Remove one first.")
	}
	return q.CreateConsole(ctx, db.CreateConsoleParams{WorkspaceID: c.WorkspaceID, Tool: c.Tool, Folder: c.Folder, SleepMinutes: cardSleep, CreatedAt: time.Now().Unix()})
}

// startCard gives the card back only if it is certain that nothing runs. Otherwise its console shows what became of it.
func (s *Server) startCard(ctx context.Context, w db.CodingWorkspace, c db.CodingCard, console db.CodingConsole) error {
	out, err := s.Agent.CodingConsoleStart(ctx, ops.CodingConsoleStartIn{ID: console.ID, Workspace: w.Name, Tool: c.Tool, Folder: c.Folder, SleepMinutes: int(console.SleepMinutes), Task: cardTask(c)})
	if !out.Started && (err == nil || ops.ErrorCode(err) != "") {
		if err == nil {
			err = problem(http.StatusConflict, "conflict", "The console woke up meanwhile, so the task was not started.")
		}
		return errors.Join(err, s.Store.UnstartCard(ctx, db.UnstartCardParams{ID: c.ID, ConsoleID: console.ID}))
	}
	// Without an answer it may run, so all of this counts for it, too. The end that an earlier planned task has left behind must not hit this one.
	stopErr := s.Store.SetCodingPlanStop(ctx, db.SetCodingPlanStopParams{ConsoleID: console.ID})
	n, markErr := s.Store.MarkConsoleStarted(ctx, console.ID)
	now, cardErr := s.Store.GetCard(ctx, c.ID)
	problems := errors.Join(stopErr, markErr, cardErr)
	// Its console was deleted or the card put back while the agent started: nobody expects it to run.
	if problems != nil || n == 0 || now.State != jobs.CardStarted || now.ConsoleID != console.ID {
		if problems == nil {
			problems = errCardChanged
		}
		_, stopErr := s.Agent.CodingConsoleStop(ctx, ops.CodingConsoleStopIn{ID: console.ID})
		return errors.Join(problems, stopErr)
	}
	return err
}

func (s *Server) FinishCard(ctx context.Context, in apigen.FinishCardRequestObject) (apigen.FinishCardResponseObject, error) {
	return apigen.FinishCard204Response{}, s.endCard(ctx, in.ID, jobs.CardDone)
}

func (s *Server) ReopenCard(ctx context.Context, in apigen.ReopenCardRequestObject) (apigen.ReopenCardResponseObject, error) {
	return apigen.ReopenCard204Response{}, s.endCard(ctx, in.ID, jobs.CardTodo)
}

// stopCard puts the console to sleep, unless its number belongs to another one by now, which a restored database makes possible.
func (s *Server) stopCard(ctx context.Context, c db.CodingCard) error {
	if c.State != jobs.CardStarted {
		return nil
	}
	one, err := s.Store.GetConsole(ctx, c.ConsoleID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || one.WorkspaceID != c.WorkspaceID || one.Tool != c.Tool || one.Folder != c.Folder {
		return err
	}
	_, err = s.Agent.CodingConsoleStop(agentCtx(ctx), ops.CodingConsoleStopIn{ID: one.ID})
	return err
}

// endCard puts the console to sleep first: the folder is free for the next task only when nobody works there.
func (s *Server) endCard(ctx context.Context, id int64, state string) error {
	c, w, err := s.card(ctx, id)
	if err != nil {
		return err
	}
	if err := s.stopCard(ctx, c); err != nil {
		return err
	}
	change := db.EndCardParams{State: state, ID: c.ID}
	if state == jobs.CardDone {
		change.DoneAt = clock.Now().Unix()
		// Only for the link to a pull request, so a folder without Git is no reason to stop.
		if git, err := s.Agent.CodingGitStatus(agentCtx(ctx), ops.CodingGitStatusIn{Workspace: w.Name, Folder: c.Folder}); err == nil && proposable(git.Branch) {
			change.Branch = git.Branch
		}
	}
	if _, err := s.Store.EndCard(ctx, change); err != nil {
		return err
	}
	s.codingChanged(ctx)
	return nil
}
