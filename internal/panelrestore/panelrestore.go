// Package panelrestore describes the return of the panel from a backup, often on another server. Only root writes the files.
package panelrestore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Dir is closed to everybody but root, except for the folder with the databases. Tests replace it.
var Dir = "/var/lib/bulwarkcp-restore"

const (
	PlanFile   = "plan.json"
	ResultFile = "result.json"
	// Folder names below Dir. Fresh holds what came out of the backup, Kept what was here before.
	Fresh     = "new"
	Kept      = "old"
	Databases = "db" // belongs to the panel's user, who alone opens them
)

// NewDatabase is prepared there before anything of the running panel changes.
func NewDatabase() string { return filepath.Join(Dir, Databases, "panel.db") }

// OldDatabase is the way back.
func OldDatabase() string { return filepath.Join(Dir, Databases, "before.db") }

func NewKey() string { return filepath.Join(Dir, Fresh, "etc", "panel.key") }

func OldKey() string { return filepath.Join(Dir, Kept, "panel.key") }

// Manifest is in each backup of the panel.
type Manifest struct {
	Version       string              `json:"version"`
	MadeAt        int64               `json:"made_at"`
	Hostname      string              `json:"hostname"`
	Components    []string            `json:"components"`
	PHPExtensions map[string][]string `json:"php_extensions"` // version -> what its component doesn't bring
}

// Prepared is what people should know before the exchange.
type Prepared struct {
	Advice []string `json:"advice"`
	Taken  []string `json:"taken"` // sites and stacks of this server that the backup knows, too
}

// Facts is what root knows and the panel's user has to know to prepare the database.
type Facts struct {
	Backup     Manifest `json:"backup"`
	Components []string `json:"components"` // of this server, like Sites and Stacks
	Sites      []string `json:"sites"`
	Stacks     []string `json:"stacks"`
}

// Steps of a plan. One that was interrupted never goes on: it goes back.
const (
	Swap     = "swap"
	Rollback = "rollback"
)

// Plan is there while database and key are exchanged.
type Plan struct {
	ID      string   `json:"id"`
	Boot    string   `json:"boot"`    // one that never began doesn't surprise anybody after a restart
	Version string   `json:"version"` // of the installed panel
	Step    string   `json:"step"`
	Started bool     `json:"started"`
	Kept    bool     `json:"kept"`  // the way back is complete
	Added   []string `json:"added"` // files below /etc/bulwarkcp that weren't here before
	Reason  string   `json:"reason"`
}

const (
	Restored   = "restored"
	RolledBack = "rolled_back"
	Broken     = "broken" // going back failed, too
)

// Result is how the last one ended.
type Result struct {
	ID         string   `json:"id"` // of the plan
	Outcome    string   `json:"outcome"`
	Reason     string   `json:"reason"`
	Added      []string `json:"added"`
	FinishedAt int64    `json:"finished_at"`
}

// Current returns nil while nothing is under way.
func Current() (*Plan, error) { return load[Plan](PlanFile) }

// Last returns nil before the first one.
func Last() (*Result, error) { return load[Result](ResultFile) }

func load[T any](name string) (*T, error) {
	raw, err := os.ReadFile(filepath.Join(Dir, name))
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
