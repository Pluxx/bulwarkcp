package modules

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"bulwarkcp/internal/redact"
)

const (
	MaxScript = 256 << 10 // bytes

	maxHosts   = 5
	maxRecipes = 10
)

var (
	namePattern    = regexp.MustCompile(`\A[a-z][a-z0-9-]{1,31}\z`)
	recipePattern  = regexp.MustCompile(`\A[a-z][a-z0-9-]{1,39}\z`) // the same as in package recipes
	versionPattern = regexp.MustCompile(`\A[0-9][0-9A-Za-z.+~-]{0,31}\z`)
	hostPattern    = regexp.MustCompile(`\A([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])\z`)
)

// headerKeys has the most characters for each value.
var headerKeys = map[string]int{
	"bulwarkcp-module": 4, "name": 32, "title": 60, "summary": 200, "version": 32, "author": 80, "recipes": 420, "hosts": 1280, "background": 3,
}

// ParseHeader reads the comments at the start of a script and checks each value. The header ends at the first line that is no comment.
// All keys but background are needed; only the list of hosts may be empty.
func ParseHeader(script string) (Header, error) {
	if err := checkText(script); err != nil {
		return Header{}, err
	}
	values := map[string]string{}
	for line := range strings.Lines(script) {
		line = strings.TrimSuffix(line, "\n")
		if !strings.HasPrefix(line, "#") {
			break
		}
		if err := headerLine(values, line); err != nil {
			return Header{}, err
		}
	}
	return newHeader(values)
}

// checkText refuses what would let a file look different from what it does. The owner may read it before agreeing.
func checkText(script string) error {
	switch {
	case len(script) > MaxScript:
		return fmt.Errorf("the file is larger than %d KB", MaxScript>>10)
	case !utf8.ValidString(script):
		return errors.New("the file is no text in UTF-8")
	}
	for number, line := range slices.Collect(strings.Lines(script)) {
		if redact.Clean(line) != line {
			return fmt.Errorf("line %d has a control character or an invisible one", number+1)
		}
	}
	return nil
}

func headerLine(values map[string]string, line string) error {
	key, value, ok := strings.Cut(strings.TrimPrefix(line, "# "), ":")
	most, known := headerKeys[key]
	_, twice := values[key]
	switch {
	case len(values) == 0 && key != "bulwarkcp-module":
		return errors.New("not a module: the first line must be \"# bulwarkcp-module: 1\"")
	case !ok || !known || !strings.HasPrefix(line, "# "):
		return fmt.Errorf("header: unknown line %.60q", line)
	case twice:
		return fmt.Errorf("header: %s is there twice", key)
	}
	value = strings.TrimSpace(value)
	switch {
	case value == "" && key != "hosts":
		return fmt.Errorf("header: %s is empty", key)
	case utf8.RuneCountInString(value) > most:
		return fmt.Errorf("header: %s is longer than %d characters", key, most)
	case oneLine(value) != value:
		return fmt.Errorf("header: %s has invisible characters", key)
	}
	values[key] = value
	return nil
}

func newHeader(values map[string]string) (Header, error) {
	if len(values) == 0 {
		return Header{}, errors.New("not a module: the first line must be \"# bulwarkcp-module: 1\"")
	}
	for key := range headerKeys {
		if _, ok := values[key]; !ok && key != "background" {
			return Header{}, fmt.Errorf("header: %s is missing", key)
		}
	}
	h := Header{
		Name: values["name"], Title: values["title"], Summary: values["summary"], Version: values["version"], Author: values["author"],
		Recipes: headerList(values["recipes"]), Hosts: headerList(values["hosts"]),
		Background: values["background"] == "yes",
	}
	switch {
	case values["bulwarkcp-module"] != strconv.Itoa(Version):
		return Header{}, fmt.Errorf("this module needs version %q of the interface, this panel has %d", values["bulwarkcp-module"], Version)
	case !namePattern.MatchString(h.Name):
		return Header{}, errors.New("header: name must have 2 to 32 lower-case letters, digits or hyphens, and start with a letter")
	case !versionPattern.MatchString(h.Version):
		return Header{}, errors.New("header: version must look like 1.2.3")
	case !slices.Contains([]string{"", "yes", "no"}, values["background"]):
		return Header{}, errors.New("header: background must be yes or no")
	case len(h.Recipes) == 0 || len(h.Recipes) > maxRecipes || !distinct(h.Recipes):
		return Header{}, fmt.Errorf("header: recipes needs 1 to %d different names", maxRecipes)
	}
	for _, recipe := range h.Recipes {
		if !recipePattern.MatchString(recipe) {
			return Header{}, fmt.Errorf("header: %q is no name of a recipe", recipe)
		}
	}
	if err := checkHosts(h.Hosts); err != nil {
		return Header{}, fmt.Errorf("header: %w", err)
	}
	return h, nil
}

func headerList(value string) []string {
	if value == "" {
		return []string{}
	}
	list := strings.Split(value, ",")
	for i := range list {
		list[i] = strings.TrimSpace(list[i])
	}
	return list
}

func distinct(list []string) bool {
	sorted := slices.Sorted(slices.Values(list))
	return len(slices.Compact(sorted)) == len(list)
}

// checkHosts takes names on the internet only. The unit of the runner closes the way to local addresses in any case.
func checkHosts(hosts []string) error {
	if len(hosts) > maxHosts || !distinct(hosts) {
		return fmt.Errorf("hosts: at most %d different names", maxHosts)
	}
	for _, host := range hosts {
		if len(host) > 253 || !hostPattern.MatchString(host) || localName(host) {
			return fmt.Errorf("hosts: %q is no name on the internet, in lower case and without a port", host)
		}
	}
	return nil
}

func localName(host string) bool {
	last := host[strings.LastIndexByte(host, '.')+1:]
	return slices.Contains([]string{"localhost", "local", "internal", "lan", "home", "arpa"}, last)
}

// oneLine is text without anything invisible or that breaks a line.
func oneLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		return r
	}, redact.Clean(s)))
}
