package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/issues"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
)

const (
	maxSources  = 10 // in one workspace
	fetchIssues = 45 * time.Second
)

func sourceOut(s db.CodingSource) apigen.BoardSource {
	return apigen.BoardSource{ID: s.ID, Kind: apigen.SourceKind(s.Kind), Host: s.Host, Project: s.Project, Folder: s.Folder, HasKey: len(s.KeyEnc) > 0}
}

func (s *Server) CreateSource(ctx context.Context, in apigen.CreateSourceRequestObject) (apigen.CreateSourceResponseObject, error) {
	b := in.Body
	source := issues.Source{Kind: string(b.Kind), Host: strings.ToLower(strings.TrimSpace(b.Host)), Project: strings.Trim(strings.TrimSuffix(strings.TrimSpace(b.Project), ".git"), "/")}
	if b.Key != nil {
		source.Key = strings.TrimSpace(*b.Key)
	}
	if source.Kind == issues.Trello { // whatever the client sends
		source.Host, source.Project = issues.TrelloHost, issues.TrelloBoard(source.Project)
	}
	folder := path.Clean(b.Folder)
	switch err := source.Check(); {
	case !b.Kind.Valid():
		return nil, badInput("kind", "Choose GitHub or GitLab.")
	case err != nil:
		return nil, badInput("project", "%s", sentence(err))
	case validate.RelPath(folder) != nil || b.Folder == "":
		return nil, badInput("folder", "Use a folder inside the workspace, such as shop or clients/shop.")
	case source.Key != "" && validate.CloudCredential(source.Key) != nil:
		return nil, badInput("key", "This is no key. Copy it again, without spaces.")
	case source.CheckKey() != nil:
		return nil, badInput("key", "%s", sentence(source.CheckKey()))
	}
	w, err := s.board(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	row := db.CodingSource{WorkspaceID: w.ID, Kind: source.Kind, Host: source.Host, Project: source.Project, Folder: folder, KeyEnc: []byte{}}
	if source.Key != "" {
		row.KeyEnc = s.Box.Seal(jobs.SourceLabel(row), []byte(source.Key))
	}
	note(ctx, "host", row.Host)
	note(ctx, "project", row.Project)
	err = s.Store.Tx(ctx, func(q *db.Queries) error {
		all, err := q.ListSources(ctx, w.ID)
		if err != nil {
			return err
		}
		if len(all) >= maxSources {
			return problem(http.StatusConflict, "too_many", "There are too many connections. Remove one first.")
		}
		row, err = q.CreateSource(ctx, db.CreateSourceParams{WorkspaceID: row.WorkspaceID, Kind: row.Kind, Host: row.Host, Project: row.Project, Folder: row.Folder, KeyEnc: row.KeyEnc})
		if store.IsUnique(err) {
			return badInput("project", "This repository is connected already. Remove the connection to change it.")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.CreateSource201JSONResponse(sourceOut(row)), nil
}

func (s *Server) DeleteSource(ctx context.Context, in apigen.DeleteSourceRequestObject) (apigen.DeleteSourceResponseObject, error) {
	row, err := s.Store.GetSource(ctx, in.ID) // also while the board is off, to get rid of a key
	if err != nil {
		return nil, notFoundOr(err)
	}
	note(ctx, "project", row.Project)
	if err := s.Store.DeleteSource(ctx, row.ID); err != nil {
		return nil, err
	}
	s.codingChanged(ctx)
	return apigen.DeleteSource204Response{}, nil
}

func (s *Server) source(ctx context.Context, id int64) (db.CodingSource, issues.Source, error) {
	row, err := s.Store.GetSource(ctx, id)
	if err != nil {
		return row, issues.Source{}, notFoundOr(err)
	}
	if _, err := s.board(ctx, row.WorkspaceID); err != nil {
		return row, issues.Source{}, err
	}
	note(ctx, "project", row.Project)
	out := repositoryOf(row)
	if len(row.KeyEnc) == 0 {
		return row, out, nil
	}
	key, err := s.Box.Open(jobs.SourceLabel(row), row.KeyEnc)
	out.Key = string(key)
	return row, out, err
}

// issueClient allows one request at a time from this server, which also keeps the memory for the answers small.
func (s *Server) issueClient() (issues.Client, func(), error) {
	if !s.fetching.TryLock() {
		return issues.Client{}, nil, problem(http.StatusConflict, "conflict", "Issues are being loaded already. Try again in a moment.")
	}
	if s.Issues != nil {
		return *s.Issues, s.fetching.Unlock, nil
	}
	return issues.NewClient(), s.fetching.Unlock, nil
}

func cardsByLink(ctx context.Context, q *db.Queries, workspace int64) (map[string]int64, error) {
	cards, err := q.ListCardLinks(ctx, workspace)
	out := map[string]int64{}
	for _, c := range cards {
		out[c.Link] = c.ID
	}
	return out, err
}

func (s *Server) FetchIssues(ctx context.Context, in apigen.FetchIssuesRequestObject) (apigen.FetchIssuesResponseObject, error) {
	row, source, err := s.source(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	client, done, err := s.issueClient()
	if err != nil {
		return nil, err
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, fetchIssues)
	defer cancel()
	list, more, err := client.List(ctx, source)
	if err != nil {
		return nil, problem(http.StatusConflict, "source", "%s", sentence(err))
	}
	known, err := cardsByLink(ctx, s.Store.Queries, row.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return apigen.FetchIssues200JSONResponse{More: more, Issues: mapAll(list, func(i issues.Issue) apigen.BoardIssue {
		return apigen.BoardIssue{Number: i.Number, Title: i.Title, Author: i.Author, Link: i.Link, CreatedAt: i.CreatedAt, CardID: known[i.Link]}
	})}, nil
}

// ImportIssues keeps what it got when a later issue fails, and says why it stopped.
func (s *Server) ImportIssues(ctx context.Context, in apigen.ImportIssuesRequestObject) (apigen.ImportIssuesResponseObject, error) {
	if n := len(in.Body.Numbers); n < 1 || n > 20 || slices.Min(in.Body.Numbers) < 1 {
		return nil, badInput("numbers", "Choose 1 to 20 issues.")
	}
	if err := checkCardTool(in.Body.Tool); err != nil {
		return nil, err
	}
	row, source, err := s.source(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	client, done, err := s.issueClient()
	if err != nil {
		return nil, err
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, fetchIssues)
	defer cancel()
	defer s.codingChanged(context.WithoutCancel(ctx))
	out := apigen.ImportIssues200JSONResponse{}
	for _, number := range in.Body.Numbers {
		issue, err := client.One(ctx, source, number)
		if err != nil {
			out.Problem = sentence(err)
			break
		}
		added := 0
		err = s.Store.Tx(ctx, func(q *db.Queries) error {
			known, err := cardsByLink(ctx, q, row.WorkspaceID)
			if err != nil || known[issue.Link] != 0 {
				return err
			}
			if _, err := q.GetSource(ctx, row.ID); err != nil { // disconnected meanwhile
				return notFoundOr(err)
			}
			_, err = createCard(ctx, q, db.CreateCardParams{
				WorkspaceID: row.WorkspaceID, Title: issue.Title, Text: issue.Text, Tool: in.Body.Tool, Folder: row.Folder,
				SourceID: row.ID, Link: issue.Link, Hidden: flag(issue.Hidden), Cut: flag(issue.Cut),
			})
			added = 1
			return err
		})
		if errors.Is(err, errTooMany) {
			out.Problem = errTooMany.Error()
			break
		}
		if err != nil {
			return nil, err
		}
		out.Added += added
	}
	note(ctx, "added", out.Added)
	return out, nil
}

// GetProposal takes host and project from the connection. An agent could point the repository's own address at a lookalike.
func (s *Server) GetProposal(ctx context.Context, in apigen.GetProposalRequestObject) (apigen.GetProposalResponseObject, error) {
	c, w, err := s.card(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.GetProposal200JSONResponse{}
	sources, err := s.Store.ListSources(ctx, w.ID) // only its own: a restored database can give out a number again
	if err != nil {
		return nil, err
	}
	row, found := cardSource(c, sources)
	if !found { // also without a repository: Trello has no pull requests
		return out, nil
	}
	branch := c.Branch
	if c.State != jobs.CardDone {
		git, err := s.Agent.CodingGitStatus(agentCtx(ctx), ops.CodingGitStatusIn{Workspace: w.Name, Folder: c.Folder})
		if err != nil {
			return nil, err
		}
		branch = git.Branch
	}
	if proposable(branch) {
		out.Branch, out.URL = branch, repositoryOf(row).Proposal(branch)
	}
	return out, nil
}

func repositoryOf(s db.CodingSource) issues.Source {
	return issues.Source{Kind: s.Kind, Host: s.Host, Project: s.Project}
}

// cardSource finds the repository for the pull request link, also one that was connected after the card was written, or again with a
// new key. A Trello board is none, but its card may work in a branch folder beside the repository's.
func cardSource(c db.CodingCard, all []db.CodingSource) (db.CodingSource, bool) {
	folder := c.Folder
	if i := slices.IndexFunc(all, func(s db.CodingSource) bool { return s.ID == c.SourceID && s.Kind == issues.Trello }); i >= 0 && strings.HasPrefix(folder, all[i].Folder+"-") {
		folder = all[i].Folder
	}
	all = slices.DeleteFunc(slices.Clone(all), func(s db.CodingSource) bool { return s.Kind == issues.Trello })
	for _, fits := range []func(db.CodingSource) bool{
		func(s db.CodingSource) bool { return s.ID == c.SourceID },
		func(s db.CodingSource) bool { return c.SourceID != 0 && repositoryOf(s).Has(c.Link) },
		func(s db.CodingSource) bool { return s.Folder == folder },
	} {
		if i := slices.IndexFunc(all, fits); i >= 0 {
			return all[i], true
		}
	}
	return db.CodingSource{}, false
}

func proposable(branch string) bool {
	return validate.GitRef(branch) == nil && !strings.Contains(branch, "..") && branch != "main" && branch != "master"
}
