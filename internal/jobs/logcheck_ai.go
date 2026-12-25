package jobs

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bulwarkcp/internal/assistant"
	"bulwarkcp/internal/packs/protocol"
	"bulwarkcp/internal/redact"
	"bulwarkcp/internal/secrets"
	"bulwarkcp/internal/store/db"
)

const (
	logAIJob = "logs.ai"

	// States of the AI part of a check. "" means that it wasn't asked.
	logAIWaiting = "waiting"
	logAIDone    = "done"
	logAIFailed  = "failed"

	logAIPerDay = 4
	logAILimit  = 2 * time.Minute
	logAILost   = 3 * time.Hour // longer than all tries together
)

var logAIWaits = []time.Duration{5 * time.Minute, 30 * time.Minute} // after the first and the second try

// LogAI is what the model said about a check, or why it said nothing.
type LogAI struct {
	Provider string       `json:"provider"`
	Model    string       `json:"model"`
	Verdict  string       `json:"verdict,omitempty"`
	Findings []LogFinding `json:"findings,omitempty"`
	Message  string       `json:"message,omitempty"` // of the last failure
	Tries    int          `json:"tries"`
	NextAt   int64        `json:"next_at,omitempty"`
}

// LogFinding points to rows of the check. Its note is the model's own text.
type LogFinding struct {
	Rows []LogRow `json:"rows"`
	Note string   `json:"note"`
}

type logAIArgs struct {
	CheckID int64 `json:"check_id"`
	Failed  int   `json:"failed"` // tries before this one
}

func encodeLogAI(a LogAI) (string, error) {
	raw, err := json.Marshal(a)
	if err != nil {
		return "", fmt.Errorf("encode the AI's answer: %w", err)
	}
	return string(raw), nil
}

func LogAIOf(check db.LogCheck) (a LogAI, err error) {
	if err := json.Unmarshal([]byte(check.Ai), &a); err != nil {
		return LogAI{}, fmt.Errorf("read the AI's answer to the log check: %w", err)
	}
	return a, nil
}

func enqueueLogAI(ctx context.Context, q *db.Queries, box *secrets.Box, a logAIArgs, after time.Time) error {
	_, err := Enqueue(ctx, q, box, Spec{Kind: logAIJob, Title: "Ask the AI about the numbers of the logs", Lock: logAIJob, Actor: "system", Args: a, After: after})
	if err != nil {
		return fmt.Errorf("ask the AI about the logs: %w", err)
	}
	return nil
}

func logAIReady(ctx context.Context, q *db.Queries, c LogCheckConfig) (bool, error) {
	if !c.AI || c.Model == "" {
		return false, nil
	}
	ai, err := loadAIConfig(ctx, q)
	return err == nil && ai.May(ForLogCheck, c.Provider), err
}

func mayAskAI(ctx context.Context, q *db.Queries, c LogCheckConfig, now time.Time) (bool, error) {
	if ready, err := logAIReady(ctx, q, c); err != nil || !ready {
		return false, err
	}
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	asked, err := q.CountLogChecksWithAI(ctx, db.CountLogChecksWithAIParams{Since: midnight.Unix(), Now: now.Unix()})
	return err == nil && asked < logAIPerDay, err
}

// SortLogRows puts what the rules found first, then the server, then the largest numbers.
func SortLogRows(rows []LogRow) {
	slices.SortStableFunc(rows, func(a, b LogRow) int {
		return cmp.Or(max(verdictRank[b.Rule], 1)-max(verdictRank[a.Rule], 1), cmp.Compare(min(a.SiteID, 1), min(b.SiteID, 1)), cmp.Compare(b.Now, a.Now))
	})
}

// logTable is all that leaves the server: numbers and fixed words, with sites as numbers of this table. The second result has the
// row behind each line.
func logTable(rows []LogRow, hours, days int64) (*protocol.LogTable, []LogRow) {
	rows = slices.Clone(rows)
	SortLogRows(rows)
	rows = rows[:min(len(rows), protocol.MaxLogRows)]
	sites := map[int64]int{0: 0}
	t := &protocol.LogTable{Hours: int(hours), Days: int(days)}
	for i, r := range rows {
		if _, ok := sites[r.SiteID]; !ok {
			sites[r.SiteID] = len(sites)
		}
		t.Rows = append(t.Rows, protocol.LogRow{ID: fmt.Sprintf("r%d", i+1), Site: sites[r.SiteID], What: r.What, Now: r.Now, Usual: r.Usual, Rule: r.Rule})
	}
	return t, rows
}

func askAboutLogs(ctx context.Context, r *Run, a logAIArgs) error {
	after := context.WithoutCancel(ctx) // whatever stops the question, the check has to hear of it
	check, err := r.Store.GetLogCheck(after, a.CheckID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && check.AiState != logAIWaiting {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the log check: %w", err)
	}
	answer, err := LogAIOf(check)
	if err != nil {
		return err
	}
	found, err := judgeByAI(ctx, r.Deps, check, answer)
	if err == nil {
		answer.Verdict, answer.Findings, answer.Message = found.Verdict, found.Findings, ""
		answer.Tries, answer.NextAt = a.Failed+1, 0
		return settleLogAI(after, r.Deps, check, logAIDone, answer)
	}
	if stopping(ctx) { // the same try again after the restart
		return errors.Join(err, enqueueLogAI(after, r.Store.Queries, r.Box, a, time.Time{}))
	}
	return failLogAI(after, r, check, answer, a, err)
}

func judgeByAI(ctx context.Context, d *Deps, check db.LogCheck, asked LogAI) (out LogAI, err error) {
	ctx, cancel := context.WithTimeout(ctx, logAILimit)
	defer cancel()
	c, err := LoadAIConfig(ctx, d.Store)
	if err != nil {
		return out, err
	}
	rows, err := LogRowsOf(check)
	if err != nil {
		return out, err
	}
	payer := AISpender{Store: d.Store, Purpose: ForLogCheck, Pin: c.Pin(asked.Provider, asked.Model)}
	if err := payer.Check(ctx); err != nil { // before the key is opened
		return out, err
	}
	client, err := d.module().Client(ctx, d.Store, d.Agent, d.Box, c, payer.Pin)
	if err != nil {
		return out, err
	}
	table, behind := logTable(rows, check.Hours, check.Days)
	value, err := client.Fill(ctx, protocol.Fill{Task: protocol.TaskLogCheck, Log: table}, payer.Spend)
	if err != nil {
		return out, err
	}
	verdict, err := protocol.ParseLogVerdict(value, table)
	if err != nil {
		return out, errors.Join(protocol.ErrNoResult, err)
	}
	out.Verdict = verdict.Verdict
	for _, f := range verdict.Findings {
		finding := LogFinding{Note: clip(plainAnswer(strings.Join(strings.Fields(redact.Clean(f.Note)), " "), ""), protocol.MaxNote)}
		for i, row := range table.Rows {
			if slices.Contains(f.Rows, row.ID) {
				finding.Rows = append(finding.Rows, behind[i])
			}
		}
		out.Findings = append(out.Findings, finding)
	}
	return out, nil
}

// passing are the failures that waiting can solve.
var passing = []*assistant.Failure{
	protocol.ErrTimeout, protocol.ErrUnavailable, protocol.ErrBroken, protocol.ErrInternal, protocol.ErrNoResult,
	{Code: "unavailable"}, {Code: "provider_limit"}, {Code: "own_unavailable"},
}

func failLogAI(ctx context.Context, r *Run, check db.LogCheck, answer LogAI, a logAIArgs, reason error) error {
	answer.Tries, answer.NextAt = a.Failed+1, 0
	answer.Message = "The AI could not be asked."
	missing, ok := errors.AsType[ErrModule](reason)
	if ok {
		answer.Message = "The LLM Module isn't installed or doesn't work."
	} else if f, ok := errors.AsType[*assistant.Failure](reason); ok && f.Message != "" {
		answer.Message = f.Message
	}
	r.Printf("%s", answer.Message)
	again := string(missing) == PackBroken || slices.ContainsFunc(passing, func(f *assistant.Failure) bool { return errors.Is(reason, f) })
	if r.Job.Cancel != 0 || errors.Is(reason, context.Canceled) || !again || a.Failed >= len(logAIWaits) {
		return errors.Join(reason, settleLogAI(ctx, r.Deps, check, logAIFailed, answer))
	}
	next := time.Now().Add(logAIWaits[a.Failed])
	answer.NextAt = next.Unix()
	raw, err := encodeLogAI(answer)
	if err != nil {
		return err
	}
	return r.Store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetLogCheckAI(ctx, db.SetLogCheckAIParams{Verdict: check.Verdict, AiState: logAIWaiting, Ai: raw, ID: check.ID}); err != nil {
			return fmt.Errorf("store the try: %w", err)
		}
		return enqueueLogAI(ctx, q, r.Box, logAIArgs{CheckID: a.CheckID, Failed: a.Failed + 1}, next)
	})
}

// settleLogAI stores the end of the AI part. It can raise the verdict of the rules, but never lower it.
func settleLogAI(ctx context.Context, d *Deps, check db.LogCheck, state string, answer LogAI) error {
	raw, err := encodeLogAI(answer)
	if err != nil {
		return err
	}
	check.Verdict, check.AiState, check.Ai = higher(check.Rules, answer.Verdict), state, raw
	if err := d.Store.SetLogCheckAI(ctx, db.SetLogCheckAIParams{Verdict: check.Verdict, AiState: state, Ai: raw, ID: check.ID}); err != nil {
		return fmt.Errorf("store the AI's answer: %w", err)
	}
	err = publishLogCheck(ctx, d, check)
	last, problem := d.Store.LastPlannedLogCheck(ctx)
	if problem != nil || last != check.ID { // a newer one decides about the alert
		return errors.Join(err, problem)
	}
	return errors.Join(err, alertOfAI(ctx, d, check))
}

// giveUpLostAI ends a check whose job was canceled or lost with a crash.
func giveUpLostAI(ctx context.Context, d *Deps, now time.Time) error {
	open, err := d.Store.CountOpenJobsOfKind(ctx, logAIJob)
	if err != nil || open > 0 {
		return err
	}
	lost, err := d.Store.WaitingLogChecks(ctx, now.Add(-logAILost).Unix())
	if err != nil {
		return fmt.Errorf("list the log checks that wait for the AI: %w", err)
	}
	for _, check := range lost {
		answer, err := LogAIOf(check)
		if err != nil {
			return err
		}
		answer.Message, answer.NextAt = "The question to the AI was canceled.", 0
		if err := settleLogAI(ctx, d, check, logAIFailed, answer); err != nil {
			return err
		}
	}
	return nil
}

func init() { Handle(logAIJob, askAboutLogs) }
