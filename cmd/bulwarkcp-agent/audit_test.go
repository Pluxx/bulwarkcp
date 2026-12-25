package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFullAuditFile(t *testing.T) {
	var journal bytes.Buffer
	file := &auditFile{path: filepath.Join(t.TempDir(), "audit.log"), max: 1000, journal: &journal}
	log := slog.New(slog.NewJSONHandler(file, nil))
	done := func(op string) {
		log.Info("done", "op", op, "actor", strings.Repeat("a", 500)+"\nforged", "input", "secret-looking", "input_sha256", "abc123", "input_bytes", 7)
	}
	for range 50 {
		done("site.apply")
		log.Warn("input refused", "op", strings.Repeat("x", 50))
	}
	content, err := os.ReadFile(file.path)
	if err != nil {
		t.Fatal(err)
	}
	inFile, inJournal := bytes.Count(content, []byte(`"msg":"done"`)), strings.Count(journal.String(), `done op="site.apply"`)
	if len(content) > 1000 || inFile == 0 || inFile+inJournal != 50 {
		t.Errorf("%d bytes, %d entries in the file and %d in the journal", len(content), inFile, inJournal)
	}
	if lines := strings.Count(journal.String(), "\n"); lines != inJournal+1 {
		t.Errorf("%d lines for %d entries: refused requests must be counted together, and nobody may forge a line", lines, inJournal)
	}
	if text := journal.String(); !strings.Contains(text, "input_sha256=abc123 input_bytes=7") || strings.Contains(text, "secret-looking") || !strings.Contains(text, "1 refused requests") {
		t.Errorf("%.600s", text)
	}
	file.counted = time.Now().Add(-refusedEvery)
	done("cron.apply")
	if n := strings.Count(journal.String(), "refused requests"); n != 2 {
		t.Errorf("refused requests are mentioned %d times", n)
	}
	if err := file.check(); err != nil {
		t.Errorf("a full log keeps the agent from starting: %v", err)
	}
	if err := os.Rename(file.path, file.path+".1"); err != nil { // logrotate
		t.Fatal(err)
	}
	log.Info("again")
	if content, err = os.ReadFile(file.path); err != nil || !bytes.Contains(content, []byte("again")) {
		t.Errorf("nothing after the rotation: %q %v", content, err)
	}
}

func TestAuditEntrySurvivesAFailure(t *testing.T) {
	var journal bytes.Buffer
	file := &auditFile{path: t.TempDir(), max: 1000, journal: &journal} // a folder
	slog.New(slog.NewJSONHandler(file, nil)).Info("done", "op", "site.apply")
	if !strings.Contains(journal.String(), "can't be written") || !strings.Contains(journal.String(), `"op":"site.apply"`) {
		t.Errorf("journal: %q", journal.String())
	}
	if file.check() == nil {
		t.Error("the agent would start without a log")
	}
}
