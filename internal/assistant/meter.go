package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	"bulwarkcp/internal/packs/protocol"
)

const (
	bytesPerToken   = 3
	tokensPerSecond = 200   // of fast models, as in the LLM Module
	maxAnswer       = 25000 // tokens of one answer, the most that the module asks any provider for
	cacheWrite      = 1.25  // of the input price
	parallelCalls   = 4     // each is a process

	// maxCallCost is far above what the longest call costs with the dearest model, in millionths of a dollar.
	maxCallCost = 100_000_000
)

// Price is in dollars for a million tokens.
type Price struct{ Input, Output float64 }

// dearest is for models without a known price: more than any other, so that the budget is never passed unnoticed.
var dearest = Price{10, 50}

var slots = make(chan struct{}, parallelCalls)

// meter estimates a call: before it, and when the LLM Module ends without saying what it used.
type meter struct {
	c              Client
	sent, received int // bytes
	started        time.Time
}

func (c Client) usage(sent int, output int64) Usage {
	u := Usage{Input: int64(sent/bytesPerToken) + 1, Output: output}
	if c.Free {
		return u
	}
	p := c.Price
	if p.Input <= 0 || p.Output <= 0 {
		p = dearest
	}
	u.Cost = min(maxCallCost, int64(p.Input*cacheWrite*float64(u.Input)+p.Output*float64(u.Output)+1))
	return u
}

// guess looks at the time, too, because thinking isn't sent in full. Otherwise closing the page just before the end would get
// around the budget.
func (m *meter) guess(took time.Duration) Usage {
	return m.c.usage(m.sent, min(maxAnswer, max(int64(m.received/bytesPerToken), int64(took.Seconds()*tokensPerSecond))))
}

// silent says whether a call may have cost something that nobody told us.
func silent(used Usage, err error) bool {
	if used != (Usage{}) {
		return false
	}
	if n, ok := errors.AsType[*net.OpError](err); ok && (n.Op == "dial" || n.Op == "write") { // the module never got the whole request
		return false
	}
	for _, end := range []error{protocol.ErrUnavailable, protocol.ErrBroken, protocol.ErrTimeout, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, end) {
			return true
		}
	}
	return err == nil // otherwise the module said itself that nothing was used
}

// check replaces what can't be true.
func (m *meter) check(used Usage, err error) (Usage, error) {
	guess := m.guess(time.Since(m.started))
	switch {
	case silent(used, err):
		return guess, err
	case m.c.Free:
		used.Cost = 0
	case used.Cost > maxCallCost:
		return guess, protocol.ErrBroken
	}
	return used, err
}

// pay makes a call within the budget. settled is what the budget says afterwards, err why there is no answer.
func (c Client) pay(ctx context.Context, request any, spend Spend, call func(*meter) (Usage, error)) (settled, err error) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return nil, explain(ctx, ctx.Err())
	}
	raw, err := json.Marshal(request) // for its size only; the key isn't in it
	if err != nil {
		return nil, protocol.ErrBadRequest
	}
	m := &meter{c: c, sent: len(raw)}
	settle, err := spend(ctx, c.usage(m.sent, maxAnswer))
	if err != nil {
		return nil, err
	}
	m.started = time.Now()
	used, err := m.check(call(m))
	settled = settle(context.WithoutCancel(ctx), used) // also when it failed or the person has left
	if err != nil {
		return nil, explain(ctx, err)
	}
	return settled, nil
}
