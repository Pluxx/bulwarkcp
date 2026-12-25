// Command packlicenses writes the license texts of the Go modules inside one program, for the package of a pack:
// go run ./tools/packlicenses ./cmd/bulwarkcp-pack-llm build/packs/llm/THIRD-PARTY.txt. It fails when one has no license text.
package main

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type part struct{ name, dir string }

func main() {
	log.SetFlags(0)
	if len(os.Args) != 3 {
		log.Fatal("usage: packlicenses <package of the program> <file to write>")
	}
	parts := append(modules(os.Args[1]), part{"Go standard library", strings.TrimSpace(run("go", "env", "GOROOT"))})
	slices.SortFunc(parts, func(a, b part) int { return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)) })
	var out bytes.Buffer
	out.WriteString("This part of BulwarkCP contains the following software of others, each under its own license.\n")
	for _, p := range parts {
		add(&out, p)
	}
	if err := os.WriteFile(os.Args[2], out.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}

func modules(program string) (out []part) {
	list := run("go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}", program)
	for line := range strings.Lines(list) {
		name, dir, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if p := (part{name, dir}); ok && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func add(out *bytes.Buffer, p part) {
	found := false
	for _, pattern := range []string{"[Ll][Ii][Cc][Ee][Nn][CcSs][Ee]*", "COPYING*", "NOTICE*"} {
		files, _ := filepath.Glob(filepath.Join(p.dir, pattern))
		for _, file := range files {
			text, err := os.ReadFile(file)
			if err != nil {
				log.Fatal(err)
			}
			found = true
			fmt.Fprintf(out, "\n%s\n%s (%s)\n\n%s\n", strings.Repeat("=", 80), p.name, filepath.Base(file), bytes.TrimSpace(text))
		}
	}
	if !found {
		log.Fatalf("%s has no license text", p.name)
	}
}

func run(name string, args ...string) string {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		log.Fatalf("%s: %v", name, err)
	}
	return string(out)
}
