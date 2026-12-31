// Package reviewtools is all that a reviewer can do besides thinking: read a copy of a project and hand in its findings, see ADR 049. It speaks
// the Model Context Protocol over standard input and output, because every coding agent knows that, while each has its own idea of "read only".
package reviewtools

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
)

const (
	// Name is that of the server; tools put it before the names of its functions.
	Name = "review"

	// These bound what a run can cost where the agent has no limit of its own. Who goes on calling after them is ended, see Meter.
	maxCalls  = 150
	maxOutput = 3 << 20
	patience  = 5

	maxAnswer   = 48 << 10 // of one call
	maxLine     = 400
	maxMatches  = 200
	maxNames    = 2000
	maxRequest  = 1 << 20
	maxPattern  = 500
	maxFileRead = 2 << 20

	// Packages of others are neither what somebody asks about nor quick to search.
	packages = "node_modules"
)

const limitText = "The limit of this review is reached. Call report now with what you have found."

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type server struct {
	root  *os.Root
	meter Meter
	save  func(findings json.RawMessage) error // nil: a project as it is, without the function report
}

// Serve answers until its input ends. Only save leaves anything behind.
func Serve(from io.Reader, to io.Writer, folder string, meter Meter, save func(findings json.RawMessage) error) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	return (&server{root: root, meter: meter, save: save}).run(from, to)
}

// ServeProject is for agents that were asked by another one, see ADR 053: the folder is no copy, so names that Readable refuses don't exist.
func ServeProject(from io.Reader, to io.Writer, folder string, meter Meter) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	return (&server{root: root, meter: meter}).run(from, to)
}

func (s *server) run(from io.Reader, to io.Writer) error {
	lines := bufio.NewScanner(from)
	lines.Buffer(make([]byte, 64<<10), maxRequest)
	out := json.NewEncoder(to)
	out.SetEscapeHTML(false)
	for lines.Scan() {
		var r request
		if json.Unmarshal(lines.Bytes(), &r) != nil || len(r.ID) == 0 { // a notification
			continue
		}
		answer := map[string]any{"jsonrpc": "2.0", "id": r.ID}
		if result, ok := s.answer(r); ok {
			answer["result"] = result
		} else {
			answer["error"] = map[string]any{"code": -32601, "message": "method not found"}
		}
		if err := out.Encode(answer); err != nil {
			return err
		}
	}
	if err := lines.Err(); err != nil { // such as a line that is too long: the tool may start another process and go on
		_, countErr := s.meter.call()
		return errors.Join(err, countErr)
	}
	return nil
}

func (s *server) answer(r request) (result any, ok bool) {
	switch r.Method {
	case "initialize":
		var in struct {
			Version string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(r.Params, &in)
		if !slices.Contains([]string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"}, in.Version) {
			in.Version = "2025-11-25"
		}
		return map[string]any{
			"protocolVersion": in.Version, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": Name, "version": "1"},
		}, true
	case "ping":
		return map[string]any{}, true
	case "tools/list":
		if s.save == nil {
			return map[string]any{"tools": tools[:len(tools)-1]}, true
		}
		return map[string]any{"tools": tools}, true
	case "tools/call":
		var in struct {
			Name string          `json:"name"`
			With json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(r.Params, &in) != nil {
			return said("The call can't be read.", true), true
		}
		text, err := s.call(in.Name, in.With)
		if err != nil {
			return said(err.Error(), true), true
		}
		return said(text, false), true
	}
	return nil, false
}

func said(text string, failed bool) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": failed}
}

func (s *server) call(name string, with json.RawMessage) (string, error) {
	if len(with) == 0 {
		with = json.RawMessage("{}")
	}
	beyond, err := s.meter.call()
	if err != nil {
		return "", fmt.Errorf("count the calls: %w", err)
	}
	if name == "report" && s.save != nil && beyond <= patience {
		return s.report(with)
	}
	if beyond > 0 && s.save == nil {
		return "", errors.New("The limit is reached. Answer now with what you know.") //nolint:staticcheck // for the model
	}
	if beyond > 0 {
		return "", errors.New(limitText) //nolint:staticcheck // for the model
	}
	do, ok := map[string]func(json.RawMessage) (string, error){"list_files": s.list, "read_file": s.read, "search": s.search}[name]
	if !ok {
		return "", errors.New("There is no such function.") //nolint:staticcheck // for the model
	}
	text, err := do(with)
	return text, errors.Join(err, s.meter.gave(len(text)))
}

func (s *server) report(with json.RawMessage) (string, error) {
	var in struct {
		Findings json.RawMessage `json:"findings"`
	}
	var list []any
	if json.Unmarshal(with, &in) != nil || json.Unmarshal(in.Findings, &list) != nil || list == nil {
		return "", errors.New("findings has to be a list, which may be empty") // null isn't "nothing found"
	}
	if err := s.save(in.Findings); err != nil {
		return "", err
	}
	return "Saved. The review is done.", nil
}

// inside makes a clean path for os.Root, which refuses links that lead out.
func inside(name string) string {
	return strings.TrimPrefix(path.Clean("/"+strings.TrimPrefix(name, "./")), "/")
}

func (s *server) walk(folder string, each func(name string, size int64) error) error {
	if folder = inside(folder); folder == "" {
		folder = "."
	}
	if s.save == nil && !s.shown(folder) {
		return errors.New("This folder isn't there, or it isn't shown to other agents because of its name.") //nolint:staticcheck // for the model
	}
	return fs.WalkDir(s.root.FS(), folder, func(name string, d fs.DirEntry, err error) error {
		if err != nil && name == folder {
			return errors.New("This folder can't be read.") //nolint:staticcheck // for the model
		}
		if err != nil { // a closed folder, or one that a build just deleted
			return fs.SkipDir
		}
		if s.save == nil && name != "." && (!Readable(name) || d.Name() == packages) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return nil //nolint:nilerr // deleted meanwhile
		}
		return each(name, st.Size())
	})
}

func (s *server) list(with json.RawMessage) (string, error) {
	var in struct {
		Folder string `json:"folder"`
	}
	if err := json.Unmarshal(with, &in); err != nil {
		return "", err
	}
	var out strings.Builder
	n := 0
	err := s.walk(in.Folder, func(name string, size int64) error {
		if n++; n > maxNames || out.Len() > maxAnswer {
			out.WriteString("… and more. Name a folder to see less.\n")
			return fs.SkipAll
		}
		fmt.Fprintf(&out, "%s (%d bytes)\n", name, size)
		return nil
	})
	return out.String(), err
}

func (s *server) open(name string) ([]byte, error) {
	name = inside(name)
	if s.save == nil && !s.shown(name) {
		return nil, errors.New("This file isn't there, or it isn't shown to other agents because of its name.") //nolint:staticcheck // for the model
	}
	f, err := s.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) // or a pipe would wait for a writer
	if err != nil {
		return nil, errors.New("This file isn't there.") //nolint:staticcheck // for the model
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("This is no file.") //nolint:staticcheck // for the model
	}
	return io.ReadAll(io.LimitReader(f, maxFileRead))
}

// shown also refuses other names for a hidden file, which links in the project give.
func (s *server) shown(name string) bool {
	top, err := filepath.EvalSymlinks(s.root.Name())
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(filepath.Join(top, name))
	if err != nil {
		return false
	}
	below, err := filepath.Rel(top, real)
	return err == nil && Readable(name) && Readable(below)
}

func (s *server) read(with json.RawMessage) (string, error) {
	var in struct {
		Path  string `json:"path"`
		From  int    `json:"from_line"`
		Lines int    `json:"lines"`
	}
	if err := json.Unmarshal(with, &in); err != nil {
		return "", err
	}
	text, err := s.open(in.Path)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	number := 0
	for line := range bytes.Lines(text) {
		if number++; number < in.From {
			continue
		}
		if in.Lines > 0 && number >= max(in.From, 1)+in.Lines {
			break
		}
		if out.Len() > maxAnswer {
			fmt.Fprintf(&out, "… cut here. Go on with from_line %d.\n", number)
			break
		}
		fmt.Fprintf(&out, "%d\t%s\n", number, cut(line, 4000))
	}
	return out.String(), nil
}

func cut(line []byte, most int) string {
	line = bytes.TrimRight(line, "\r\n")
	if len(line) <= most {
		return strings.ToValidUTF8(string(line), "")
	}
	for most > 0 && !utf8.RuneStart(line[most]) {
		most--
	}
	return strings.ToValidUTF8(string(line[:most]), "") + "…"
}

func (s *server) search(with json.RawMessage) (string, error) {
	var in struct {
		Pattern string `json:"pattern"`
		Folder  string `json:"folder"`
	}
	if err := json.Unmarshal(with, &in); err != nil {
		return "", err
	}
	if in.Pattern == "" || len(in.Pattern) > maxPattern {
		return "", errors.New("The pattern is empty or too long.") //nolint:staticcheck // for the model
	}
	wanted, err := regexp.Compile(in.Pattern)
	if err != nil {
		wanted = regexp.MustCompile(regexp.QuoteMeta(in.Pattern))
	}
	var out strings.Builder
	n := 0
	err = s.walk(in.Folder, func(name string, _ int64) error {
		text, err := s.open(name)
		if err != nil {
			return nil //nolint:nilerr // the others can still be searched
		}
		number := 0
		for line := range bytes.Lines(text) {
			if number++; !wanted.Match(line) {
				continue
			}
			if n++; n > maxMatches || out.Len() > maxAnswer {
				out.WriteString("… and more. Search for something narrower.\n")
				return fs.SkipAll
			}
			fmt.Fprintf(&out, "%s:%d: %s\n", name, number, cut(line, maxLine))
		}
		return nil
	})
	if err == nil && n == 0 {
		return "Nothing found.", nil
	}
	return out.String(), err
}

func function(name, does string, required []string, fields map[string]any) map[string]any {
	return map[string]any{
		"name": name, "description": does,
		"inputSchema": map[string]any{"type": "object", "properties": fields, "required": required, "additionalProperties": false},
		"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false, "idempotentHint": true},
	}
}

func field(kind, says string) map[string]any {
	return map[string]any{"type": kind, "description": says}
}

var tools = []any{
	function("list_files", "Names and sizes of the files, also in the folders below.", []string{}, map[string]any{"folder": field("string", "Empty: everything")}),
	function("read_file", "A text file with line numbers.", []string{"path"}, map[string]any{
		"path": field("string", "For example changes.txt or src/main.go"), "from_line": field("integer", "First line, from 1"), "lines": field("integer", "How many; 0: all"),
	}),
	function("search", "Lines that match a regular expression.", []string{"pattern"}, map[string]any{"pattern": field("string", "RE2 syntax, one line at a time"), "folder": field("string", "Empty: everything")}),
	function("report", "Hand in the findings. Call it once, at the end, also when there are none.", []string{"findings"}, map[string]any{
		"findings": map[string]any{"type": "array", "items": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"file", "line", "severity", "problem"},
			"properties": map[string]any{
				"file": field("string", "Path below src/"), "line": field("integer", "0 if there is none"),
				"severity": map[string]any{"type": "string", "enum": []string{"serious", "medium", "small"}}, "problem": field("string", "One to three plain sentences"),
			},
		}},
	}),
}
