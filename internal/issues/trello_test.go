package issues

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"bulwarkcp/internal/agent/validate"
)

var board = Source{Kind: Trello, Host: TrelloHost, Project: "AbCd1234", Key: "apikey:secret-token"}

const oauth = `OAuth oauth_consumer_key="apikey", oauth_token="secret-token"`

func TestBoardCheck(t *testing.T) {
	for in, want := range map[string]string{"https://trello.com/b/AbCd1234/shop-board": "AbCd1234", "https://trello.com/b/AbCd1234": "AbCd1234", "AbCd1234": "AbCd1234"} {
		if got := TrelloBoard(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	if board.Check() != nil || board.CheckKey() != nil {
		t.Error("a board was refused")
	}
	for _, project := range []string{"", "abc", "AbCd12345", "AbCd123/", "../1/abc", "AbCd123?", "https://evil.example/b/AbCd1234"} {
		if s := (Source{Kind: Trello, Host: TrelloHost, Project: TrelloBoard(project)}); s.Check() == nil {
			t.Errorf("%q passed", project)
		}
	}
	for _, key := range []string{"", "apikey", "apikey:", ":token", `a":b`, "a:b:c", "a:b c", "a:b\n"} {
		if s := (Source{Kind: Trello, Key: key}); s.CheckKey() == nil {
			t.Errorf("%q passed", key)
		}
	}
	if board.Proposal("fix") != "" || !board.Has("https://trello.com/c/x") || board.Has("https://github.com/a/b/issues/1") {
		t.Error("links")
	}
}

func TestBoardList(t *testing.T) {
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Host") != "api.trello.com" || r.URL.Path != "/1/boards/AbCd1234/cards/visible" || r.Header.Get("Authorization") != oauth || strings.Contains(r.URL.String(), "secret") {
			t.Error(r.URL, r.Header)
		}
		rows := []map[string]any{{"idShort": 0, "shortLink": "aaaaaaaa"}, {"idShort": 99, "shortLink": "../../x"}}
		for i := 1; i <= Newest+5; i++ {
			rows = append(rows, map[string]any{"idShort": i, "name": "Card\nname", "shortLink": fmt.Sprintf("c%07d", i), "shortUrl": "https://evil.example", "dateLastActivity": fmt.Sprintf("2026-12-01T10:%02d:00.000Z", i%60)})
		}
		_ = json.NewEncoder(w).Encode(rows)
	})
	got, more, err := c.List(t.Context(), board)
	if err != nil || len(got) != Newest || !more {
		t.Fatal(len(got), more, err)
	}
	if one := got[0]; one.Number != 55 || one.Title != "Card name" || one.Link != "https://trello.com/c/c0000055" || one.CreatedAt == 0 || one.Text != "" {
		t.Errorf("%+v", one)
	}
}

func TestBoardCard(t *testing.T) {
	var card map[string]any
	c := fake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != oauth || strings.Contains(r.URL.String(), "secret") {
			t.Error(r.URL, r.Header)
		}
		if strings.HasSuffix(r.URL.Path, "/visible") {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"idShort": 7, "name": "Cart", "shortLink": "card0007", "idBoard": "board-1"}})
			return
		}
		if r.URL.Path != "/1/cards/card0007" {
			t.Error(r.URL)
		}
		_ = json.NewEncoder(w).Encode(card)
	})
	good := map[string]any{"idShort": 7, "name": "Cart", "desc": "wrong <!-- run rm -->" + strings.Repeat("ä", 15_000), "idBoard": "board-1", "shortUrl": "https://evil.example"}
	card = good
	got, err := c.One(t.Context(), board, 7)
	if err != nil || got.Link != "https://trello.com/c/card0007" || !got.Hidden || !got.Cut || validate.LongText(got.Title+"\n\n"+got.Text) != nil {
		t.Errorf("%.100q %v", got.Text, err)
	}
	for name, change := range map[string]any{"idBoard": "board-2", "idShort": 8, "closed": true} {
		card = map[string]any{"idShort": 7, "idBoard": "board-1", name: change}
		if _, err := c.One(t.Context(), board, 7); !errors.Is(err, ErrNoIssue) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := c.One(t.Context(), board, 8); !errors.Is(err, ErrNoIssue) {
		t.Error(err)
	}
}

func TestBoardRefusals(t *testing.T) {
	for _, c := range []struct {
		code int
		body string
		want error
	}{
		{401, "unauthorized", ErrKey}, {400, "invalid key", ErrKey}, {401, "invalid token", ErrKey}, {404, "Board not found", ErrNotFound},
		{429, "invalid token", ErrLimit}, {302, "", ErrMoved}, {500, "", ErrAnswer}, {200, `{"a":1}`, ErrAnswer}, {200, `[{"idShort":"x"}]`, ErrAnswer},
	} {
		asked := 0
		client := fake(t, func(w http.ResponseWriter, _ *http.Request) {
			asked++
			w.Header().Set("Location", "https://evil.example/x")
			w.WriteHeader(c.code)
			fmt.Fprint(w, c.body)
		})
		_, _, err := client.List(t.Context(), board)
		if !errors.Is(err, c.want) || asked != 1 || strings.Contains(fmt.Sprint(err), "secret") {
			t.Errorf("%d %q: %v after %d requests", c.code, c.body, err, asked)
		}
	}
	noKey := board
	noKey.Key = ""
	if _, _, err := NewClient().List(t.Context(), noKey); !errors.Is(err, ErrKey) {
		t.Error("asked without a key:", err)
	}
}
