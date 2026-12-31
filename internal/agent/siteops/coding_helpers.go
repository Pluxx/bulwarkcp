package siteops

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"text/template"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/coding"
	"bulwarkcp/internal/coding/ask"
)

// skillFiles is where agents look for skills: the second is that of Claude Code, the first that of all others.
var skillFiles = []string{".agents/skills/ask-helper/SKILL.md", ".claude/skills/ask-helper/SKILL.md"}

// skillMark tells our file from one of a person.
const skillMark = "<!-- Written by BulwarkCP from the settings of this workspace. Changes here are lost. -->"

//go:embed ask-helper.md.tmpl
var skillText string

var skill = template.Must(template.New("skill").Option("missingkey=error").Parse(skillText))

// WriteHelpers tells the agents of a workspace whom they can ask, or takes it away. root is the home folder.
func WriteHelpers(_ context.Context, root *os.Root, in ops.CodingHelpersSetIn) (struct{}, error) {
	if len(in.Helpers) == 0 {
		return struct{}{}, removeSkills(root)
	}
	text, err := skillFor(in.Helpers)
	if err != nil {
		return struct{}{}, err
	}
	for _, file := range skillFiles { // before the first change
		if own, err := isOwnSkill(root, file); err != nil {
			return struct{}{}, err
		} else if own {
			return struct{}{}, proto.Errorf("conflict", "there is a skill of your own at ~/%s, which stays as it is. Rename its folder in a console, then save again", file)
		}
	}
	for _, file := range skillFiles {
		if err := root.MkdirAll(path.Dir(file), 0o700); err != nil {
			return struct{}{}, err
		}
		if err := replaceFile(root, file, text); err != nil {
			return struct{}{}, err
		}
	}
	return struct{}{}, nil
}

func skillFor(helpers []ops.CodingHelper) (string, error) {
	type line struct{ Name, Tool, When string }
	data := struct {
		Mark, Program string
		Helpers       []line
	}{Mark: skillMark, Program: ask.Program}
	for _, h := range helpers {
		tool, _ := coding.Find(h.Tool)
		data.Helpers = append(data.Helpers, line{h.Name, tool.Name, h.When})
	}
	var b bytes.Buffer
	err := skill.Execute(&b, data)
	return b.String(), err
}

func removeSkills(root *os.Root) error {
	var problems []error
	for _, file := range skillFiles {
		own, err := isOwnSkill(root, file)
		if err != nil || own {
			problems = append(problems, err)
			continue
		}
		problems = append(problems, removeFile(root, file))
		_ = root.Remove(path.Dir(file)) // stays if a person keeps something else in it
	}
	return errors.Join(problems...)
}

// isOwnSkill: anything there that isn't our file, also a link or a folder, belongs to a person.
func isOwnSkill(root *os.Root, file string) (bool, error) {
	st, err := root.Lstat(file)
	if isMissing(err) {
		return false, nil
	}
	if err != nil || !st.Mode().IsRegular() {
		return true, err
	}
	f, _, err := openFile(root, file)
	if err != nil {
		return true, err
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, 64<<10))
	return !strings.Contains(string(text), skillMark), err
}
