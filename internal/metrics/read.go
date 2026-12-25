package metrics

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// reader reads small kernel files with one buffer for all of them.
type reader struct {
	root string
	buf  []byte
}

// lines calls fn for each line and reports whether the file could be read. The line is only valid during the call,
// and fn must not read other files. A line longer than the buffer arrives in pieces.
func (r *reader) lines(path string, fn func(line []byte)) bool {
	fd, err := unix.Open(r.root+path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	held := 0
	for {
		n, err := unix.Read(fd, r.buf[held:])
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return false
		}
		if n == 0 {
			break
		}
		data := r.buf[:held+n]
		for {
			end := bytes.IndexByte(data, '\n')
			if end < 0 {
				break
			}
			fn(data[:end])
			data = data[end+1:]
		}
		if held = copy(r.buf, data); held == len(r.buf) {
			fn(r.buf)
			held = 0
		}
	}
	if held > 0 {
		fn(r.buf[:held])
	}
	return true
}

// number returns the first number of a file, or NaN.
func (r *reader) number(path string) float64 {
	v, first := math.NaN(), true
	r.lines(path, func(line []byte) {
		if first {
			first = false
			f, _ := field(line)
			v = number(f)
		}
	})
	return v
}

// text returns the first line.
func (r *reader) text(path string) string {
	s, first := "", true
	r.lines(path, func(line []byte) {
		if first {
			first, s = false, string(bytes.TrimSpace(line))
		}
	})
	return s
}

func (r *reader) exists(path string) bool {
	_, err := os.Stat(r.root + path)
	return err == nil
}

func (r *reader) readable(path string) bool { return !math.IsNaN(r.number(path)) }

// glob returns matching paths without the root.
func (r *reader) glob(pattern string) []string {
	found, _ := filepath.Glob(r.root + pattern)
	for i := range found {
		found[i] = strings.TrimPrefix(found[i], r.root)
	}
	return found
}

// link returns the last part of a link's target.
func (r *reader) link(path string) string {
	target, err := os.Readlink(r.root + path)
	if err != nil {
		return ""
	}
	return filepath.Base(target)
}

// field cuts the first word off a line.
func field(line []byte) (word, rest []byte) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	j := i
	for j < len(line) && line[j] != ' ' && line[j] != '\t' {
		j++
	}
	return line[i:j], line[j:]
}

// number parses a decimal number without allocating. It returns NaN for anything else.
func number(b []byte) float64 {
	negative := len(b) > 0 && b[0] == '-'
	if negative {
		b = b[1:]
	}
	if len(b) == 0 {
		return math.NaN()
	}
	v, unit := 0.0, 0.0
	for _, c := range b {
		switch {
		case c >= '0' && c <= '9':
			v = v*10 + float64(c-'0')
			unit *= 10
		case c == '.' && unit == 0:
			unit = 1
		default:
			return math.NaN()
		}
	}
	if unit > 1 {
		v /= unit
	}
	if negative {
		return -v
	}
	return v
}

// numbers stores the numbers of a line one after another.
func numbers(line []byte, out []float64) {
	for i := range out {
		var word []byte
		if word, line = field(line); len(word) == 0 {
			return
		}
		out[i] = number(word)
	}
}

// single reads a file with one number.
func single(path string) func(*reader, []float64) {
	return func(r *reader, now []float64) { now[0] = r.number(path) }
}

func index(keys []string) map[string]int {
	at := make(map[string]int, len(keys))
	for i, k := range keys {
		at[k] = i
	}
	return at
}

// keyed reads the numbers of some keys from lines such as "key value" and "key: value kB".
func keyed(path string, keys ...string) func(*reader, []float64) {
	at := index(keys)
	return func(r *reader, now []float64) {
		r.lines(path, func(line []byte) {
			key, rest := field(line)
			if i, ok := at[string(bytes.TrimSuffix(key, []byte(":")))]; ok {
				value, _ := field(rest)
				now[i] = number(value)
			}
		})
	}
}

// headed reads files with a line of names above each line of numbers, such as /proc/net/snmp. A key is "Tcp:InSegs".
func headed(path string, now []float64, r *reader, at map[string]int, columns []int) {
	names := true
	n := 0
	r.lines(path, func(line []byte) {
		word, rest := field(line)
		if names {
			var key [64]byte
			n = copy(key[:], word)
			prefix := n
			for n = 0; n < len(columns); n++ {
				if word, rest = field(rest); len(word) == 0 {
					break
				}
				columns[n] = -1
				if i, ok := at[string(append(key[:prefix], word...))]; ok {
					columns[n] = i
				}
			}
		} else {
			for _, slot := range columns[:n] {
				word, rest = field(rest)
				if slot >= 0 {
					now[slot] = number(word)
				}
			}
		}
		names = !names
	})
}
