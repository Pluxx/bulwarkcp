// Command licenses writes the license texts of everything that ships inside the package, as those licenses demand:
// go run ./tools/licenses build/THIRD-PARTY.txt. It fails when a part has no license text.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// part has the license its metadata names, for packages that ship no text.
type part struct{ name, dir, license string }

func main() {
	log.SetFlags(0)
	if len(os.Args) != 2 {
		log.Fatal("usage: licenses <file to write>")
	}
	parts := append(modules(), packages()...)
	parts = append(parts, part{name: "Go standard library", dir: strings.TrimSpace(string(run("", "go", "env", "GOROOT")))},
		part{name: "LDB", dir: "build/ldb"}, part{name: "Yet Another Bench Script", dir: "packaging/yabs"})
	sort.Slice(parts, func(i, j int) bool { return strings.ToLower(parts[i].name) < strings.ToLower(parts[j].name) })
	var out bytes.Buffer
	out.WriteString("BulwarkCP contains the following software of others, each under its own license.\n")
	for _, p := range parts {
		add(&out, p.name, p.license, filepath.Join(p.dir, "[Ll][Ii][Cc][Ee][Nn][CcSs][Ee]*"), filepath.Join(p.dir, "COPYING*"), filepath.Join(p.dir, "NOTICE*"))
	}
	add(&out, "Fonts and terminal", "", "web/static/licenses/*")
	if err := os.WriteFile(os.Args[1], out.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}

func add(out *bytes.Buffer, name, license string, patterns ...string) {
	found := false
	for _, pattern := range patterns {
		files, _ := filepath.Glob(pattern)
		for _, file := range files {
			text, err := os.ReadFile(file)
			if err != nil {
				log.Fatal(err)
			}
			found = true
			fmt.Fprintf(out, "\n%s\n%s (%s)\n\n%s\n", strings.Repeat("=", 80), name, filepath.Base(file), bytes.TrimSpace(text))
		}
	}
	if !found && license == "" {
		log.Fatalf("%s has no license text", name)
	}
	if !found {
		fmt.Fprintf(out, "\n%s\n%s\n\nLicense: %s (the package has no text of its own)\n", strings.Repeat("=", 80), name, license)
	}
}

// modules lists the Go modules inside the programs.
func modules() (out []part) {
	seen := map[string]bool{}
	for line := range strings.Lines(string(run("", "go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/..."))) {
		if name, dir, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && !seen[name] {
			seen[name] = true
			out = append(out, part{name: name, dir: dir})
		}
	}
	return out
}

// packages lists the npm packages the interface is built from.
func packages() (out []part) {
	var byLicense map[string][]struct {
		Name     string
		Versions []string
		Paths    []string
	}
	if err := json.Unmarshal(run("web", "pnpm", "licenses", "list", "--prod", "--json"), &byLicense); err != nil {
		log.Fatal(err)
	}
	for license, list := range byLicense {
		for _, p := range list {
			out = append(out, part{p.Name + " " + strings.Join(p.Versions, ", "), p.Paths[0], license})
		}
	}
	return out
}

func run(dir string, name string, args ...string) []byte {
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Stderr = dir, os.Stderr
	out, err := cmd.Output()
	if err != nil {
		log.Fatalf("%s: %v", name, err)
	}
	return out
}
