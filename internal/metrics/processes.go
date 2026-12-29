package metrics

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"io"
	"net/netip"
	"os"
	"os/user"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type Process struct {
	PID           int
	User, Command string
	CPU           float64 // percent of one core
	Memory        int64
}

const (
	topProcesses = 50
	ticks        = 100 // USER_HZ, the same on every architecture Ubuntu supports
	pageSize     = 4096
	kernelName   = 15 // the kernel cuts names here
	maxName      = 80
)

// TopProcesses measures for a moment and returns the busiest processes. It shows program names without arguments,
// because these may hold passwords.
func TopProcesses(ctx context.Context, root string, interval time.Duration) ([]Process, error) {
	r := New(root).reader
	before := map[int]float64{}
	r.scan(func(p Process) { before[p.PID] = p.CPU })
	start := time.Now()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(interval):
	}
	var all []Process
	elapsed := time.Since(start).Seconds()
	r.scan(func(p Process) {
		old, known := before[p.PID]
		if !known || p.CPU < old {
			old = p.CPU
		}
		p.CPU = (p.CPU - old) / elapsed * 100 / ticks
		all = append(all, p)
	})
	slices.SortFunc(all, func(a, b Process) int {
		return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(b.Memory, a.Memory))
	})
	all = all[:min(len(all), topProcesses)]
	for i := range all {
		dir := "/proc/" + strconv.Itoa(all[i].PID)
		if len(all[i].Command) >= kernelName {
			all[i].Command = fullName(all[i].Command, r.start(dir+"/cmdline"))
		}
		r.lines(dir+"/status", func(line []byte) {
			if uid, ok := bytes.CutPrefix(line, []byte("Uid:")); ok {
				_, effective := field(uid)
				word, _ := field(effective)
				all[i].User = userName(string(word))
			}
		})
	}
	return all, nil
}

// start is the beginning of a file.
func (r *reader) start(name string) []byte {
	f, err := os.Open(r.root + name)
	if err != nil {
		return nil
	}
	defer f.Close()
	data := make([]byte, 4096)
	n, _ := io.ReadFull(f, data) // most are shorter
	return data[:n]
}

// fullName finds the whole name of a program in its command line: there it is the program or, for a script, the word after the
// interpreter. Nothing else of the line is shown, because arguments may hold passwords.
func fullName(short string, commandLine []byte) string {
	for i, word := range bytes.SplitN(commandLine, []byte{0}, 4) {
		name := plain([]byte(path.Base(string(word))))
		if i < 3 && len(name) <= maxName && strings.HasPrefix(name, short) && !strings.ContainsAny(name, " =:") {
			return name
		}
	}
	return short
}

// scan reads "pid (command) state ..." of every process. CPU is in ticks here.
func (r *reader) scan(fn func(Process)) {
	r.eachProcess(func(dir string) {
		pid, _ := strconv.Atoi(path.Base(dir))
		line := r.stat(dir)
		open, end := bytes.IndexByte(line, '('), bytes.LastIndexByte(line, ')')
		if open < 0 || end < open {
			return
		}
		var f [22]float64 // from the state on: 11 and 12 are user and system time, 21 is memory
		numbers(line[end+1:], f[:])
		fn(Process{PID: pid, Command: plain(line[open+1 : end]), CPU: f[11] + f[12], Memory: int64(f[21]) * pageSize})
	})
}

// stat joins the lines again: a program can put line breaks into its name, and must not hide that way.
func (r *reader) stat(dir string) (all []byte) {
	r.lines(dir+"/stat", func(line []byte) {
		if all != nil {
			all = append(all, ' ')
		}
		all = append(all, line...)
	})
	return all
}

// PlainName is the name of a program in a form that can be shown.
func PlainName(name string) string { return plain([]byte(name)) }

// UserName is the name of a user, or the number without one.
func UserName(uid int) string { return userName(strconv.Itoa(uid)) }

// plain replaces what a program's name should not contain.
func plain(name []byte) string {
	return strings.Map(func(c rune) rune {
		if !unicode.IsPrint(c) {
			return '?'
		}
		return c
	}, string(name))
}

func userName(uid string) string {
	if u, err := user.LookupId(uid); err == nil {
		return u.Username
	}
	return uid
}

// Listener is an open port. Only root may see which process holds it, so Owner is the user it belongs to.
type Listener struct {
	Protocol, Address, Owner string
	Port                     int
}

const maxListeners = 1000

func Listeners(root string) []Listener {
	r := New(root).reader
	seen := map[Listener]bool{}
	for _, f := range []struct{ file, protocol, state string }{{"tcp", "tcp", "0A"}, {"tcp6", "tcp", "0A"}, {"udp", "udp", "07"}, {"udp6", "udp", "07"}} {
		r.lines("/proc/net/"+f.file, func(line []byte) {
			_, line = field(line)
			local, line := field(line)
			_, line = field(line)
			state, line := field(line)
			for range 3 {
				_, line = field(line)
			}
			uid, _ := field(line)
			address, port, ok := bytes.Cut(local, []byte(":"))
			if !ok || string(state) != f.state || len(seen) >= maxListeners {
				return
			}
			seen[Listener{Protocol: f.protocol, Address: hexAddress(address), Port: int(hex(port)), Owner: string(uid)}] = true
		})
	}
	out := make([]Listener, 0, len(seen))
	names := map[string]string{}
	for l := range seen {
		if names[l.Owner] == "" {
			names[l.Owner] = userName(l.Owner)
		}
		l.Owner = names[l.Owner]
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b Listener) int {
		return cmp.Or(a.Port-b.Port, strings.Compare(a.Protocol, b.Protocol), strings.Compare(a.Address, b.Address))
	})
	return out
}

// ConnectedPorts are the TCP ports of this server that somebody from elsewhere is connected to right now.
func ConnectedPorts(root string) map[int]bool {
	r, out := New(root).reader, map[int]bool{}
	for _, file := range []string{"tcp", "tcp6"} {
		r.lines("/proc/net/"+file, func(line []byte) {
			_, line = field(line)
			local, line := field(line)
			remote, line := field(line)
			state, _ := field(line)
			_, port, ok := bytes.Cut(local, []byte(":"))
			address, _, _ := bytes.Cut(remote, []byte(":"))
			if a, err := netip.ParseAddr(hexAddress(address)); ok && err == nil && string(state) == "01" && !a.IsLoopback() {
				out[int(hex(port))] = true
			}
		})
	}
	return out
}

// hexAddress decodes an address the kernel prints as 32-bit words in the byte order of the machine.
func hexAddress(b []byte) string {
	raw := make([]byte, 0, 16)
	for ; len(b) >= 8 && len(raw) < 16; b = b[8:] {
		raw = binary.NativeEndian.AppendUint32(raw, uint32(hex(b[:8])))
	}
	ip, _ := netip.AddrFromSlice(raw)
	return ip.Unmap().String()
}
