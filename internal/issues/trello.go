package issues

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	Trello     = "trello"
	TrelloHost = "trello.com"

	trelloAPI      = "https://api.trello.com/1/"
	trelloCardPage = "https://trello.com/c/"
	boardMost      = 1000 // cards that Trello gives at once
)

var (
	trelloID    = regexp.MustCompile(`^[A-Za-z0-9]{8}$`)
	trelloBoard = regexp.MustCompile(`^https://trello\.com/b/([A-Za-z0-9]{8})(?:[/?#].*)?$`)
	trelloKey   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}:[A-Za-z0-9_-]{1,400}$`)
)

// TrelloBoard takes the short link out of a pasted address of a board; other text stays as it is.
func TrelloBoard(typed string) string {
	if found := trelloBoard.FindStringSubmatch(typed); found != nil {
		return found[1]
	}
	return typed
}

func (s Source) checkBoard() error {
	if s.Host != TrelloHost || !trelloID.MatchString(s.Project) {
		return errors.New("enter the board as in its address, such as https://trello.com/b/AbCd1234/name")
	}
	return nil
}

// CheckKey is for Trello, which needs a key and a token even for a public board.
func (s Source) CheckKey() error {
	if s.Kind == Trello && !trelloKey.MatchString(s.Key) {
		return errors.New("enter the API key and the token as key:token")
	}
	return nil
}

// The key goes in a header only: Trello's own examples put it into the address, which ends up in logs.
func trelloAuthorization(key string) string {
	id, token, _ := strings.Cut(key, ":")
	return strings.Join([]string{"OAuth", `oauth_consumer_key="` + id + `",`, `oauth_token="` + token + `"`}, " ")
}

// trelloRefusesKey: Trello also says it with other statuses than 401.
func trelloRefusesKey(res *http.Response) bool {
	if res.StatusCode < 400 || res.StatusCode >= 500 || res.StatusCode == http.StatusTooManyRequests {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 200))
	text := strings.ToLower(string(body))
	return err == nil && (strings.HasPrefix(text, "invalid key") || strings.HasPrefix(text, "invalid token"))
}

type trelloCard struct {
	Name      string    `json:"name"`
	Desc      string    `json:"desc"`
	IDShort   int64     `json:"idShort"`
	ShortLink string    `json:"shortLink"`
	IDBoard   string    `json:"idBoard"`
	Closed    bool      `json:"closed"`
	Activity  time.Time `json:"dateLastActivity"`
}

// listedCard is what is kept of an entry of the list; link and board are not yet shown to anybody.
type listedCard struct {
	Issue
	short, board string
}

// visibleCards are those that are neither archived nor in an archived list, newest first. Full: there may be more.
func (c Client) visibleCards(ctx context.Context, s Source) (out []listedCard, full bool, err error) {
	address := fmt.Sprintf("%sboards/%s/cards/visible?fields=name,idShort,shortLink,shortUrl,idBoard,dateLastActivity&limit=%d", trelloAPI, s.Project, boardMost)
	seen := 0
	err = c.get(ctx, s, address, maxPage, func(d *json.Decoder) error {
		if t, err := d.Token(); err != nil || t != json.Delim('[') {
			return ErrAnswer
		}
		for d.More() && seen < boardMost {
			var a trelloCard
			if err := d.Decode(&a); err != nil {
				return err
			}
			seen++
			if a.IDShort >= 1 && trelloID.MatchString(a.ShortLink) {
				out = append(out, listedCard{a.issue(), a.ShortLink, a.IDBoard})
			}
		}
		return nil
	})
	// The order of Trello's answer isn't documented.
	slices.SortStableFunc(out, func(a, b listedCard) int { return cmp.Compare(b.CreatedAt, a.CreatedAt) })
	return out, seen >= boardMost, err
}

// issue has the last activity as the time of creation, which Trello doesn't tell.
func (a trelloCard) issue() Issue {
	out := Issue{Number: a.IDShort, Title: oneLine(a.Name, maxTitle), Link: trelloCardPage + a.ShortLink}
	if out.Title == "" {
		out.Title = fmt.Sprintf("#%d", a.IDShort)
	}
	if !a.Activity.IsZero() {
		out.CreatedAt = a.Activity.Unix()
	}
	return out
}

func (c Client) boardCards(ctx context.Context, s Source) ([]Issue, bool, error) {
	cards, full, err := c.visibleCards(ctx, s)
	if err != nil {
		return nil, false, err
	}
	out := []Issue{}
	for _, card := range cards[:min(len(cards), Newest)] {
		out = append(out, card.Issue)
	}
	return out, full || len(cards) > Newest, nil
}

// boardCard looks the number up in the board first: Trello documents only the short link as the id of a card.
func (c Client) boardCard(ctx context.Context, s Source, number int64) (Issue, error) {
	cards, _, err := c.visibleCards(ctx, s)
	if err != nil {
		return Issue{}, err
	}
	i := slices.IndexFunc(cards, func(card listedCard) bool { return card.Number == number })
	if i < 0 {
		return Issue{}, ErrNoIssue
	}
	listed := cards[i]
	var a trelloCard
	address := trelloAPI + "cards/" + listed.short + "?fields=name,desc,idShort,shortUrl,idBoard,closed"
	if err := c.get(ctx, s, address, maxIssue, func(d *json.Decoder) error { return d.Decode(&a) }); err != nil {
		return Issue{}, err
	}
	// It may have been moved to another board meanwhile.
	if a.Closed || a.IDShort != number || listed.board == "" || a.IDBoard != listed.board {
		return Issue{}, ErrNoIssue
	}
	a.ShortLink = listed.short
	out := a.issue()
	out.CreatedAt = listed.CreatedAt
	out.setText(a.Name, a.Desc)
	return out, nil
}
