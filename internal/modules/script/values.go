package script

import (
	"errors"
	"fmt"

	"go.starlark.net/lib/json"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"

	"bulwarkcp/internal/modules"
)

// built is a part of an answer. A script can only pass it on.
type built[T any] struct {
	name  string
	value T
}

func (b built[T]) String() string        { return "<" + b.name + ">" }
func (b built[T]) Type() string          { return b.name }
func (b built[T]) Freeze()               {}
func (b built[T]) Truth() starlark.Bool  { return true }
func (b built[T]) Hash() (uint32, error) { return 0, errors.New(b.name + " can't be a key") }

// builtins are all names that a script has besides those of the language.
func builtins(web *fetcher) starlark.StringDict {
	names := starlark.StringDict{
		"http_get": starlark.NewBuiltin("http_get", web.get),
		"json": &starlarkstruct.Module{Name: "json", Members: starlark.StringDict{
			"encode": json.Module.Members["encode"],
			"decode": starlark.NewBuiltin("json.decode", decodeText),
		}},
	}
	for name, f := range map[string]func(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error){
		"refuse":  refuse,
		"heading": heading, "text": text, "notice": notice,
		"table": table, "row": row, "cell": cell,
		"form": form, "field": field, "buttons": buttons, "button": button,
		"change": change, "ask": ask, "keep": keep,
	} {
		names[name] = starlark.NewBuiltin(name, func(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
			return f(args, kwargs)
		})
	}
	names.Freeze()
	return names
}

// refuse(text) ends the call with a sentence for people.
func refuse(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var text string
	if err := starlark.UnpackArgs("refuse", args, kwargs, "text", &text); err != nil {
		return nil, err
	}
	return nil, &modules.Failure{Code: "refused", Message: text}
}

func block(b modules.Block) (starlark.Value, error) {
	return built[modules.Block]{b.Kind, b}, nil
}

func heading(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	b := modules.Block{Kind: "heading"}
	if err := starlark.UnpackArgs("heading", args, kwargs, "text", &b.Text); err != nil {
		return nil, err
	}
	return block(b)
}

func text(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	b := modules.Block{Kind: "text"}
	if err := starlark.UnpackArgs("text", args, kwargs, "text", &b.Text); err != nil {
		return nil, err
	}
	return block(b)
}

func notice(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	b := modules.Block{Kind: "notice", Tone: "info"}
	if err := starlark.UnpackArgs("notice", args, kwargs, "text", &b.Text, "tone?", &b.Tone); err != nil {
		return nil, err
	}
	return block(b)
}

// table(caption, columns, rows, empty="")
func table(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	b := modules.Block{Kind: "table"}
	var columns, rows starlark.Iterable
	err := starlark.UnpackArgs("table", args, kwargs, "caption", &b.Caption, "columns", &columns, "rows", &rows, "empty?", &b.Empty)
	if err != nil {
		return nil, err
	}
	if b.Columns, err = stringsOf("columns", columns); err != nil {
		return nil, err
	}
	if b.Rows, err = parts[modules.Row]("rows", "row", rows); err != nil {
		return nil, err
	}
	return block(b)
}

// row(cells, buttons=[]): a cell may be a plain string.
func row(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var cells, list starlark.Iterable
	if err := starlark.UnpackArgs("row", args, kwargs, "cells", &cells, "buttons?", &list); err != nil {
		return nil, err
	}
	r := modules.Row{Cells: []modules.Cell{}}
	for v := range elements(cells) {
		switch v := v.(type) {
		case starlark.String:
			r.Cells = append(r.Cells, modules.Cell{Text: string(v)})
		case built[modules.Cell]:
			r.Cells = append(r.Cells, v.value)
		default:
			return nil, fmt.Errorf("cells: got %s, want cell or string", v.Type())
		}
	}
	var err error
	if r.Buttons, err = parts[modules.Button]("buttons", "button", list); err != nil {
		return nil, err
	}
	return built[modules.Row]{"row", r}, nil
}

func cell(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var c modules.Cell
	if err := starlark.UnpackArgs("cell", args, kwargs, "text", &c.Text, "note?", &c.Note, "url?", &c.URL, "tone?", &c.Tone); err != nil {
		return nil, err
	}
	return built[modules.Cell]{"cell", c}, nil
}

// form(fields, button)
func form(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var fields starlark.Iterable
	var submit starlark.Value
	if err := starlark.UnpackArgs("form", args, kwargs, "fields", &fields, "button", &submit); err != nil {
		return nil, err
	}
	b := modules.Block{Kind: "form"}
	var err error
	if b.Fields, err = parts[modules.Field]("fields", "field", fields); err != nil {
		return nil, err
	}
	if b.Buttons, err = parts[modules.Button]("button", "button", starlark.Tuple{submit}); err != nil {
		return nil, err
	}
	return block(b)
}

// field(name, label, type="text", value="", options=[]): an option is a pair of value and label.
func field(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	f := modules.Field{Type: "text"}
	var options starlark.Iterable
	err := starlark.UnpackArgs("field", args, kwargs, "name", &f.Name, "label", &f.Label, "type?", &f.Type, "value?", &f.Value, "options?", &options)
	if err != nil {
		return nil, err
	}
	for v := range elements(options) {
		pair, ok := v.(starlark.Tuple)
		if !ok || len(pair) != 2 {
			return nil, errors.New("options: want pairs of value and label")
		}
		value, isText := starlark.AsString(pair[0])
		label, isLabel := starlark.AsString(pair[1])
		if !isText || !isLabel {
			return nil, errors.New("options: want pairs of strings")
		}
		f.Options = append(f.Options, modules.Option{Value: value, Label: label})
	}
	return built[modules.Field]{"field", f}, nil
}

func buttons(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var list starlark.Iterable
	if err := starlark.UnpackArgs("buttons", args, kwargs, "buttons", &list); err != nil {
		return nil, err
	}
	b := modules.Block{Kind: "buttons"}
	var err error
	if b.Buttons, err = parts[modules.Button]("buttons", "button", list); err != nil {
		return nil, err
	}
	return block(b)
}

// button(label, action, args={}, primary=False, danger=False)
func button(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var b modules.Button
	var values *starlark.Dict
	err := starlark.UnpackArgs("button", args, kwargs, "label", &b.Label, "action", &b.Action, "args?", &values, "primary?", &b.Primary, "danger?", &b.Danger)
	if err != nil {
		return nil, err
	}
	if b.Args, err = stringMap("args", values); err != nil {
		return nil, err
	}
	return built[modules.Button]{"button", b}, nil
}

// change(title, lines=[], warnings=[], fields={}, env={}, notes="", commands=[], background=None)
func change(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	c := modules.Change{}
	var lines, warnings, commands starlark.Iterable
	var background starlark.Value = starlark.None
	var fields, env *starlark.Dict
	err := starlark.UnpackArgs("change", args, kwargs, "title", &c.Title, "lines?", &lines, "warnings?", &warnings,
		"fields?", &fields, "env?", &env, "notes?", &c.Notes, "commands?", &commands, "background?", &background)
	if err != nil {
		return nil, err
	}
	if c.Lines, err = stringsOf("lines", lines); err != nil {
		return nil, err
	}
	if c.Warnings, err = stringsOf("warnings", warnings); err != nil {
		return nil, err
	}
	if c.Fields, err = stringMap("fields", fields); err != nil {
		return nil, err
	}
	if c.Env, err = stringMap("env", env); err != nil {
		return nil, err
	}
	if c.Commands, err = stringsOf("commands", commands); err != nil {
		return nil, err
	}
	switch v := background.(type) {
	case starlark.NoneType:
	case starlark.Bool:
		c.Background = new(bool(v))
	default:
		return nil, fmt.Errorf("background: got %s, want True, False or None", v.Type())
	}
	return built[modules.Change]{"change", c}, nil
}

// ask(commands, action="", args={}): without an action, the same call comes again.
func ask(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var q modules.Ask
	var commands starlark.Iterable
	var values *starlark.Dict
	err := starlark.UnpackArgs("ask", args, kwargs, "commands", &commands, "action?", &q.Action, "args?", &values)
	if err != nil {
		return nil, err
	}
	if q.Commands, err = stringsOf("commands", commands); err != nil {
		return nil, err
	}
	if q.Args, err = stringMap("args", values); err != nil {
		return nil, err
	}
	return built[modules.Ask]{"ask", q}, nil
}

// keep(memo=None, commands=[]) is what a tick returns. None leaves the memo as it is.
func keep(args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var k modules.Keep
	var commands starlark.Iterable
	var memo starlark.Value = starlark.None
	err := starlark.UnpackArgs("keep", args, kwargs, "memo?", &memo, "commands?", &commands)
	if err != nil {
		return nil, err
	}
	if k.Commands, err = stringsOf("commands", commands); err != nil {
		return nil, err
	}
	switch v := memo.(type) {
	case starlark.NoneType:
	case starlark.String:
		k.Memo = new(string(v))
	default:
		return nil, fmt.Errorf("memo: got %s, want a string or None", v.Type())
	}
	return built[modules.Keep]{"keep", k}, nil
}

// toAnswer takes what page, action or tick has returned. Which of them fits is checked with everything else.
func toAnswer(call string, result starlark.Value) (modules.Answer, error) {
	switch v := result.(type) {
	case built[modules.Change]:
		return modules.Answer{Change: &v.value}, nil
	case built[modules.Ask]:
		return modules.Answer{Ask: &v.value}, nil
	case built[modules.Keep]:
		return modules.Answer{Keep: &v.value}, nil
	case starlark.NoneType:
		if call == modules.CallTick { // nothing to do
			return modules.Answer{Keep: &modules.Keep{}}, nil
		}
	}
	list, ok := result.(starlark.Iterable)
	if !ok {
		return modules.Answer{}, fmt.Errorf("the function returned %s, want a list of blocks or a change", result.Type())
	}
	var blocks []modules.Block
	for v := range elements(list) {
		b, ok := v.(built[modules.Block])
		if !ok {
			return modules.Answer{}, fmt.Errorf("the function returned a list with %s, want blocks", v.Type())
		}
		blocks = append(blocks, b.value)
	}
	return modules.Answer{Blocks: blocks}, nil
}

// elements also takes an argument that was left out.
func elements(list starlark.Iterable) func(yield func(starlark.Value) bool) {
	if list == nil {
		return func(func(starlark.Value) bool) {}
	}
	return starlark.Elements(list)
}

func parts[T any](what, want string, list starlark.Iterable) ([]T, error) {
	out := []T{}
	for v := range elements(list) {
		part, ok := v.(built[T])
		if !ok {
			return nil, fmt.Errorf("%s: got %s, want %s", what, v.Type(), want)
		}
		out = append(out, part.value)
	}
	return out, nil
}

func stringsOf(what string, list starlark.Iterable) ([]string, error) {
	out := []string{}
	for v := range elements(list) {
		s, ok := starlark.AsString(v)
		if !ok {
			return nil, fmt.Errorf("%s: got %s, want string", what, v.Type())
		}
		out = append(out, s)
	}
	return out, nil
}

func stringMap(what string, d *starlark.Dict) (map[string]string, error) {
	out := map[string]string{}
	if d == nil {
		return out, nil
	}
	for _, item := range d.Items() {
		key, isKey := starlark.AsString(item[0])
		value, isValue := starlark.AsString(item[1])
		if !isKey || !isValue {
			return nil, fmt.Errorf("%s: names and values must be strings", what)
		}
		out[key] = value
	}
	return out, nil
}

// contextValue is ctx: ctx.language, ctx.fields["version"] and so on.
func contextValue(c modules.Context) starlark.Value {
	members := starlark.StringDict{
		"language": starlark.String(c.Language), "stack": starlark.String(c.Stack), "recipe": starlark.String(c.Recipe),
		"running": starlark.Bool(c.Running), "fields": stringDict(c.Fields), "notes": starlark.String(c.Notes),
		"background": starlark.Bool(c.Background), "memo": starlark.String(c.Memo), "console": consoleValue(c.Console),
	}
	if c.Clock != nil {
		members["now"], members["today"], members["zone"] = starlark.MakeInt64(c.Clock.Now), starlark.String(c.Clock.Today), starlark.String(c.Clock.Zone)
	}
	ctx := starlarkstruct.FromStringDict(starlark.String("ctx"), members)
	ctx.Freeze()
	return ctx
}

func consoleValue(answers []modules.Console) starlark.Value {
	list := make([]starlark.Value, 0, len(answers))
	for _, a := range answers {
		lines := make([]starlark.Value, 0, len(a.Lines))
		for _, line := range a.Lines {
			lines = append(lines, starlark.String(line))
		}
		list = append(list, starlarkstruct.FromStringDict(starlark.String("answer"), starlark.StringDict{
			"command": starlark.String(a.Command), "lines": starlark.NewList(lines), "ok": starlark.Bool(a.OK),
		}))
	}
	return starlark.NewList(list)
}

func stringDict(m map[string]string) *starlark.Dict {
	d := starlark.NewDict(len(m))
	names := make(starlark.StringDict, len(m)) // for the same order each time
	for name, value := range m {
		names[name] = starlark.String(value)
	}
	for _, name := range names.Keys() {
		_ = d.SetKey(starlark.String(name), names[name]) // a string is always hashable
	}
	return d
}
