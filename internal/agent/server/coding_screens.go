package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/siteops"
)

const (
	escape     = '\x1b'
	maxScreens = proto.MaxFrame * 3 / 4 // of one answer, as JSON
)

// CodingScreens leaves out what doesn't fit into the answer. The workspace wrote the text and may have put anything there.
func (a *Agent) CodingScreens(_ context.Context, _ ops.CodingScreensIn) (out ops.CodingScreensOut, err error) {
	out.Screens = []ops.CodingScreen{}
	consoles, err := awakeConsoles()
	if err != nil {
		return out, err
	}
	room := maxScreens
	for _, c := range consoles {
		screen, ok := readScreen(siteops.WorkspaceDir(c.Workspace)+"/home", c.ID)
		if !ok {
			continue
		}
		data, err := json.Marshal(screen)
		if err != nil {
			return out, err
		}
		if len(data) <= room {
			room -= len(data)
			out.Screens = append(out.Screens, screen)
		}
	}
	return out, nil
}

func readScreen(home string, id int64) (screen ops.CodingScreen, ok bool) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return screen, false
	}
	defer root.Close()
	name := fmt.Sprintf("%s/%d.screen", notesFolder, id)
	st, err := root.Lstat(name)
	if err != nil {
		return screen, false
	}
	text := strings.Map(func(r rune) rune {
		if r != '\n' && r != escape && unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(string(readEnd(root, name)), ""))
	return ops.CodingScreen{ID: id, At: st.ModTime().Unix(), Text: text}, text != ""
}
