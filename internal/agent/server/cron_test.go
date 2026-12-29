package server

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"bulwarkcp/internal/agent/ops"
)

func TestReadLastRun(t *testing.T) {
	start := `{"MESSAGE_ID":"` + messageStarting + `","__REALTIME_TIMESTAMP":"1798071831491252"}` + "\n"
	cases := map[string]struct {
		journal string
		want    ops.CronStatusOut
	}{
		"never":   {"", ops.CronStatusOut{}},
		"success": {`{"MESSAGE_ID":"` + messageSuccess + `"}` + "\n" + start, ops.CronStatusOut{LastRun: "2026-12-24T00:23:51Z", Result: "success"}},
		"failed": {
			`{"MESSAGE_ID":"` + messageFailed + `","UNIT_RESULT":"exit-code"}` + "\n" + `{"MESSAGE_ID":"` + messageExited + `","EXIT_STATUS":"4"}` + "\n" + start +
				`{"MESSAGE_ID":"` + messageSuccess + `"}` + "\n",
			ops.CronStatusOut{LastRun: "2026-12-24T00:23:51Z", Result: "exit-code", ExitCode: 4},
		},
		"signal": {`{"MESSAGE_ID":"` + messageExited + `","EXIT_STATUS":"TERM"}` + "\n" + start, ops.CronStatusOut{LastRun: "2026-12-24T00:23:51Z", ExitCode: 143}},
	}
	for name, c := range cases {
		var got ops.CronStatusOut
		if err := readLastRun(c.journal, &got); err != nil || got != c.want {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

func TestCheckElapse(t *testing.T) {
	answer := "  Original form: x\nNormalized form: %s\n    Next elapse: %s\n"
	for _, ok := range []string{"*-*-* 03:00:00", "Mon..Fri *-*-* 08:00:00 Europe/Berlin", "*-*-* *:00/5:00", "*-*-* *:*:30", "*-*-~01 00:00:00"} {
		if err := checkElapse(fmt.Sprintf(answer, ok, "Fri"), ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"*-*-* *:*:*", "*-*-* *:*:00/30", "*-*-* *:00:00,30", "Mon *-*-* *:*:00..05 UTC", "gibberish"} {
		if checkElapse(fmt.Sprintf(answer, bad, "Fri"), bad) == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if checkElapse(fmt.Sprintf(answer, "2020-01-01 00:00:00", "never"), "x") == nil {
		t.Error("accepted a schedule in the past")
	}
}

func TestOneTimeOnly(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		in ops.CronApplyIn
		ok bool
	}{
		"soon":        {ops.CronApplyIn{OnceAt: now.Add(time.Minute).Unix()}, true},
		"passed":      {ops.CronApplyIn{OnceAt: now.Add(-time.Hour).Unix()}, true}, // comes along with a site that was restored
		"both":        {ops.CronApplyIn{OnceAt: now.Add(time.Minute).Unix(), Schedule: "daily"}, false},
		"far too far": {ops.CronApplyIn{OnceAt: now.Add(2 * latestOnce).Unix()}, false},
	} {
		if err := checkTime(t.Context(), c.in, now); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestStatesOfSeveralCommands(t *testing.T) {
	units := map[string]ops.CronRef{"a.service": {ID: 1}, "b.service": {ID: 2}, "c.service": {ID: 3, History: true}, "d.service": {ID: 4}}
	text := "Id=a.service\nActiveState=failed\nResult=exit-code\nExecMainCode=1\nExecMainStatus=2\nExecMainStartTimestamp=@100\n\n" +
		"Id=b.service\nActiveState=activating\nResult=success\nExecMainStartTimestamp=@100\n\n" +
		"Id=c.service\nActiveState=inactive\nResult=success\nExecMainStartTimestamp=\n\n" +
		"Id=d.service\nActiveState=inactive\nResult=success\nExecMainStartTimestamp=\n"
	states, forgotten := readStates(text, units)
	want := []ops.CronState{{ID: 1, Result: "exit-code", ExitCode: 2}, {ID: 2}, {ID: 4}}
	if !slices.Equal(states, want) || len(forgotten) != 1 || forgotten[0].ID != 3 {
		t.Errorf("states %+v, forgotten %+v", states, forgotten)
	}
}
