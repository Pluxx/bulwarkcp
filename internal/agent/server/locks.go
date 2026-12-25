package server

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"bulwarkcp/internal/agent/proto"
)

// keyedLocks hold one lock per name. A name takes memory only while someone uses it.
type keyedLocks struct {
	mu sync.Mutex
	m  map[string]*keyedLock
}

type keyedLock struct {
	held  chan struct{}
	users int // holder and waiters
}

// lock waits until the name is free or ctx ends, so a request whose client has gone gives its connection back.
func (k *keyedLocks) lock(ctx context.Context, name string) (unlock func(), err error) {
	k.mu.Lock()
	if k.m == nil {
		k.m = map[string]*keyedLock{}
	}
	l := k.m[name]
	if l == nil {
		l = &keyedLock{held: make(chan struct{}, 1)}
		k.m[name] = l
	}
	l.users++
	k.mu.Unlock()

	if ctx.Err() == nil {
		select {
		case l.held <- struct{}{}:
			return func() { <-l.held; k.leave(name, l) }, nil
		case <-ctx.Done():
		}
	}
	k.leave(name, l)
	return nil, fmt.Errorf("another operation is still running: %w", ctx.Err())
}

func (k *keyedLocks) leave(name string, l *keyedLock) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if l.users--; l.users == 0 {
		delete(k.m, name)
	}
}

// Helper processes share the memory of the agent's unit, so only some work at the same time. Long work, such as packing or
// copying a site, never gets the last places: those are for work that ends within its own short deadline.
const (
	helperPlaces  = 6
	longPlaces    = 4
	placesPerSite = 2
	longPerSite   = 1
	// waitingPerSite keeps one site from filling the agent's connections with requests that wait.
	waitingPerSite = 16
)

type placeQueue struct {
	mu      sync.Mutex
	used    placeCount
	bySite  map[string]*placeCount // sites with a place or a waiter
	waiting []*placeWaiter         // oldest first
}

type placeCount struct{ all, long, waiting int }

type placeWaiter struct {
	sites []string
	long  bool
	ready chan struct{} // closed when it has its places
}

var helperQueue placeQueue

// take gets one place for each site at once, or none: two copies that hold half of what they need would block each other.
func (q *placeQueue) take(ctx context.Context, long bool, sites ...string) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("too many file operations are running: %w", err)
	}
	w := &placeWaiter{sites: sites, long: long, ready: make(chan struct{})}
	if err := q.enter(w); err != nil {
		return nil, err
	}
	release = sync.OnceFunc(func() { q.leave(w) })
	select {
	case <-w.ready:
		return release, nil
	case <-ctx.Done():
		release()
		return nil, fmt.Errorf("too many file operations are running: %w", ctx.Err())
	}
}

func (q *placeQueue) enter(w *placeWaiter) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.bySite == nil {
		q.bySite = map[string]*placeCount{}
	}
	for _, s := range w.sites {
		if c := q.bySite[s]; c != nil && c.waiting >= waitingPerSite {
			return proto.Errorf("conflict", "too many file operations of the site %s are waiting; try again later", s)
		}
	}
	for _, s := range w.sites {
		if q.bySite[s] == nil {
			q.bySite[s] = &placeCount{}
		}
		q.bySite[s].waiting++
	}
	q.waiting = append(q.waiting, w)
	q.hand()
	return nil
}

// leave gives back the places, or the wait for them.
func (q *placeQueue) leave(w *placeWaiter) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := slices.Index(q.waiting, w); i >= 0 {
		q.waiting = slices.Delete(q.waiting, i, i+1)
		for _, s := range w.sites {
			q.bySite[s].waiting--
		}
	} else {
		q.count(w, -1)
	}
	for _, s := range w.sites {
		if c := q.bySite[s]; c != nil && *c == (placeCount{}) {
			delete(q.bySite, s)
		}
	}
	q.hand()
}

// hand gives out free places. Sites with the fewest go first, then the oldest request. Nobody overtakes a request that only
// waits for a free place: otherwise a copy, which needs two at once, might never get them.
func (q *placeQueue) hand() {
	order := slices.Clone(q.waiting)
	held := map[*placeWaiter]int{}
	for _, w := range order {
		for _, s := range w.sites {
			held[w] = max(held[w], q.bySite[s].all)
		}
	}
	slices.SortStableFunc(order, func(a, b *placeWaiter) int { return held[a] - held[b] })
	longBlocked := false
	for _, w := range order {
		if w.long && longBlocked || !q.siteMay(w) {
			continue
		}
		n := len(w.sites)
		if w.long && q.used.long+n > longPlaces {
			longBlocked = true
			continue
		}
		if q.used.all+n > helperPlaces {
			return
		}
		q.count(w, 1)
		for _, s := range w.sites {
			q.bySite[s].waiting--
		}
		q.waiting = slices.DeleteFunc(q.waiting, func(other *placeWaiter) bool { return other == w })
		close(w.ready)
	}
}

func (q *placeQueue) siteMay(w *placeWaiter) bool {
	for _, s := range w.sites {
		if c := q.bySite[s]; c.all >= placesPerSite || w.long && c.long >= longPerSite {
			return false
		}
	}
	return true
}

func (q *placeQueue) count(w *placeWaiter, n int) {
	for _, s := range w.sites {
		for _, c := range []*placeCount{&q.used, q.bySite[s]} {
			c.all += n
			if w.long {
				c.long += n
			}
		}
	}
}
