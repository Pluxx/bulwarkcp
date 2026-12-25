package events

import (
	"testing"
)

func TestSlowPagesMissLiveValuesOnly(t *testing.T) {
	h := &Hub{}
	slow, leave := h.Subscribe()
	defer leave()
	for range subscriberBuffer + 10 {
		if err := h.Broadcast(Event{Type: "metrics"}); err != nil {
			t.Fatal(err)
		}
	}
	for range subscriberBuffer {
		if _, open := <-slow; !open {
			t.Fatal("live values cut a page off")
		}
	}
	if err := h.Broadcast(Event{Type: "metrics"}); err != nil {
		t.Fatal(err)
	}
	if e := <-slow; e.Type != "metrics" {
		t.Fatalf("got %+v", e)
	}
}
