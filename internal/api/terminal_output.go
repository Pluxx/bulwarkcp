package api

import (
	"bytes"
	"sync"
)

// terminalTail is how much output a terminal remembers for the next page that shows it.
const terminalTail = 128 << 10

// terminalOutput passes the output of a shell to one reader. Without a reader it keeps only the tail, so that programs go on.
type terminalOutput struct {
	mu     sync.Mutex
	change *sync.Cond
	tail   []byte
	unread int // bytes at the end of the tail that the reader still has to get
	reader int // number of the current reader; 0: none
	last   int
	cut    bool // the start of the tail may be the rest of a line or of a control sequence
	closed bool
}

func newTerminalOutput() *terminalOutput {
	o := &terminalOutput{}
	o.change = sync.NewCond(&o.mu)
	return o
}

// write waits while the reader is behind, which slows the program down like a real terminal does.
func (o *terminalOutput) write(data []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for o.reader != 0 && !o.closed && o.unread+len(data) > terminalTail {
		o.change.Wait()
	}
	if o.closed { // what the reader still has to get stays as it is
		return
	}
	if over := len(o.tail) + len(data) - terminalTail; over > 0 {
		o.tail, o.cut = o.tail[:copy(o.tail, o.tail[over:])], true
	}
	o.tail = append(o.tail, data...)
	if o.reader != 0 {
		o.unread += len(data)
	}
	o.change.Broadcast()
}

// attach makes the caller the reader, in place of an earlier one, and says how much of what it gets is old.
func (o *terminalOutput) attach() (reader, old int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.last++
	o.reader = o.last
	if line := bytes.IndexByte(o.tail, '\n'); o.cut && line >= 0 {
		o.tail, o.cut = o.tail[line+1:], false
	}
	o.unread = len(o.tail)
	o.change.Broadcast()
	return o.reader, o.unread
}

// detach reports whether the caller still was the reader.
func (o *terminalOutput) detach(reader int) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.reader != reader {
		return false
	}
	o.reader, o.unread = 0, 0
	o.change.Broadcast()
	return true
}

// next waits for output. It returns 0 when there will be none for this reader.
func (o *terminalOutput) next(reader int, buffer []byte) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	for o.reader == reader && o.unread == 0 && !o.closed {
		o.change.Wait()
	}
	if o.reader != reader {
		return 0
	}
	n := copy(buffer, o.tail[len(o.tail)-o.unread:])
	o.unread -= n
	o.change.Broadcast()
	return n
}

func (o *terminalOutput) close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	o.change.Broadcast()
}
