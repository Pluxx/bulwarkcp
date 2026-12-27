package server

import (
	"context"
	"errors"
	"sync"

	"bulwarkcp/internal/agent/proto"
)

// buildSlot lets one build run at a time. A second one doesn't wait: it would hold its job for up to an hour without a sign of life.
type buildSlot struct {
	mu      sync.Mutex
	app     string
	cancel  context.CancelCauseFunc
	release chan struct{} // closed at the end; nil: free
}

var errBuildEnded = errors.New("the app is being deleted")

func (b *buildSlot) take(ctx context.Context, app string) (context.Context, func(), error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.release != nil {
		return nil, nil, proto.Errorf("conflict", "another app is being built right now. Try again when that has ended")
	}
	ctx, cancel := context.WithCancelCause(ctx)
	ended := make(chan struct{})
	b.app, b.cancel, b.release = app, cancel, ended
	return ctx, sync.OnceFunc(func() {
		b.mu.Lock()
		b.app, b.cancel, b.release = "", nil, nil
		b.mu.Unlock()
		cancel(nil)
		close(ended)
	}), nil
}

// end cancels the build of an app and returns when nothing of it runs any more.
func (b *buildSlot) end(ctx context.Context, app string) error {
	b.mu.Lock()
	ended := b.release
	if ended == nil || b.app != app {
		b.mu.Unlock()
		return nil
	}
	b.cancel(errBuildEnded)
	b.mu.Unlock()
	select {
	case <-ended:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
