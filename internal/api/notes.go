package api

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/store/db"
)

// Notes and tags are shared by everyone who may see a site or stack. Favourites belong to the person who asks.

const (
	maxNoteLength = 2000 // characters
	maxTagCount   = 10
)

var tagPattern = regexp.MustCompile(`\A[\p{L}\p{N}_-]{1,24}\z`)

// cleanNotes returns the note as plain text and the tags in lower case, each once.
func cleanNotes(in apigen.Notes) (note string, tags []string, err error) {
	note = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) && !unicode.Is(unicode.Bidi_Control, r) {
			return r
		}
		return -1
	}, strings.ReplaceAll(in.Note, "\r\n", "\n")))
	if utf8.RuneCountInString(note) > maxNoteLength {
		return "", nil, badInput("note", "A note has at most %d characters.", maxNoteLength)
	}
	tags = []string{}
	for _, tag := range in.Tags {
		tag = strings.ToLower(tag)
		if !tagPattern.MatchString(tag) {
			return "", nil, badInput("tags", "A tag has 1 to 24 letters, digits, - or _.")
		}
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	if len(tags) > maxTagCount {
		return "", nil, badInput("tags", "Use at most %d tags.", maxTagCount)
	}
	slices.Sort(tags)
	return note, tags, nil
}

func notesOut(note, tags string, err error) (apigen.Notes, error) {
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return apigen.Notes{Note: note, Tags: append([]string{}, strings.Fields(tags)...)}, err
}

func (s *Server) GetSiteNotes(ctx context.Context, in apigen.GetSiteNotesRequestObject) (apigen.GetSiteNotesResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, true); err != nil {
		return nil, err
	}
	row, err := s.Store.GetSiteNotes(ctx, in.SiteID)
	out, err := notesOut(row.Note, row.Tags, err)
	return apigen.GetSiteNotes200JSONResponse(out), err
}

func (s *Server) SetSiteNotes(ctx context.Context, in apigen.SetSiteNotesRequestObject) (apigen.SetSiteNotesResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, false); err != nil {
		return nil, err
	}
	text, tags, err := cleanNotes(*in.Body)
	if err != nil {
		return nil, err
	}
	note(ctx, "tags", tags) // the note itself stays out of the audit log
	err = s.Store.SetSiteNotes(ctx, db.SetSiteNotesParams{SiteID: in.SiteID, Note: text, Tags: strings.Join(tags, " ")})
	return apigen.SetSiteNotes200JSONResponse{Note: text, Tags: tags}, err
}

func (s *Server) SetSiteFavourite(ctx context.Context, in apigen.SetSiteFavouriteRequestObject) (apigen.SetSiteFavouriteResponseObject, error) {
	if _, err := s.site(ctx, in.SiteID, false); err != nil {
		return nil, err
	}
	user := who(ctx).User.ID
	var err error
	if in.Body.Favourite {
		err = s.Store.AddSiteFavourite(ctx, db.AddSiteFavouriteParams{UserID: user, SiteID: in.SiteID})
	} else {
		err = s.Store.RemoveSiteFavourite(ctx, db.RemoveSiteFavouriteParams{UserID: user, SiteID: in.SiteID})
	}
	return apigen.SetSiteFavourite204Response{}, err
}

func (s *Server) GetStackNotes(ctx context.Context, in apigen.GetStackNotesRequestObject) (apigen.GetStackNotesResponseObject, error) {
	if _, err := s.stack(ctx, s.Store.Queries, in.ID); err != nil {
		return nil, err
	}
	row, err := s.Store.GetStackNotes(ctx, in.ID)
	out, err := notesOut(row.Note, row.Tags, err)
	return apigen.GetStackNotes200JSONResponse(out), err
}

func (s *Server) SetStackNotes(ctx context.Context, in apigen.SetStackNotesRequestObject) (apigen.SetStackNotesResponseObject, error) {
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	text, tags, err := cleanNotes(*in.Body)
	if err != nil {
		return nil, err
	}
	note(ctx, "name", row.Name)
	note(ctx, "tags", tags)
	err = s.Store.SetStackNotes(ctx, db.SetStackNotesParams{StackID: row.ID, Note: text, Tags: strings.Join(tags, " ")})
	return apigen.SetStackNotes200JSONResponse{Note: text, Tags: tags}, err
}

func (s *Server) SetStackFavourite(ctx context.Context, in apigen.SetStackFavouriteRequestObject) (apigen.SetStackFavouriteResponseObject, error) {
	row, err := s.stack(ctx, s.Store.Queries, in.ID)
	if err != nil {
		return nil, err
	}
	user := who(ctx).User.ID
	if in.Body.Favourite {
		err = s.Store.AddStackFavourite(ctx, db.AddStackFavouriteParams{UserID: user, StackID: row.ID})
	} else {
		err = s.Store.RemoveStackFavourite(ctx, db.RemoveStackFavouriteParams{UserID: user, StackID: row.ID})
	}
	return apigen.SetStackFavourite204Response{}, err
}

// marks are the tags of sites or stacks by ID and the favourites of the person who asks.
type marks struct {
	tags       map[int64][]string
	favourites map[int64]bool
}

func (m marks) of(id int64) (tags *[]string, favourite *bool) {
	if found := m.tags[id]; found != nil {
		tags = &found
	}
	if m.favourites[id] {
		favourite = new(true)
	}
	return tags, favourite
}

func newMarks[R any](rows []R, row func(R) (int64, string), favourites []int64) marks {
	m := marks{tags: map[int64][]string{}, favourites: map[int64]bool{}}
	for _, r := range rows {
		id, tags := row(r)
		m.tags[id] = strings.Fields(tags)
	}
	for _, id := range favourites {
		m.favourites[id] = true
	}
	return m
}

func (s *Server) siteMarks(ctx context.Context) (marks, error) {
	tags, err := s.Store.ListSiteTags(ctx)
	if err != nil {
		return marks{}, err
	}
	favourites, err := s.Store.ListSiteFavourites(ctx, who(ctx).User.ID)
	return newMarks(tags, func(r db.ListSiteTagsRow) (int64, string) { return r.SiteID, r.Tags }, favourites), err
}

func (s *Server) stackMarks(ctx context.Context) (marks, error) {
	tags, err := s.Store.ListStackTags(ctx)
	if err != nil {
		return marks{}, err
	}
	favourites, err := s.Store.ListStackFavourites(ctx, who(ctx).User.ID)
	return newMarks(tags, func(r db.ListStackTagsRow) (int64, string) { return r.StackID, r.Tags }, favourites), err
}
