package recipes

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"bulwarkcp/internal/redact"
)

const (
	sayText = "{{text}}"
	// MinutesMark stands in a warning for the minutes that are left.
	MinutesMark     = "{minutes}"
	maxAnnouncement = 100 // characters
)

// The consoles of the games read some signs as more than text: a slash or a dash in front starts a command or an option, "@" picks
// players in Minecraft, "§" colors, and quotes and backslashes break the JSON that Palworld's tool builds. So only these pass.
var announcement = regexp.MustCompile(`\A[\p{L}\p{Nd}][\p{L}\p{M}\p{Nd} .,:;!?()'+-]*\z`)

var errAnnouncement = errors.New("use letters, numbers, spaces and .,:;!?()'+- only, start with a letter or a number, and write at most 100 characters")

// CheckWarning takes the text of a warning before a restart, which may hold MinutesMark.
func CheckWarning(text string) error {
	filled := strings.ReplaceAll(text, MinutesMark, "15")
	if utf8.RuneCountInString(text) > maxAnnouncement || !announcement.MatchString(filled) || redact.Clean(filled) != filled {
		return errAnnouncement
	}
	return nil
}

// Warning is the text with the minutes filled in.
func Warning(text string, minutes int) string {
	return strings.ReplaceAll(text, MinutesMark, strconv.Itoa(minutes))
}

// CanAnnounce says whether the app has a command that shows a text to its players.
func (c *Console) CanAnnounce() bool { return c != nil && len(c.Say) > 0 }

// Announce is the command, or the line for its stdin, that shows the text. The text stays one argument; no shell reads it.
func (c *Console) Announce(text string) (command []string, input string, err error) {
	if !c.CanAnnounce() {
		return nil, "", errors.New("the app has no command for messages to its players")
	}
	if err := CheckWarning(text); err != nil {
		return nil, "", err
	}
	say := slices.Clone(c.Say)
	say[len(say)-1] = text
	if c.Stdin {
		return slices.Clone(c.Command), strings.Join(say, " "), nil
	}
	return append(slices.Clone(c.Command), say...), "", nil
}

func (c *Console) checkSay() error {
	if len(c.Say) == 0 {
		return nil
	}
	last := len(c.Say) - 1
	if c.Say[last] != sayText || slices.ContainsFunc(c.Say[:last], func(word string) bool { return word == "" || strings.ContainsAny(word, " {}\n") }) {
		return errors.New(`console: say is the words of a command, followed by "{{text}}"`)
	}
	return nil
}
