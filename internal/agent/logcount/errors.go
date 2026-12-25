package logcount

import (
	"bytes"
	"regexp"
	"time"
)

// Errors counts the messages in an error log of nginx. Messages of PHP mostly go to the journal instead.
type Errors struct {
	Since                                   time.Time
	Location                                *time.Location // nginx writes the time of the server without its zone
	PHPFatal, Timeout, Permission, NotFound int64
}

var (
	systemCall   = regexp.MustCompile(`^[a-z0-9]+\(\) "`)
	systemReason = regexp.MustCompile(`" failed \((\d+): [^()]*\), client: `)
)

// systemError counts a message such as open() "…" failed (2: …), client: …. The path in it and the referrer behind it are the visitor's
// and may hold the same words, so a line with two different reasons counts as neither.
func (e *Errors) systemError(message []byte) {
	reason := ""
	for _, m := range systemReason.FindAllSubmatch(message, -1) {
		if reason != "" && reason != string(m[1]) {
			return
		}
		reason = string(m[1])
	}
	switch reason {
	case "13":
		e.Permission++
	case "2":
		e.NotFound++
	}
}

// Line takes 2026/12/25 14:00:00 [error] 12#12: *5 open() "/srv/…" failed (2: No such file or directory), client: 203.0.113.7, …
func (e *Errors) Line(line []byte) {
	const layout = "2006/01/02 15:04:05"
	if len(line) <= len(layout) || line[len(layout)] != ' ' {
		return
	}
	at, err := time.ParseInLocation(layout, string(line[:len(layout)]), e.Location)
	if err != nil || at.Before(e.Since) {
		return
	}
	message := line[len(layout):]
	if _, own, ok := bytes.Cut(message, []byte(": *")); ok { // the number of the connection
		_, message, _ = bytes.Cut(own, []byte(" "))
	}
	if systemCall.Match(message) {
		e.systemError(message)
		return
	}
	if end := bytes.Index(message, []byte(", client: ")); end >= 0 { // what follows is mostly the visitor's
		message = message[:end]
	}
	begins := func(s string) bool { return bytes.HasPrefix(message, []byte(s)) } // later on there may be a path that the visitor chose
	switch {
	case begins(`FastCGI sent in stderr: "PHP message: PHP Fatal error`), begins(`FastCGI sent in stderr: "PHP message: PHP Parse error`):
		e.PHPFatal++
	case begins("upstream timed out"):
		e.Timeout++
	case bytes.HasSuffix(message, []byte("(13: Permission denied)")), bytes.HasSuffix(message, []byte("is forbidden")), begins("access forbidden by rule"):
		e.Permission++
	case bytes.HasSuffix(message, []byte("(2: No such file or directory)")), bytes.HasSuffix(message, []byte("is not found")), begins(`FastCGI sent in stderr: "Primary script unknown`):
		e.NotFound++
	}
}
