package exec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestLostManager(t *testing.T) {
	for text, want := range map[string]bool{
		"Failed to restart a.service: Transport endpoint is not connected\nSee system logs and 'systemctl status a.service' for details.\n": true,
		"Failed to get properties: Message recipient disconnected from message bus without replying\n":                                      true,
		"Warning! D-Bus connection terminated.\nFailed to wait for response: Connection reset by peer\n":                                    true,
		"Job for a.service failed because the control process exited with error code.\n":                                                    false,
	} {
		if lostManager.MatchString(text) != want {
			t.Errorf("%q: want %v", text, want)
		}
	}
}

func TestStoppedProcessEnds(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var stopped atomic.Bool
	go killIfStopped(cmd.Process.Pid, &stopped)
	if err := syscall.Kill(cmd.Process.Pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil || !stopped.Load() {
		t.Errorf("err %v, noticed %v", err, stopped.Load())
	}
}

// The group ignores SIGTERM, and a stopped process would not even see it.
func TestDeadlineEndsWholeGroup(t *testing.T) {
	defer func(d time.Duration) { killDelay = d }(killDelay)
	killDelay = 100 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	child := ""
	script := `trap "" TERM; sleep 60 & echo $!; kill -STOP $!; kill -STOP $$; wait`
	_, err := run(ctx, Cmd{Bin: Bin{"/bin/sh"}, Args: []string{"-c", script}, Log: func(s string) { child = s }}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(child)
	if err != nil {
		t.Fatal(err)
	}
	for range 50 {
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("a process of the group is still there")
}
