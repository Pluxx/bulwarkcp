package hostprobe

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestDisk(t *testing.T) {
	dir := t.TempDir()
	d, err := MeasureDisk(t.Context(), dir)
	if err != nil {
		t.Skipf("no direct access here: %v", err)
	}
	if d.ReadMS <= 0 || d.WriteMS <= 0 || d.SlowReadMS < d.ReadMS || d.SlowWriteMS < d.WriteMS || d.ReadSpeed <= 0 || d.WriteSpeed <= 0 {
		t.Errorf("%+v", d)
	}
	if left, err := os.ReadDir(dir); err != nil || len(left) > 0 {
		t.Errorf("left behind: %v %v", left, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := MeasureDisk(ctx, dir); err == nil {
		t.Error("goes on although it was stopped")
	}
}

func TestConnect(t *testing.T) {
	open, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	if n := connect(t.Context(), []string{open.Addr().String(), closed.Addr().String()}); n.Lost != 50 || n.LatencyMS <= 0 {
		t.Errorf("one of two answers: %+v", n)
	}
	if n := connect(t.Context(), []string{closed.Addr().String()}); n.Lost != 100 || n.LatencyMS != 0 {
		t.Errorf("none answers: %+v", n)
	}
}

func TestDownload(t *testing.T) {
	size, status := downloadMax*2, http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write(make([]byte, size))
	}))
	defer server.Close()
	if got := download(t.Context(), server.URL); got <= 0 {
		t.Error("no speed")
	}
	size = 100
	if got := download(t.Context(), server.URL); got != 0 {
		t.Errorf("a short answer counts as %d", got)
	}
	size, status = downloadMax, http.StatusTooManyRequests
	if got := download(t.Context(), server.URL); got != 0 {
		t.Errorf("a refusal counts as %d", got)
	}
}

func TestMilliseconds(t *testing.T) {
	times := []time.Duration{4 * time.Millisecond, time.Millisecond, 3 * time.Millisecond, 2 * time.Millisecond, 50 * time.Millisecond}
	if middle, slow := milliseconds(times, 0.5), milliseconds(times, 1); middle != 3 || slow != 50 || milliseconds(nil, 0.5) != 0 {
		t.Errorf("%v %v", middle, slow)
	}
}

func TestLoad(t *testing.T) {
	before, after := parseLoad("cpu  10 0 10 80 0 0 0 0 5 0\ncpu0 1 1"), parseLoad("cpu  30 0 20 130 0 0 0 20 9 0\n")
	if busy, steal := after.Since(before); busy != 30 || steal != 20 {
		t.Errorf("%v %v", busy, steal)
	}
	if busy, steal := before.Since(before); busy != 0 || steal != 0 {
		t.Errorf("no time: %v %v", busy, steal)
	}
}
