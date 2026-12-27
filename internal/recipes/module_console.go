package recipes

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode"

	"bulwarkcp/internal/redact"
)

// ConsoleUse is what a module wants a command for. Each has a list of its own in the recipe.
type ConsoleUse string

const (
	ConsoleRead       ConsoleUse = "read"       // at any time, without asking a person: the command must not change anything
	ConsoleChange     ConsoleUse = "change"     // after a person has seen it
	ConsoleBackground ConsoleUse = "background" // every minute, without asking
)

const maxCommandBytes = 400

// ModuleConsole has patterns for whole commands. They are the only thing between a script, or a player with a clever name, and an app
// that lets its console do everything. So checkCommandPattern is strict.
type ModuleConsole struct {
	Read       []string `yaml:"read"`
	Change     []string `yaml:"change"`
	Background []string `yaml:"background"`

	patterns map[ConsoleUse][]*regexp.Regexp
}

// CheckCommands says whether a module may send these commands to the console of the app.
func (r *Recipe) CheckCommands(use ConsoleUse, commands []string) error {
	if len(commands) == 0 {
		return nil
	}
	if r.Module == nil || r.Module.Console == nil {
		return fmt.Errorf("modules can't use the console of %s", r.Name)
	}
	for _, command := range commands {
		if !r.Module.Console.allows(use, command) {
			return fmt.Errorf("a module may not send %.80q to the console of %s", command, r.Name)
		}
	}
	return nil
}

func (c *ModuleConsole) allows(use ConsoleUse, command string) bool {
	if len(command) > maxCommandBytes || strings.Join(strings.Fields(command), " ") != command ||
		redact.Clean(command) != command { // some letters look like nothing
		return false
	}
	return slices.ContainsFunc(c.patterns[use], func(p *regexp.Regexp) bool { return p.MatchString(command) })
}

func (r *Recipe) checkModuleConsole() error {
	c := r.Module.Console
	if c == nil {
		return nil
	}
	if r.Console == nil || r.Console.Service != r.Module.Service || !r.Console.Stdin { // arguments would be there for every local user to read
		return errors.New("module: the app needs a console in the service of the module that takes its line from stdin")
	}
	c.patterns = map[ConsoleUse][]*regexp.Regexp{}
	for use, list := range map[ConsoleUse][]string{ConsoleRead: c.Read, ConsoleChange: c.Change, ConsoleBackground: c.Background} {
		for _, text := range list {
			if err := checkCommandPattern(text); err != nil {
				return fmt.Errorf("module: console: %s: %q: %w", use, text, err)
			}
			c.patterns[use] = append(c.patterns[use], regexp.MustCompile(`\A(?:`+text+`)\z`))
		}
	}
	return nil
}

// checkCommandPattern takes a pattern only if nothing it matches can leave its place: no line break or control character, no selector
// such as @a, no slash, quote or bracket, a fixed first word, and an end to every repetition.
func checkCommandPattern(text string) error {
	re, err := syntax.Parse(text, syntax.Perl)
	if err != nil {
		return err
	}
	_, err = walkPattern(re, false)
	if err == nil && regexp.MustCompile(`\A(?:`+text+`)\z`).MatchString("") {
		err = errors.New("it matches an empty command")
	}
	return err
}

// walkPattern returns whether the first word is over after re.
func walkPattern(re *syntax.Regexp, past bool) (bool, error) {
	switch re.Op {
	case syntax.OpEmptyMatch:
	case syntax.OpLiteral:
		for _, r := range re.Rune {
			if forbiddenInCommand(r, r) {
				return past, fmt.Errorf("it has %q", r)
			}
			past = past || r == ' '
		}
	case syntax.OpCharClass:
		if !past {
			return past, errors.New("the first word must be fixed")
		}
		for i := 0; i < len(re.Rune); i += 2 {
			if forbiddenInCommand(re.Rune[i], re.Rune[i+1]) {
				return past, errors.New("a set of characters is too wide")
			}
		}
	case syntax.OpConcat, syntax.OpCapture:
		return walkAll(re.Sub, past)
	case syntax.OpAlternate:
		over := true
		for _, sub := range re.Sub {
			one, err := walkPattern(sub, past)
			if err != nil {
				return past, err
			}
			over = over && one
		}
		return over, nil
	case syntax.OpQuest, syntax.OpRepeat:
		if re.Op == syntax.OpRepeat && re.Max < 0 {
			return past, errors.New("a repetition has no end")
		}
		_, err := walkPattern(re.Sub[0], past)
		return past, err // it may be left out
	default: // such as . or *
		return past, fmt.Errorf("%s is not allowed", re.Op)
	}
	return past, nil
}

func walkAll(list []*syntax.Regexp, past bool) (bool, error) {
	for _, sub := range list {
		var err error
		if past, err = walkPattern(sub, past); err != nil {
			return past, err
		}
	}
	return past, nil
}

// plainMarks are all that a command may have besides letters, digits and spaces.
const plainMarks = "_.,:;!?()'+-"

func forbiddenInCommand(from, to rune) bool {
	for r := from; r <= to; r++ {
		if r != ' ' && !strings.ContainsRune(plainMarks, r) && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return true
		}
	}
	return false
}
