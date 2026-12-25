package llm

import (
	"errors"
	"time"

	"bulwarkcp/internal/packs/protocol"
)

// tokens of one model call. The four kinds don't overlap.
type tokens struct{ input, written, read, output int64 }

// bill turns tokens into money.
func (t target) bill(model string, n tokens) protocol.Usage {
	const most = 1 << 30 // more would overflow in the sums
	limited := func(v int64) int64 { return min(max(v, 0), most) }
	n = tokens{limited(n.input), limited(n.written), limited(n.read), limited(n.output)}
	used := protocol.Usage{Input: n.input + n.written + n.read, Output: n.output}
	if t.own {
		return used
	}
	p := priceOf(t.Provider, model)
	written := p.cacheWrite
	if written == 0 {
		written = 1 // where writing to the cache costs nothing extra
	}
	input := p.input * (float64(n.input) + written*float64(n.written) + p.cacheRead*float64(n.read))
	output := p.output * float64(n.output)
	if p.long > 0 && used.Input > p.long {
		input, output = input*p.longInput, output*p.longOutput
	}
	used.Cost = int64((input+output)*t.host.factor + .5)
	return used
}

// settle is the bill of an answer. One that ended before the provider sent its count is estimated.
func (t target) settle(n tokens, finished bool, a attempt) protocol.Usage {
	if finished && n != (tokens{}) {
		return t.bill(t.Model, n)
	}
	if n.input+n.written+n.read == 0 {
		n.input = int64(a.sent / bytesPerToken)
	}
	n.output = max(n.output, guessOutput(int(a.received), a.most, time.Since(a.started)))
	return t.bill(t.Model, n)
}

// attempt is what is known about a request without the help of the provider.
type attempt struct {
	sent     int    // bytes
	received amount // bytes of the answer
	most     int64  // tokens that the request allows for the answer
	started  time.Time
}

// lost is the bill of a request without any answer.
func (t target) lost(err error, a attempt) protocol.Usage {
	if !errors.Is(err, errUnanswered) {
		return protocol.Usage{}
	}
	return t.settle(tokens{}, false, a)
}

const bytesPerToken = 3

// guessOutput looks at the time, too, because thinking isn't sent in full. Otherwise closing the page just before the end
// would get around the budget. The speed is that of fast models: a guess may be too high, but not too low.
func guessOutput(received int, most int64, took time.Duration) int64 {
	const tokensPerSecond = 200
	return min(most, max(int64(received/bytesPerToken), int64(took.Seconds()*tokensPerSecond)))
}
