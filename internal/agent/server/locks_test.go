package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"bulwarkcp/internal/agent/proto"
)

func TestKeyedLocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var k keyedLocks
		unlock, err := k.lock(t.Context(), "a")
		if err != nil {
			t.Fatal(err)
		}
		other, err := k.lock(t.Context(), "b")
		if err != nil {
			t.Fatal(err)
		}
		other()
		ctx, cancel := context.WithCancel(t.Context())
		gone := make(chan error)
		go func() { _, err := k.lock(ctx, "a"); gone <- err }()
		synctest.Wait()
		cancel()
		if err := <-gone; !errors.Is(err, context.Canceled) {
			t.Errorf("a canceled waiter got %v", err)
		}
		if _, err := k.lock(ctx, "free"); err == nil {
			t.Error("locked with a canceled context")
		}
		next := make(chan func())
		go func() { u, _ := k.lock(t.Context(), "a"); next <- u }()
		synctest.Wait()
		unlock()
		(<-next)()
		if len(k.m) != 0 {
			t.Errorf("names left: %v", k.m)
		}
	})
}

func TestPlaceQueue(t *testing.T) {
	const long, quick = true, false
	synctest.Test(t, func(t *testing.T) {
		var q placeQueue
		take := func(long bool, sites ...string) (free func()) {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			free, err := q.take(ctx, long, sites...)
			if err != nil {
				t.Fatalf("%v: %v", sites, err)
			}
			return free
		}
		later := func(long bool, sites ...string) (got chan func()) {
			got = make(chan func(), 1)
			go func() { free, _ := q.take(t.Context(), long, sites...); got <- free }()
			synctest.Wait()
			return got
		}
		var free []func()
		for i := range longPlaces - 1 {
			free = append(free, take(long, fmt.Sprint("busy", i)))
		}
		sameSite := later(long, "busy0")
		pair := later(long, "c", "d") // one place is free, two are needed
		single := later(long, "e")
		if len(sameSite)+len(pair)+len(single) != 0 || q.used.long != longPlaces-1 {
			t.Fatal("a site got two long places, the pair holds a part, or somebody overtook it")
		}
		a1, a2 := take(quick, "a"), take(quick, "a") // long work leaves places for quick work
		again := later(quick, "a")
		b := take(quick, "b")
		c := later(quick, "c")
		a1()
		a1() // a second call must not free another place
		synctest.Wait()
		if len(c) != 1 || len(again) != 0 {
			t.Error("the place went to the site that has one already")
		}
		b()
		a2()
		(<-again)()
		(<-c)()
		for _, f := range free {
			f()
		}
		(<-sameSite)()
		(<-pair)()
		(<-single)()
		if q.used != (placeCount{}) || len(q.bySite)+len(q.waiting) != 0 {
			t.Errorf("left: %+v %v %d", q.used, q.bySite, len(q.waiting))
		}
	})
}

func TestPlaceQueueLimitsWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var q placeQueue
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		for range placesPerSite + waitingPerSite {
			wg.Go(func() {
				if free, err := q.take(ctx, false, "a"); err == nil {
					<-ctx.Done()
					free()
				}
			})
		}
		synctest.Wait()
		if _, err := q.take(ctx, false, "a"); !isCode(err, "conflict") {
			t.Errorf("got %v", err)
		}
		cancel()
		wg.Wait()
		if q.used != (placeCount{}) || len(q.bySite)+len(q.waiting) != 0 {
			t.Errorf("left: %+v %v %d", q.used, q.bySite, len(q.waiting))
		}
	})
}

func isCode(err error, code string) bool {
	var e *proto.Error
	return errors.As(err, &e) && e.Code == code
}

func TestUntrustedError(t *testing.T) {
	e := untrustedError(&proto.Error{Code: "version", Message: strings.Repeat("x", 1<<20) + "\xff"})
	if e.Code != "failed" || len(e.Message) > maxErrorText+4 {
		t.Errorf("%s, %d bytes", e.Code, len(e.Message))
	}
}
