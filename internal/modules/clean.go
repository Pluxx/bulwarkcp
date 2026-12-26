package modules

import (
	"strings"
	"unicode/utf8"

	"bulwarkcp/internal/redact"
)

// Tidy is for the runner: it cleans texts for people and cuts them to what a page has room for, because names and descriptions from
// elsewhere can be anything. Values that come back or are set stay as they are.
func (a *Answer) Tidy() {
	a.clean()
	a.eachText(func(text *string, most int, _ bool) { *text = clip(*text, most) })
}

// clean takes everything invisible out of the texts for people and fills in empty lists, which the API needs.
func (a *Answer) clean() {
	a.eachText(func(text *string, _ int, lines bool) {
		if lines {
			*text = strings.TrimSpace(redact.Clean(*text))
		} else {
			*text = oneLine(*text)
		}
	})
	for i := range a.Blocks {
		fillButtons(a.Blocks[i].Buttons)
		for j := range a.Blocks[i].Rows {
			row := &a.Blocks[i].Rows[j]
			row.Cells, row.Buttons = filled(row.Cells), filled(row.Buttons)
			fillButtons(row.Buttons)
		}
	}
	if c := a.Change; c != nil {
		c.Lines, c.Warnings = filled(c.Lines), filled(c.Warnings)
		c.Fields, c.Env = filledMap(c.Fields), filledMap(c.Env)
	}
}

// eachText visits all texts for people, with the most characters and whether they may have more than one line.
func (a *Answer) eachText(visit func(text *string, most int, lines bool)) {
	for i := range a.Blocks {
		a.Blocks[i].eachText(visit)
	}
	if c := a.Change; c != nil {
		visit(&c.Title, 2*maxLabel, false)
		for i := range c.Lines {
			visit(&c.Lines[i], maxText, false)
		}
		for i := range c.Warnings {
			visit(&c.Warnings[i], maxText, false)
		}
	}
	if a.Failure != nil {
		visit(&a.Failure.Message, maxFailure, false)
	}
}

func (b *Block) eachText(visit func(text *string, most int, lines bool)) {
	if b.Kind == "heading" {
		visit(&b.Text, 2*maxLabel, false)
	} else {
		visit(&b.Text, maxText, true)
	}
	visit(&b.Caption, 2*maxLabel, false)
	visit(&b.Empty, maxCell, false)
	for i := range b.Columns {
		visit(&b.Columns[i], maxLabel, false)
	}
	for i := range b.Rows {
		for j := range b.Rows[i].Cells {
			visit(&b.Rows[i].Cells[j].Text, maxCell, false)
			visit(&b.Rows[i].Cells[j].Note, maxCell, false)
		}
		for j := range b.Rows[i].Buttons {
			visit(&b.Rows[i].Buttons[j].Label, maxLabel, false)
		}
	}
	for i := range b.Fields {
		visit(&b.Fields[i].Label, maxLabel, false)
		for j := range b.Fields[i].Options {
			visit(&b.Fields[i].Options[j].Label, maxLabel, false)
		}
	}
	for i := range b.Buttons {
		visit(&b.Buttons[i].Label, maxLabel, false)
	}
}

// clip never cuts a character in half.
func clip(text string, most int) string {
	if len(text) <= most || utf8.RuneCountInString(text) <= most {
		return text
	}
	return string([]rune(text)[:most-1]) + "…"
}

func fillButtons(list []Button) {
	for i := range list {
		list[i].Args = filledMap(list[i].Args)
	}
}

func filled[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

func filledMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
