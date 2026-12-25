package server

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestLaterWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l laterWork
		var last atomic.Int64
		start := time.Now()
		since := func() int64 { return int64(time.Since(start) / time.Second) }
		for range 15 { // for longer than maxDelay
			l.do("a", 3*time.Second, func() { last.Store(since()) })
			time.Sleep(time.Second)
		}
		if at := last.Load(); at == 0 || at > 13 {
			t.Errorf("put off for ever: %d", at)
		}
		time.Sleep(5 * time.Second)
		if at := last.Load(); at < 17 { // 3 s after the last request
			t.Errorf("the last request was lost: %d", at)
		}
		if len(l.jobs) != 0 {
			t.Errorf("%d jobs stay", len(l.jobs))
		}
	})
}

func TestFlushWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l laterWork
		var done atomic.Int64
		slow := func() { time.Sleep(time.Second); done.Add(1) }
		l.do("begun", time.Second, slow)
		time.Sleep(1500 * time.Millisecond)
		l.do("waiting", time.Hour, slow)
		if l.flush(); done.Load() != 2 {
			t.Errorf("%d of 2 are done", done.Load())
		}
	})
}
