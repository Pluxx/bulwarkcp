// Package logcount turns logs into numbers. Everything in a log may come from an attacker: nothing of it is kept or returned but parsed
// addresses, and memory and time have limits whatever a log holds. It opens no file itself.
package logcount

import (
	"bufio"
	"errors"
	"io"
	"net/netip"
	"time"
)

// maxLine is what counts of a line. nginx allows longer ones, but how they begin says enough.
const maxLine = 64 << 10

// Budget bounds how much is read. Spent says that something was left out.
type Budget struct {
	Bytes int64
	Until time.Time
	Spent bool
}

// Lines hands out each line without its end. A long one is cut, and the slice is only valid during the call.
func (b *Budget) Lines(r io.Reader, each func(line []byte)) error {
	in := bufio.NewReaderSize(r, maxLine)
	rest := false // of a line that was handed out already
	for n := 0; ; n++ {
		if n%1024 == 0 && !time.Now().Before(b.Until) || b.Bytes <= 0 {
			_, err := in.Peek(1)
			if errors.Is(err, io.EOF) {
				return nil
			}
			b.Spent = err == nil
			return err
		}
		part, err := in.ReadSlice('\n')
		b.Bytes -= int64(len(part))
		cut := errors.Is(err, bufio.ErrBufferFull)
		if err != nil && !cut && !errors.Is(err, io.EOF) {
			return err
		}
		if len(part) > 0 && part[len(part)-1] == '\n' {
			part = part[:len(part)-1]
		}
		if !rest && len(part) > 0 {
			each(part)
		}
		rest = cut
		if err != nil && !cut {
			return nil
		}
	}
}

// maxSources bounds the memory of one list of addresses, to about 1 MB.
const maxSources = 10_000

// sources finds the share of the busiest address without keeping them all (Misra and Gries). Beyond maxSources addresses the share is
// at most 0.01 % too low.
type sources struct {
	seen  map[netip.Addr]int64
	total int64
}

func (s *sources) add(a netip.Addr) {
	if s.seen == nil {
		s.seen = map[netip.Addr]int64{}
	}
	s.total++
	a = network(a)
	if _, known := s.seen[a]; known || len(s.seen) < maxSources {
		s.seen[a]++
		return
	}
	for k, n := range s.seen {
		if n == 1 {
			delete(s.seen, k)
		} else {
			s.seen[k] = n - 1
		}
	}
}

func (s *sources) busiestPercent() int64 {
	if s.total == 0 {
		return 0
	}
	most := int64(0)
	for _, n := range s.seen {
		most = max(most, n)
	}
	return most * 100 / s.total
}

// network counts a /64 as one source: everybody with IPv6 has at least that many addresses.
func network(a netip.Addr) netip.Addr {
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return a
	}
	p, err := a.Prefix(64)
	if err != nil {
		return a
	}
	return p.Addr()
}
