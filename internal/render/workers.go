package render

import (
	"fmt"

	"bulwarkcp/internal/agent/ops"
)

// WorkerUnit is a command of a site that runs all the time. Its processes are instances of one unit.
type WorkerUnit struct {
	ops.Worker
	Site    string
	Exec    []string // with an absolute program path
	Path    string
	Home    string
	Sandbox []string // of the scheduled commands
	EnvFile string
}

// WorkerFiles and WorkerInstances match the units of all workers of a site.
func WorkerFiles(site string) string     { return "bulwarkcp-site-" + site + "-worker-*@.service" }
func WorkerInstances(site string) string { return "bulwarkcp-site-" + site + "-worker-*@*.service" }

func WorkerFile(site, worker string) string {
	return "bulwarkcp-site-" + site + "-worker-" + worker + "@.service"
}

// WorkerNames lists the instances of a worker.
func WorkerNames(site string, w ops.Worker) []string {
	out := make([]string, w.Count)
	for i := range out {
		out[i] = fmt.Sprintf("bulwarkcp-site-%s-worker-%s@%d.service", site, w.Name, i+1)
	}
	return out
}

func (w WorkerUnit) App() string { return SitesDir + w.Site + "/app" }

// workerFiles are readable by root alone: a command may hold a password.
func workerFiles(s SiteInput) ([]File, error) {
	var out []File
	for _, w := range s.WorkerUnits {
		content, err := execute("worker.tmpl", w)
		if err != nil {
			return nil, err
		}
		out = append(out, File{Path: UnitDir + WorkerFile(s.Name, w.Name), Content: content, Mode: 0o600})
	}
	return out, nil
}
