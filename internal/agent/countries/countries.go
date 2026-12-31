// Package countries keeps which network belongs to which country in a small sorted file, so that a lookup needs neither the 57 MB of the
// address registries nor memory.
package countries

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"slices"
	"sort"
	"time"
)

// Path is written by the agent only.
const Path = "/var/lib/bulwarkcp-countries"

// The file: magic, number of IPv4 and of IPv6 ranges, then both lists. A range is its first and last address, both included, and the
// code. Of IPv6 the first half counts, because nobody gives out less than a /64. All numbers are big endian.
const (
	magic      = "bcpmap1\n" // another format needs another number, then the list is loaded again
	headerSize = len(magic) + 4 + 4
	size4      = 4 + 4 + 2
	size6      = 8 + 8 + 2
	maxRanges  = 1 << 20 // there are a quarter of that
)

// ErrNotLoaded is also the answer for a damaged file.
var ErrNotLoaded = errors.New("the list of countries is not loaded")

// noCountries are codes of the registries for regions and for unknown.
var noCountries = []string{"AP", "EU", "ZZ"}

// Known says whether a code can stand for a country.
func Known(code string) bool {
	return len(code) == 2 && 'A' <= code[0] && code[0] <= 'Z' && 'A' <= code[1] && code[1] <= 'Z' && !slices.Contains(noCountries, code)
}

type span struct {
	from, to uint64
	code     [2]byte
}

// List collects networks for Encode.
type List struct{ v4, v6 []span }

// Full says that there is more than the registries can have, before it takes all memory.
func (l *List) Full() bool { return len(l.v4) > maxRanges || len(l.v6) > maxRanges }

// Add leaves out what is no country, and parts of a /64.
func (l *List) Add(code string, from, to netip.Addr) {
	if !Known(code) || from.BitLen() != to.BitLen() || to.Less(from) {
		return
	}
	first, last := half(from), half(to)
	s := span{first, last, [2]byte{code[0], code[1]}}
	if from.Is4() {
		l.v4 = append(l.v4, s)
		return
	}
	a, b := from.As16(), to.As16()
	if binary.BigEndian.Uint64(a[8:]) == 0 && binary.BigEndian.Uint64(b[8:]) == ^uint64(0) {
		l.v6 = append(l.v6, s)
	}
}

// half is the whole IPv4 address or the first half of an IPv6 address.
func half(a netip.Addr) uint64 {
	if a.Is4() {
		b := a.As4()
		return uint64(binary.BigEndian.Uint32(b[:]))
	}
	b := a.As16()
	return binary.BigEndian.Uint64(b[:])
}

// Encode returns the file and the number of ranges in it.
func (l *List) Encode() (data []byte, ranges int, err error) {
	l.v4, l.v6 = merge(l.v4), merge(l.v6)
	n4, n6 := len(l.v4), len(l.v6)
	if n4 == 0 || n6 == 0 || n4 > maxRanges || n6 > maxRanges {
		return nil, 0, fmt.Errorf("%d IPv4 and %d IPv6 networks can't be right", n4, n6)
	}
	data = make([]byte, 0, headerSize+n4*size4+n6*size6)
	data = append(data, magic...)
	data = binary.BigEndian.AppendUint32(data, uint32(n4))
	data = binary.BigEndian.AppendUint32(data, uint32(n6))
	for _, s := range l.v4 {
		data = binary.BigEndian.AppendUint32(data, uint32(s.from))
		data = binary.BigEndian.AppendUint32(data, uint32(s.to))
		data = append(data, s.code[:]...)
	}
	for _, s := range l.v6 {
		data = binary.BigEndian.AppendUint64(data, s.from)
		data = binary.BigEndian.AppendUint64(data, s.to)
		data = append(data, s.code[:]...)
	}
	return data, n4 + n6, nil
}

// merge sorts, joins neighbours of one country and cuts off what overlaps, because a lookup finds only one range.
func merge(spans []span) []span {
	slices.SortFunc(spans, func(a, b span) int {
		return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(a.to, b.to), slices.Compare(a.code[:], b.code[:]))
	})
	out := spans[:0]
	for _, s := range spans {
		if len(out) == 0 {
			out = append(out, s)
			continue
		}
		last := &out[len(out)-1]
		if s.to <= last.to {
			continue
		}
		s.from = max(s.from, last.to+1) // no overflow: s ends behind it
		if s.code == last.code && s.from == last.to+1 {
			last.to = s.to
			continue
		}
		out = append(out, s)
	}
	return out
}

// File answers from the disk. It is not safe for several goroutines.
type File struct {
	LoadedAt time.Time
	file     *os.File
	n4, n6   int
	entry    [size6]byte
}

// Open returns ErrNotLoaded unless there is a complete list.
func Open(path string) (*File, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotLoaded
	}
	if err != nil {
		return nil, fmt.Errorf("open the list of countries: %w", err)
	}
	list, err := check(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return list, nil
}

func check(f *os.File) (*File, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("read the list of countries: %w", err)
	}
	var head [headerSize]byte
	if !st.Mode().IsRegular() || st.Size() < int64(headerSize) {
		return nil, ErrNotLoaded
	}
	if _, err := f.ReadAt(head[:], 0); err != nil {
		return nil, fmt.Errorf("read the list of countries: %w", err)
	}
	n4, n6 := binary.BigEndian.Uint32(head[len(magic):]), binary.BigEndian.Uint32(head[len(magic)+4:])
	if string(head[:len(magic)]) != magic || n4 == 0 || n6 == 0 || n4 > maxRanges || n6 > maxRanges {
		return nil, ErrNotLoaded
	}
	if st.Size() != int64(headerSize)+int64(n4)*int64(size4)+int64(n6)*int64(size6) {
		return nil, ErrNotLoaded
	}
	return &File{LoadedAt: st.ModTime(), file: f, n4: int(n4), n6: int(n6)}, nil
}

func (f *File) Close() error { return f.file.Close() }

// Find returns the code of the country, or nothing if it is unknown or the address is a private one.
func (f *File) Find(a netip.Addr) (string, error) {
	a = a.Unmap().WithZone("")
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return "", nil
	}
	start, n, size := headerSize, f.n4, size4
	if a.Is6() {
		start, n, size = headerSize+f.n4*size4, f.n6, size6
	}
	wanted, entry := half(a), f.entry[:size]
	var failed error
	read := func(i int) (from, to uint64) {
		if _, err := f.file.ReadAt(entry, int64(start)+int64(i)*int64(size)); err != nil {
			failed = err
		}
		if size == size4 {
			return uint64(binary.BigEndian.Uint32(entry)), uint64(binary.BigEndian.Uint32(entry[4:]))
		}
		return binary.BigEndian.Uint64(entry), binary.BigEndian.Uint64(entry[8:])
	}
	after := sort.Search(n, func(i int) bool { from, _ := read(i); return from > wanted })
	if after == 0 || failed != nil {
		return "", wrap(failed)
	}
	_, to := read(after - 1)
	code := string(entry[size-2:])
	if failed != nil || wanted > to || !Known(code) {
		return "", wrap(failed)
	}
	return code, nil
}

func wrap(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("read the list of countries: %w", err)
}
