package server

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
)

const (
	searchedLines = 100_000 // of each container
	maxRawLine    = 64 << 10
	maxFound      = 32 << 20 // in all containers together, because the agent has a limit for its memory
)

// searchLogs reads the logs as a stream and keeps only the last lines that have the text.
func (s stack) searchLogs(ctx context.Context, text string, count int) ([]string, error) {
	found := &logSearch{text: strings.ToLower(text), count: count, lines: map[string][]string{}}
	if err := s.composeTo(ctx, found, "logs", "--no-color", "--timestamps", "--tail", strconv.Itoa(searchedLines)); err != nil {
		return []string{}, err
	}
	return found.result(), nil
}

// logSearch takes the output of "docker compose logs". Upper and lower case count as the same.
type logSearch struct {
	text  string
	count int
	lines map[string][]string // by container, because Compose prints one after the other
	size  int
	rest  []byte
}

func (l *logSearch) Write(p []byte) (int, error) {
	written := len(p)
	for {
		end := bytes.IndexByte(p, '\n')
		if end < 0 {
			l.collect(p)
			return written, nil
		}
		l.collect(p[:end])
		l.take()
		p = p[end+1:]
	}
}

func (l *logSearch) collect(part []byte) {
	l.rest = append(l.rest, part[:min(len(part), maxRawLine-len(l.rest))]...)
}

func (l *logSearch) take() {
	raw := string(l.rest)
	l.rest = l.rest[:0]
	for _, line := range outputLines(raw) { // a hidden code in the middle of a word must not hide it
		container, message, _ := strings.Cut(line, "| ")
		if !strings.Contains(strings.ToLower(message), l.text) {
			continue
		}
		lines := append(l.lines[container], line)
		if len(lines) >= 2*l.count {
			lines = l.newest(lines, l.count)
		}
		l.lines[container] = lines
		if l.size += len(line); l.size > maxFound {
			for name, lines := range l.lines {
				l.lines[name] = l.newest(lines, len(lines)/2)
			}
		}
	}
}

func (l *logSearch) newest(lines []string, count int) []string {
	for _, dropped := range lines[:len(lines)-count] {
		l.size -= len(dropped)
	}
	return slices.Clone(lines[len(lines)-count:])
}

func (l *logSearch) result() []string {
	if len(l.rest) > 0 {
		l.take()
	}
	all := []string{}
	for _, lines := range l.lines {
		all = append(all, lines[max(0, len(lines)-l.count):]...)
	}
	return lastLines(byTime(all), l.count)
}
