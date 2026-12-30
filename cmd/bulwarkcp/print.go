package main

import (
	"fmt"
	"strings"

	"bulwarkcp/internal/agent/exec"
)

// Root reads the answers of these commands in a terminal, perhaps after an attack. Whoever took over the panel can write anything into
// its database or a backup, so what comes from there must neither control the terminal nor look like a line of the command itself.

func plain(v any) string { return exec.Printable(fmt.Sprint(v)) }

// message is for errors, which can have several lines. The ones after the first are set in, so that they show where they belong.
func message(err error) string { return strings.ReplaceAll(plain(err), "\n", "\n    ") }

func oneLine(v any) string { return strings.Join(strings.Fields(plain(v)), " ") }
