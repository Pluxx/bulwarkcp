package server

import (
	"slices"
	"strings"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/agent/validate"
	"bulwarkcp/internal/lazyre"
)

const (
	maxBuildLog  = 256 << 10
	maxBuildLine = 600
	lastBuild    = 30 // lines that are shown in any case
)

// transferLine tells several times a second how far a download is.
var transferLine = lazyre.New(`\A#\d+ (?:extracting |sha256:|\.\.\.)`)

// colourCodes are what is left of them without the control codes.
var colourCodes = lazyre.New(`\[[0-9;]+m`)

// buildLog passes on what a build says, without what could control a terminal, up to a limit. It remembers the first line that explains
// a failure.
type buildLog struct {
	out     func(string)
	left    int
	kept    []string // the last lines that were left out
	skipped int
	reason  func(ops.StackBuildIn) *proto.Error
	failure string
}

func (l *buildLog) line(raw string) {
	line := strings.TrimSpace(cutText(colourCodes.ReplaceAllString(exec.Printable(raw), ""), maxBuildLine))
	if line == "" || transferLine.MatchString(line) {
		return
	}
	if l.reason == nil {
		l.reason = buildReason(line)
	}
	if text, ok := strings.CutPrefix(line, "ERROR: "); ok {
		l.failure = text
	}
	if l.left -= len(line) + 1; l.left >= 0 {
		l.out(line)
		return
	}
	if l.skipped++; l.skipped == 1 {
		l.out("The log is too long. Only its last lines follow.")
	}
	l.kept = append(l.kept, line)
	l.kept = l.kept[max(0, len(l.kept)-lastBuild):]
}

func (l *buildLog) end() {
	for _, line := range l.kept {
		l.out(line)
	}
	l.kept = nil
}

func (l *buildLog) explain(in ops.StackBuildIn, err error) error {
	if l.reason != nil {
		return l.reason(in)
	}
	if l.failure != "" {
		return proto.Errorf("failed", "the build failed: %s", clamped(l.failure))
	}
	if err != nil {
		return proto.Errorf("failed", "the build failed: %s", clamped(err.Error()))
	}
	return proto.Errorf("failed", "the build ended without an image")
}

const (
	buildNote       = "BCP: " // marks what our own Dockerfile and the helper have to say
	severalPrograms = buildNote + "several programs:"
)

// buildReasons are the usual failures, in the words that BuildKit, Go and our Dockerfile have for them. A build can write these words
// itself; that only gives it another text for its own failure.
var buildReasons = []struct {
	words []string
	text  func(line string, in ops.StackBuildIn) *proto.Error
}{
	{[]string{buildNote + "no folder"}, func(_ string, in ops.StackBuildIn) *proto.Error {
		return proto.Errorf("invalid", "the repository has no folder %s", in.Folder)
	}},
	{[]string{buildNote + "no Dockerfile", "failed to read dockerfile"}, func(_ string, in ops.StackBuildIn) *proto.Error {
		return proto.Errorf("invalid", "there is no file %s in the folder of the app", in.Dockerfile)
	}},
	{[]string{buildNote + "no go.mod"}, func(string, ops.StackBuildIn) *proto.Error {
		return proto.Errorf("invalid", "there is no go.mod in the folder of the app. Choose the folder with the Go module, or build with a Dockerfile of your own")
	}},
	{[]string{buildNote + "no program"}, func(string, ops.StackBuildIn) *proto.Error {
		return proto.Errorf("invalid", "the Go module has no program (package main) there")
	}},
	{[]string{severalPrograms}, func(line string, _ ops.StackBuildIn) *proto.Error {
		return proto.Errorf("invalid", "the Go module has several programs. Choose one: %s", strings.Join(programsIn(line), ", "))
	}},
	{[]string{"missing go.sum entry", "updates to go.mod needed"}, func(string, ops.StackBuildIn) *proto.Error {
		return proto.Errorf("invalid", "go.mod or go.sum is not complete. Run \"go mod tidy\" and commit both files")
	}},
	{[]string{"could not read Username for", "terminal prompts disabled", "Permission denied (publickey", "Host key verification failed"}, func(string, ops.StackBuildIn) *proto.Error {
		return proto.Errorf("failed", "a Go module comes from a private repository, which the build can't read. Put it into your repository with \"go mod vendor\"")
	}},
	{rateLimited, func(string, ops.StackBuildIn) *proto.Error { return errRateLimited() }},
	{[]string{"no space left on device"}, func(_ string, in ops.StackBuildIn) *proto.Error {
		return proto.Errorf("failed", "the build needs more than the %d MB of disk that it may use", in.DiskMB)
	}},
	{[]string{"signal: killed", "exit code: 137", "cannot allocate memory", "runtime: out of memory"}, func(_ string, in ops.StackBuildIn) *proto.Error {
		return proto.Errorf("failed", "the build needs more than its %d MB of memory. Raise the limit", in.MemoryMB)
	}},
	{[]string{"no match for platform in manifest"}, func(string, ops.StackBuildIn) *proto.Error {
		return proto.Errorf("failed", "an image that the Dockerfile uses doesn't exist for the processor of this server")
	}},
	{[]string{"pull access denied", "insufficient_scope", "failed to fetch anonymous token", "failed to authorize"}, baseMissing},
}

// noBase is the bare answer of other registries about an image after FROM. Go says "401" and "not found" about modules, too.
var noBase = lazyre.New(`source metadata for .*: (?:401 Unauthorized|403 Forbidden|not found)`)

func baseMissing(string, ops.StackBuildIn) *proto.Error {
	return proto.Errorf("failed", "an image that the Dockerfile uses doesn't exist or is private")
}

// notedLine is what our Dockerfile or the helper says. After a failure BuildKit also prints the source of the Dockerfile, with every note.
var notedLine = lazyre.New(`\A(?:#\d+ [0-9.]+ |bulwarkcp-agent: )` + buildNote)

func buildReason(line string) func(ops.StackBuildIn) *proto.Error {
	if strings.Contains(line, buildNote) && !notedLine.MatchString(line) {
		return nil
	}
	lower := strings.ToLower(line)
	for _, r := range buildReasons {
		if slices.ContainsFunc(r.words, func(w string) bool { return strings.Contains(lower, strings.ToLower(w)) }) {
			return func(in ops.StackBuildIn) *proto.Error { return r.text(line, in) }
		}
	}
	if noBase.MatchString(line) {
		return func(in ops.StackBuildIn) *proto.Error { return baseMissing(line, in) }
	}
	return nil
}

const shownPrograms = 10

// programsIn takes only what the operation accepts as its package.
func programsIn(line string) (programs []string) {
	_, list, _ := strings.Cut(line, severalPrograms)
	for _, p := range strings.Fields(list) {
		if validate.GoPackage(p) == nil && len(programs) < shownPrograms {
			programs = append(programs, p)
		}
	}
	return programs
}

// rateLimited: Docker Hub counts the downloads of every address.
var rateLimited = []string{"toomanyrequests", "429 Too Many Requests", "You have reached your pull rate limit", "You have reached your unauthenticated pull rate limit"}

func errRateLimited() *proto.Error {
	return proto.Errorf("failed", "the registry allows no more downloads from this server for now (error 429). Try again in an hour")
}
