// Package events carries live updates from the worker and the API to open browsers.
package events

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"bulwarkcp/internal/store"
	"bulwarkcp/internal/store/db"
	"bulwarkcp/internal/wake"
)

// Types of events: job, job.log, metrics, site, stack, database, certificate, alert, firewall, change_set, system, resync.
type Event struct {
	Type      string
	SiteID    *int64 // limits the event to people with access to the site
	AdminOnly bool
	Data      any
}

// Publish stores the event and wakes the API. The table is the replay buffer for reconnecting browsers.
func Publish(ctx context.Context, s *store.Store, e Event) error {
	raw, err := json.Marshal(e.Data)
	if err != nil {
		return err
	}
	var admin int64
	if e.AdminOnly {
		admin = 1
	}
	err = s.AddEvent(ctx, db.AddEventParams{Type: e.Type, SiteID: e.SiteID, AdminOnly: admin, Data: string(raw), At: time.Now().Unix()})
	if err == nil {
		wake.Poke(wake.API)
	}
	return err
}

// Hub hands new events to subscribers. A subscriber that falls behind is cut off and resyncs.
type Hub struct {
	Store *store.Store
	mu    sync.Mutex
	subs  map[chan db.Event]struct{}
	last  int64
}

const subscriberBuffer = 256

// Run reads new events whenever wakeups arrives.
func (h *Hub) Run(ctx context.Context, wakeups <-chan struct{}) error {
	last, err := h.Store.LastEventID(ctx)
	if err != nil {
		return err
	}
	h.last = last
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-wakeups:
		}
		if err := h.drain(ctx); err != nil && ctx.Err() == nil {
			return err
		}
	}
}

func (h *Hub) drain(ctx context.Context) error {
	for {
		rows, err := h.Store.EventsAfter(ctx, h.last)
		if err != nil || len(rows) == 0 {
			return err
		}
		h.last = rows[len(rows)-1].ID
		for _, e := range rows {
			h.send(e, true)
		}
	}
}

// send leaves out a subscriber without room, or cuts it off if it must not miss anything.
func (h *Hub) send(e db.Event, must bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- e:
		default:
			if must {
				delete(h.subs, ch)
				close(ch)
			}
		}
	}
}

// Broadcast sends an event to open pages without storing it, for live values that are worthless a moment later.
func (h *Hub) Broadcast(e Event) error {
	raw, err := json.Marshal(e.Data)
	if err != nil {
		return err
	}
	row := db.Event{Type: e.Type, SiteID: e.SiteID, Data: string(raw), At: time.Now().Unix()}
	if e.AdminOnly {
		row.AdminOnly = 1
	}
	h.send(row, false)
	return nil
}

// Subscribe returns a channel that is closed when the subscriber is too slow. Call the function to leave.
func (h *Hub) Subscribe() (<-chan db.Event, func()) {
	ch := make(chan db.Event, subscriberBuffer)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs == nil {
		h.subs = map[chan db.Event]struct{}{}
	}
	h.subs[ch] = struct{}{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
	}
}
