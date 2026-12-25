package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const (
	// auditMax is more than logrotate leaves behind each day. It keeps whoever took over the panel's user from filling the disk with
	// requests until logrotate comes.
	auditMax = 50 << 20
	// overflowPace is the time between two entries in the journal, whose size is limited, too: a flood would push out the rest of it.
	overflowPace = 50 * time.Millisecond
	// refusedEvery is how often refused requests are counted there. Nothing was done for them.
	refusedEvery = time.Minute
)

var errAuditFull = errors.New("it has reached its size limit until logrotate runs")

// auditFile opens the log for each entry, so that logrotate can move it away without a signal. An entry that the file doesn't take goes
// to the journal: no operation stays without a record. slog calls Write for one entry at a time.
type auditFile struct {
	path    string
	max     int64
	journal io.Writer
	pace    time.Duration

	refused int       // since counted
	counted time.Time // the last time that refused went to the journal
}

func (f *auditFile) Write(entry []byte) (int, error) {
	err := f.append(entry)
	if err == nil {
		return len(entry), nil
	}
	text := string(entry)
	if errors.Is(err, errAuditFull) {
		if text = f.short(entry); text == "" {
			return len(entry), nil
		}
	}
	if _, second := fmt.Fprintf(f.journal, "%s can't be written: %v: %s", f.path, err, text); second != nil {
		return 0, errors.Join(err, second)
	}
	time.Sleep(f.pace)
	return len(entry), nil
}

// short tells who did what. The hash fits the input, which its sender may still have. "" is for a refused request that is only counted.
func (f *auditFile) short(entry []byte) string {
	var e struct {
		Level, Msg, Op, Actor, Error string
		Hash                         string `json:"input_sha256"`
		Bytes                        int    `json:"input_bytes"`
	}
	if err := json.Unmarshal(entry, &e); err != nil {
		return string(entry)
	}
	line := ""
	if e.Level == "WARN" {
		f.refused++
	} else {
		line = fmt.Sprintf("%s op=%q actor=%q input_sha256=%s input_bytes=%d error=%q\n", e.Msg, cut(e.Op, 60), cut(e.Actor, 100), e.Hash, e.Bytes, cut(e.Error, 200))
	}
	if f.refused > 0 && time.Since(f.counted) >= refusedEvery {
		line += fmt.Sprintf("%d refused requests\n", f.refused)
		f.refused, f.counted = 0, time.Now()
	}
	return line
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

func (f *auditFile) append(entry []byte) error {
	file, err := f.open()
	if err != nil {
		return err
	}
	st, err := file.Stat()
	if err == nil && st.Size()+int64(len(entry)) > f.max {
		err = errAuditFull
	}
	if err == nil {
		_, err = file.Write(entry)
	}
	return errors.Join(err, file.Close())
}

func (f *auditFile) open() (*os.File, error) {
	return os.OpenFile(f.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
}

// check is for the start. A full log is no reason not to work.
func (f *auditFile) check() error {
	file, err := f.open()
	if err != nil {
		return err
	}
	return file.Close()
}
