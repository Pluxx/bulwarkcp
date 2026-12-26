// Package modules is the contract between the panel and the scripts that extend it, see ADR 032. The panel reads headers, asks the runner
// and checks its answers here; package script runs the scripts, in a process of its own.
package modules

// Version of the contract, "bulwarkcp-module" in the header of a script.
const Version = 1

// RunnerName is the runner's name in units and sockets, which look like those of a pack.
const RunnerName = "script"

const (
	CallCheck  = "check"
	CallPage   = "page"
	CallAction = "action"
	CallTick   = "tick" // once a minute, only for scripts with "background: yes"
)

// Header is what a script says about itself in its first lines. Reading it runs nothing.
type Header struct {
	Name    string   `json:"name"`
	Title   string   `json:"title"`
	Summary string   `json:"summary"`
	Version string   `json:"version"`
	Author  string   `json:"author"`
	Recipes []string `json:"recipes"`
	Hosts   []string `json:"hosts"`
	// Background: the script has a tick, which runs once a minute for the stacks where a change has switched it on.
	Background bool `json:"background"`
}

// Request is the one line that the runner gets. Hosts come from the header that the owner agreed to, never from the script while it runs.
type Request struct {
	Protocol int               `json:"protocol"`
	Call     string            `json:"call"`
	Script   string            `json:"script"`
	Hosts    []string          `json:"hosts"`
	Context  Context           `json:"context"`
	Action   string            `json:"action,omitempty"`
	Args     map[string]string `json:"args,omitempty"`
	// Background says to CallCheck that the header promises a tick.
	Background bool `json:"background,omitempty"`
}

// Context is ctx in the script. Fields has no passwords. Console and Memo hold what strangers wrote, such as the names of players.
type Context struct {
	Language string            `json:"language"`
	Stack    string            `json:"stack"`
	Recipe   string            `json:"recipe"`
	Running  bool              `json:"running"`
	Fields   map[string]string `json:"fields"`
	Notes    string            `json:"notes"` // what the last change of this module left, as JSON text; empty at first

	Background bool      `json:"background,omitempty"` // whether the tick is on for this stack
	Memo       string    `json:"memo,omitempty"`       // what the last tick left, as JSON text; gone as soon as the tick is switched off
	Console    []Console `json:"console,omitempty"`    // answers to what the script has asked during this call
	Clock      *Clock    `json:"clock,omitzero"`       // only for the tick, so that a page or an action gives the same answer twice
}

// Console is the answer to one command. OK is false if the app isn't running or didn't take the command.
type Console struct {
	Command string   `json:"command"`
	Lines   []string `json:"lines"`
	OK      bool     `json:"ok"`
}

// Clock is ctx.now, ctx.today and ctx.zone.
type Clock struct {
	Now   int64  `json:"now"`   // seconds since 1970
	Today string `json:"today"` // the date in the zone of the server, such as 2026-12-26
	Zone  string `json:"zone"`
}

// Pointers have omitzero: omitempty would also drop {} and "", which mean something here.

// Answer is the one line that comes back: Blocks, a Change, an Ask, a Keep or a Failure, or nothing but the protocol after CallCheck.
type Answer struct {
	Protocol int      `json:"protocol"`
	Blocks   []Block  `json:"blocks,omitempty"`
	Change   *Change  `json:"change,omitzero"`
	Ask      *Ask     `json:"ask,omitzero"`
	Keep     *Keep    `json:"keep,omitzero"`
	Failure  *Failure `json:"failure,omitzero"`
}

// Ask wants to know what the console of the app answers to commands that only read. The panel then makes the same call again, or the
// named action, with the answers in the context.
type Ask struct {
	Commands []string          `json:"commands"`
	Action   string            `json:"action,omitempty"`
	Args     map[string]string `json:"args,omitempty"`
}

// Keep is the result of a tick. Without a Memo the one before stays.
type Keep struct {
	Commands []string `json:"commands,omitempty"`
	Memo     *string  `json:"memo,omitzero"` // JSON text
}

// Failure codes: "script" for a mistake in the script, "network" for a host that did not answer, "limit" for too much work, "refused" for
// a sentence that the script itself wrote for people.
type Failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (f *Failure) Error() string { return f.Message }

// Change is a proposal. The panel sets and sends only what the recipe allows for modules, and says itself what that is. If something is
// set, it asks for a backup first and the app restarts; otherwise the containers stay as they are.
type Change struct {
	Title    string            `json:"title"`
	Lines    []string          `json:"lines"`
	Warnings []string          `json:"warnings"`
	Fields   map[string]string `json:"fields"` // of the recipe
	Env      map[string]string `json:"env"`    // of the recipe's service for modules
	Notes    string            `json:"notes"`  // JSON text
	// Commands go to the console of the app, once it is ready. They are shown word for word.
	Commands   []string `json:"commands,omitempty"`
	Background *bool    `json:"background,omitzero"` // switches the tick for this stack on or off; nil leaves it as it is
}

// Sets says whether the change is about more than commands and the module's own notes.
func (c *Change) Sets() bool { return len(c.Fields)+len(c.Env) > 0 }

// Block is one part of a page. Which members belong to a kind says the schema ModuleBlock in spec/api/openapi.yaml.
type Block struct {
	Kind    string   `json:"kind"`
	Text    string   `json:"text,omitempty"`
	Tone    string   `json:"tone,omitempty"`
	Caption string   `json:"caption,omitempty"`
	Columns []string `json:"columns,omitempty"`
	Rows    []Row    `json:"rows,omitempty"`
	Empty   string   `json:"empty,omitempty"`
	Fields  []Field  `json:"fields,omitempty"`
	Buttons []Button `json:"buttons,omitempty"`
}

type Row struct {
	Cells   []Cell   `json:"cells"`
	Buttons []Button `json:"buttons"`
}

type Cell struct {
	Text string `json:"text"`
	Note string `json:"note,omitempty"`
	URL  string `json:"url,omitempty"`
	Tone string `json:"tone,omitempty"`
}

type Field struct {
	Name    string   `json:"name"`
	Label   string   `json:"label"`
	Type    string   `json:"type"`
	Value   string   `json:"value"`
	Options []Option `json:"options,omitempty"`
}

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type Button struct {
	Label   string            `json:"label"`
	Action  string            `json:"action"`
	Args    map[string]string `json:"args"`
	Primary bool              `json:"primary,omitempty"`
	Danger  bool              `json:"danger,omitempty"`
}
