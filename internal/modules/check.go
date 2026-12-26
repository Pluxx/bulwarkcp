package modules

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxCommand is the longest command for a console, in bytes.
const MaxCommand = 400

// Characters, if not said otherwise.
const (
	maxBlocks  = 100
	maxRows    = 500 // of a table
	maxColumns = 8
	maxButtons = 10
	maxFields  = 10
	maxOptions = 300
	maxArgs    = 20
	maxLines   = 300
	maxSet     = 20 // fields or variables of a change
	maxCommand = 20 // of a change or a tick
	MaxAsked   = 5  // commands that one answer asks for
	maxConsole = 10 // answers in a request

	maxLabel   = 100
	maxCell    = 300
	maxText    = 4000
	maxFailure = 500
	maxArg     = 2000
	maxURL     = 500
	maxEnv     = 32 << 10  // bytes
	maxNotes   = 256 << 10 // bytes
	maxMemo    = 32 << 10  // bytes
)

var (
	wordPattern    = regexp.MustCompile(`\A[a-z][a-z0-9_]{0,31}\z`)
	envPattern     = regexp.MustCompile(`\A[A-Z][A-Z0-9_]{0,60}\z`)
	fieldPattern   = regexp.MustCompile(`\A[a-z][a-z0-9_]{0,39}\z`)
	tones          = []string{"info", "warning", "danger", "success"}
	failures       = []string{"script", "network", "limit", "refused"}
	errOneAnswer   = errors.New("it must have either blocks, a change, questions for the console or a failure")
	errForeignLink = errors.New("a link must be https and lead to a host of the header")
)

// Check says whether the runner may work with a request.
func (r *Request) Check() error {
	switch {
	case r.Protocol != Version:
		return errors.New("another version of the protocol")
	case !slices.Contains([]string{CallCheck, CallPage, CallAction, CallTick}, r.Call):
		return errors.New("unknown call")
	case r.Call == CallAction && !wordPattern.MatchString(r.Action):
		return errors.New("not the name of an action")
	case len(r.Context.Language) > 8:
		return errors.New("not a language")
	case len(r.Context.Notes) > maxNotes || len(r.Context.Memo) > maxMemo:
		return errors.New("the notes are too long")
	case (r.Call == CallTick) != (r.Context.Clock != nil):
		return errors.New("the time belongs to a tick, and only there")
	case len(r.Context.Console) > maxConsole:
		return errors.New("too many answers of the console")
	}
	if err := checkText(r.Script); err != nil {
		return err
	}
	if err := checkHosts(r.Hosts); err != nil {
		return err
	}
	return checkArgs(r.Args)
}

// Check says whether an answer fits the request and the panel can show it. The runner uses it as well, so that authors learn what is wrong.
func (a *Answer) Check(req *Request) error {
	parts := 0
	for _, there := range []bool{a.Blocks != nil, a.Change != nil, a.Ask != nil, a.Keep != nil, a.Failure != nil} {
		if there {
			parts++
		}
	}
	switch {
	case a.Protocol != Version:
		return errors.New("another version of the protocol")
	case parts > 1:
		return errOneAnswer
	case a.Failure != nil:
		return a.Failure.check()
	case req.Call == CallCheck:
		if parts > 0 {
			return errors.New("nothing was asked")
		}
		return nil
	case a.Ask != nil:
		return a.Ask.check(req.Call)
	case req.Call == CallTick:
		if a.Keep == nil {
			return errors.New("a tick returns nothing but ask or keep")
		}
		return a.Keep.check()
	case a.Keep != nil:
		return errors.New("only a tick can return keep")
	case a.Change != nil:
		if req.Call != CallAction {
			return errors.New("only an action can return a change, and nothing else with it")
		}
		return a.Change.check()
	case len(a.Blocks) == 0:
		return errOneAnswer
	case len(a.Blocks) > maxBlocks:
		return fmt.Errorf("more than %d blocks", maxBlocks)
	}
	for i := range a.Blocks {
		if err := a.Blocks[i].check(req.Hosts); err != nil {
			return fmt.Errorf("block %d: %w", i+1, err)
		}
	}
	return nil
}

func (f *Failure) check() error {
	if !slices.Contains(failures, f.Code) || checkLabel("message", f.Message, maxFailure) != nil {
		return errors.New("a failure without a known code or a sentence")
	}
	return nil
}

func (q *Ask) check(call string) error {
	if len(q.Commands) == 0 {
		return errors.New("ask: no commands")
	}
	if q.Action != "" && (call == CallTick || !wordPattern.MatchString(q.Action)) {
		return errors.New("ask: not the name of an action, or not allowed in a tick")
	}
	if q.Action == "" && len(q.Args) > 0 {
		return errors.New("ask: arguments need an action")
	}
	return errors.Join(checkCommands(q.Commands, MaxAsked), checkArgs(q.Args))
}

func (k *Keep) check() error {
	if k.Memo != nil {
		if err := checkNotes("memo", *k.Memo, maxMemo); err != nil {
			return err
		}
	}
	return checkCommands(k.Commands, maxCommand)
}

// checkCommands makes sure that what people read is what the console gets. Which commands are allowed says the recipe.
func checkCommands(list []string, most int) error {
	if len(list) > most {
		return fmt.Errorf("more than %d commands", most)
	}
	for _, command := range list {
		if command == "" || len(command) > MaxCommand || oneLine(command) != command || strings.Join(strings.Fields(command), " ") != command {
			return fmt.Errorf("commands: %.60q is empty, longer than %d bytes, or has something else than words and single spaces", command, MaxCommand)
		}
	}
	return nil
}

func checkNotes(what, text string, most int) error {
	if len(text) > most || text != "" && !json.Valid([]byte(text)) || !utf8.ValidString(text) {
		return fmt.Errorf("the %s must be JSON of at most %d KB", what, most>>10)
	}
	return nil
}

func (c *Change) check() error {
	if err := checkLabel("title", c.Title, 2*maxLabel); err != nil {
		return err
	}
	if len(c.Lines) > maxLines || len(c.Warnings) > maxLines {
		return fmt.Errorf("more than %d lines or warnings", maxLines)
	}
	for _, line := range slices.Concat(c.Lines, c.Warnings) {
		if err := checkLabel("line", line, maxText); err != nil {
			return err
		}
	}
	if len(c.Fields) > maxSet || len(c.Env) > maxSet {
		return fmt.Errorf("more than %d fields or variables", maxSet)
	}
	for name, value := range c.Fields {
		if !fieldPattern.MatchString(name) || !plain(value) || len(value) > maxArg {
			return fmt.Errorf("fields: %.40q is not allowed", name)
		}
	}
	for name, value := range c.Env {
		if !envPattern.MatchString(name) || !plain(value) || len(value) > maxEnv {
			return fmt.Errorf("env: %.40q is not allowed", name)
		}
	}
	if err := checkNotes("notes", c.Notes, maxNotes); err != nil {
		return err
	}
	return checkCommands(c.Commands, maxCommand)
}

func (b *Block) check(hosts []string) error {
	only := Block{Kind: b.Kind} // what a block of this kind may have; anything else would be lost without a word
	var err error
	switch b.Kind {
	case "heading":
		only.Text = b.Text
		err = checkLabel("text", b.Text, 2*maxLabel)
	case "text":
		only.Text = b.Text
		err = checkLabel("text", b.Text, maxText)
	case "notice":
		only.Text, only.Tone = b.Text, b.Tone
		if !slices.Contains(tones, b.Tone) {
			return errors.New("unknown tone")
		}
		err = checkLabel("text", b.Text, maxText)
	case "table":
		only.Caption, only.Columns, only.Rows, only.Empty = b.Caption, b.Columns, b.Rows, b.Empty
		err = b.checkTable(hosts)
	case "form":
		only.Fields, only.Buttons = b.Fields, b.Buttons
		err = b.checkForm()
	case "buttons":
		only.Buttons = b.Buttons
		if len(b.Buttons) == 0 {
			return errors.New("no buttons")
		}
		err = checkButtons(b.Buttons)
	default:
		return errors.New("unknown kind")
	}
	if err == nil && !b.sameMembers(only) {
		err = fmt.Errorf("%s has members of another kind", b.Kind)
	}
	return err
}

func (b *Block) sameMembers(o Block) bool {
	return b.Text == o.Text && b.Tone == o.Tone && b.Caption == o.Caption && b.Empty == o.Empty &&
		len(b.Columns) == len(o.Columns) && len(b.Rows) == len(o.Rows) && len(b.Fields) == len(o.Fields) && len(b.Buttons) == len(o.Buttons)
}

func (b *Block) checkTable(hosts []string) error {
	if err := errors.Join(checkLabel("caption", b.Caption, 2*maxLabel), checkOptional("empty", b.Empty, maxCell)); err != nil {
		return err
	}
	if len(b.Columns) == 0 || len(b.Columns) > maxColumns || len(b.Rows) > maxRows {
		return fmt.Errorf("a table needs 1 to %d columns and has at most %d rows", maxColumns, maxRows)
	}
	for _, column := range b.Columns {
		if err := checkLabel("column", column, maxLabel); err != nil {
			return err
		}
	}
	for i := range b.Rows {
		if err := b.Rows[i].check(len(b.Columns), hosts); err != nil {
			return fmt.Errorf("row %d: %w", i+1, err)
		}
	}
	return nil
}

func (r *Row) check(columns int, hosts []string) error {
	if len(r.Cells) != columns {
		return fmt.Errorf("%d cells for %d columns", len(r.Cells), columns)
	}
	for i := range r.Cells {
		c := &r.Cells[i]
		if err := errors.Join(checkOptional("text", c.Text, maxCell), checkOptional("note", c.Note, maxCell)); err != nil {
			return err
		}
		if c.Tone != "" && !slices.Contains(tones, c.Tone) {
			return errors.New("unknown tone")
		}
		if c.URL != "" && !linkTo(hosts, c.URL) {
			return errForeignLink
		}
	}
	return checkButtons(r.Buttons)
}

// linkTo is strict: programs that read an address differently must not disagree about where it leads.
func linkTo(hosts []string, text string) bool {
	if len(text) > maxURL || !plain(text) {
		return false
	}
	for _, r := range text {
		if r <= ' ' || r > '~' || r == '\\' {
			return false
		}
	}
	u, err := url.Parse(text)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Opaque == "" && slices.Contains(hosts, u.Host) && u.String() == text
}

func (b *Block) checkForm() error {
	if len(b.Fields) == 0 || len(b.Fields) > maxFields || len(b.Buttons) != 1 {
		return fmt.Errorf("a form needs 1 to %d fields and one button", maxFields)
	}
	if err := checkButtons(b.Buttons); err != nil {
		return err
	}
	names := map[string]bool{}
	for name := range b.Buttons[0].Args {
		names[name] = true
	}
	for i := range b.Fields {
		f := &b.Fields[i]
		if !wordPattern.MatchString(f.Name) || names[f.Name] {
			return fmt.Errorf("the name of field %d is invalid or used twice", i+1)
		}
		names[f.Name] = true
		if err := f.check(); err != nil {
			return fmt.Errorf("field %s: %w", f.Name, err)
		}
	}
	if len(names) > maxArgs {
		return fmt.Errorf("more than %d fields and arguments", maxArgs)
	}
	return nil
}

func (f *Field) check() error {
	if err := checkLabel("label", f.Label, maxLabel); err != nil {
		return err
	}
	if !argument(f.Value) {
		return errors.New("the value is too long or has control characters")
	}
	switch f.Type {
	case "text", "search":
		if len(f.Options) != 0 {
			return errors.New("only a select has options")
		}
		return nil
	case "select":
	default:
		return errors.New("unknown type")
	}
	if len(f.Options) == 0 || len(f.Options) > maxOptions {
		return fmt.Errorf("a select needs 1 to %d options", maxOptions)
	}
	values := make([]string, 0, len(f.Options))
	for _, o := range f.Options {
		if err := checkLabel("option", o.Label, maxLabel); err != nil {
			return err
		}
		if !argument(o.Value) {
			return errors.New("the value of an option is too long or has control characters")
		}
		values = append(values, o.Value)
	}
	if !distinct(values) || !slices.Contains(values, f.Value) {
		return errors.New("the options must differ, and one of them must be the value")
	}
	return nil
}

func checkButtons(list []Button) error {
	if len(list) > maxButtons {
		return fmt.Errorf("more than %d buttons", maxButtons)
	}
	for _, b := range list {
		if err := checkLabel("button", b.Label, maxLabel); err != nil {
			return err
		}
		if !wordPattern.MatchString(b.Action) {
			return fmt.Errorf("button %q: not the name of an action", b.Label)
		}
		if err := checkArgs(b.Args); err != nil {
			return fmt.Errorf("button %q: %w", b.Label, err)
		}
	}
	return nil
}

func checkArgs(args map[string]string) error {
	if len(args) > maxArgs {
		return fmt.Errorf("more than %d arguments", maxArgs)
	}
	for name, value := range args {
		if !wordPattern.MatchString(name) || !argument(value) {
			return fmt.Errorf("the argument %.40q has an invalid name, is too long or has control characters", name)
		}
	}
	return nil
}

func argument(value string) bool { return utf8.RuneCountInString(value) <= maxArg && plain(value) }

// plain is for values that aren't shown and therefore never changed on the way.
func plain(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return false
		}
	}
	return true
}

func checkLabel(what, text string, most int) error {
	if text == "" {
		return fmt.Errorf("%s is empty", what)
	}
	return checkOptional(what, text, most)
}

func checkOptional(what, text string, most int) error {
	if utf8.RuneCountInString(text) > most {
		return fmt.Errorf("%s is longer than %d characters", what, most)
	}
	return nil
}
