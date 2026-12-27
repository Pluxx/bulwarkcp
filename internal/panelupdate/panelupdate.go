// Package panelupdate describes an update of the panel itself. Only root writes the files; the panel and the command line
// read them, also while the agent restarts.
package panelupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Dir also holds the program that does the update and the package it goes back to. Tests replace it.
var Dir = "/var/lib/bulwarkcp-update"

const (
	PlanFile   = "plan.json"
	ResultFile = "result.json"
	// Backup is the database from before the update. It belongs to the panel's user, like the database itself.
	Backup = "/var/lib/bulwarkcp/panel.db.before-update"
	// HealthTimeout is how long a new version has to answer.
	HealthTimeout = time.Minute
)

// Steps of a plan. An update that was interrupted goes on with the step it was in.
const (
	Prepare  = "prepare"
	Install  = "install"
	Rollback = "rollback"
	Report   = "report"
)

// Plan is the update that is under way.
type Plan struct {
	From     string `json:"from"`
	To       string `json:"to"`
	SHA256   string `json:"sha256"` // of the new package, from the signed index
	Security bool   `json:"security"`
	Step     string `json:"step"`
	Runs     int    `json:"runs"`
	Schema   int64  `json:"schema"`  // of the database before the update
	Restore  bool   `json:"restore"` // the database must be put back, also after an interruption
	Reason   string `json:"reason"`  // for going back
	// Blocked: the new root agent worked, only the programs without privileges didn't. A site that overloads the server can cause that.
	Blocked bool `json:"blocked"`
}

const (
	Updated    = "updated"
	RolledBack = "rolled_back"
	Unchanged  = "unchanged" // failed before anything was replaced
	Broken     = "broken"    // going back failed, too
)

// Problems of the package index. It offers nothing until they are solved.
const (
	StaleIndex = "stale"       // past its end, or not there
	WrongIndex = "wrong_suite" // for example that of the beta versions
)

// Result is how the last update ended.
type Result struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Outcome    string `json:"outcome"`
	Reason     string `json:"reason"`
	Blocked    bool   `json:"blocked"` // a security release was undone, see Plan
	FinishedAt int64  `json:"finished_at"`
}

// Current returns nil while no update is under way.
func Current() (*Plan, error) { return Load[Plan](Dir, PlanFile) }

// Last returns nil before the first update.
func Last() (*Result, error) { return Load[Result](Dir, ResultFile) }

// Load reads one of the JSON files, or returns nil if it is not there. Package panelrestore has the same kind of files.
func Load[T any](dir, name string) (*T, error) {
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &v, nil
}
