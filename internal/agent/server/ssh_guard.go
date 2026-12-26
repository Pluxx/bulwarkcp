package server

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"

	"bulwarkcp/internal/agent/exec"
	"bulwarkcp/internal/sshports"
)

// A port of 1024 or above is free for everybody whenever sshd restarts, and whoever takes it keeps sshd out. A small program in the
// kernel lets only root listen there. SocketBindDeny= of systemd does the same, but Ubuntu 24.04 ignores it (ADR 008). Nothing is loaded
// while SSH has a port below 1024.

const (
	cgroupTop     = "/sys/fs/cgroup"
	guardPin      = "/sys/fs/bpf/bulwarkcp-ssh-" // and 4 or 6
	reservedPorts = "/proc/sys/net/ipv4/ip_local_reserved_ports"
)

var guardSandbox = []string{
	"CapabilityBoundingSet=CAP_BPF CAP_NET_ADMIN", "NoNewPrivileges=yes", "RestrictAddressFamilies=AF_UNIX", "ProtectSystem=strict",
	"ProtectHome=yes", "PrivateTmp=yes", "MemoryMax=64M", "RuntimeMaxSec=15",
}

func init() {
	// The arguments are ports that SSH has given up.
	Helpers["ssh-guard"] = func(args []string) error {
		if err := guardSSHPorts(sshports.High(sshports.Read()), args); err != nil {
			return fmt.Errorf("keep other programs off the SSH port: %w", err)
		}
		return nil
	}
}

// loadSSHGuard brings the kernel in line with the saved ports. A kernel that can't do it must not stop the changes of sites: the rules for
// local ports still let nobody else answer from there.
func loadSSHGuard(ctx context.Context, released []int) {
	args := []string{"ssh-guard"}
	for _, p := range sshports.High(released) {
		args = append(args, strconv.Itoa(p))
	}
	if len(sshports.High(sshports.Read())) == 0 && !exists(guardPin+"4") && !exists(guardPin+"6") {
		return
	}
	if _, err := exec.Host(ctx, exec.Cmd{Bin: exec.Self, Args: args}, guardSandbox...); err != nil {
		fmt.Fprintln(os.Stderr, "ssh-guard:", err)
	}
}

func guardSSHPorts(ports []int, released []string) error {
	top, err := os.Open(cgroupTop)
	if err != nil {
		return err
	}
	defer top.Close()
	network, err := networkCookie()
	if err != nil {
		return err
	}
	for _, hook := range []struct {
		name string
		kind uint32
	}{{"4", unix.BPF_CGROUP_INET4_BIND}, {"6", unix.BPF_CGROUP_INET6_BIND}} {
		if err := replaceGuard(int(top.Fd()), guardPin+hook.name, hook.kind, ports, network); err != nil {
			return err
		}
	}
	return reserveSSHPorts(ports, released)
}

// replaceGuard changes the program in one step, so the port is never open. The link ends with its pin, or with this process if it never
// got one: nothing can stay behind that nobody finds again.
func replaceGuard(top int, pin string, kind uint32, ports []int, network uint64) error {
	if len(ports) == 0 {
		if err := os.Remove(pin); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	program, err := loadGuard(kind, bindGuard(ports, network))
	if err != nil {
		return err
	}
	defer unix.Close(program)
	link, err := pinned(pin)
	if err != nil {
		return err
	}
	if link >= 0 {
		defer unix.Close(link)
		return swapGuard(link, program)
	}
	if link, err = attachGuard(top, program, kind); err != nil {
		return err
	}
	defer unix.Close(link)
	return pinGuard(pin, link)
}

// reserveSSHPorts keeps the kernel from giving the ports to a program that asks for any free one, which no bind to them shows.
func reserveSSHPorts(ports []int, released []string) error {
	text, err := os.ReadFile(reservedPorts)
	if err != nil {
		return err
	}
	list := strings.TrimSpace(string(text))
	next := withReserved(list, ports, released)
	if next == list {
		return nil
	}
	return os.WriteFile(reservedPorts, []byte(next+"\n"), 0) //nolint:forbidigo,gosec // a setting of the kernel under a fixed path
}

func withReserved(list string, ports []int, released []string) string {
	parts := strings.FieldsFunc(list, func(r rune) bool { return r == ',' })
	parts = slices.DeleteFunc(parts, func(part string) bool { return slices.Contains(released, part) })
	for _, p := range ports {
		if !slices.ContainsFunc(parts, func(part string) bool { return inPortRange(part, p) }) {
			parts = append(parts, strconv.Itoa(p))
		}
	}
	return strings.Join(parts, ",")
}

func inPortRange(text string, port int) bool {
	first, last, ranged := strings.Cut(text, "-")
	from, err1 := strconv.Atoi(first)
	to, err2 := from, error(nil)
	if ranged {
		to, err2 = strconv.Atoi(last)
	}
	return err1 == nil && err2 == nil && from <= port && port <= to
}

// networkCookie names the network of the server, so that a container may still use the port in its own.
func networkCookie() (uint64, error) {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	return unix.GetsockoptUint64(fd, unix.SOL_SOCKET, unix.SO_NETNS_COOKIE)
}

// instruction is struct bpf_insn.
type instruction struct {
	op   uint8
	regs uint8 // source << 4 | destination
	off  int16
	imm  int32
}

// bindGuard returns 0, which refuses, when a user other than root binds one of the ports in this network. UDP can't get in the way of SSH.
func bindGuard(ports []int, network uint64) []instruction {
	const (
		move, set, call, exit    = 0xbf, 0xb7, 0x85, 0x95
		loadWord, loadLong       = 0x61, 0x18
		ifEqual32, ifNotEqualReg = 0x16, 0x5d
		userPort, protocol       = 24, 36  // in struct bpf_sock_addr
		currentUser, networkOf   = 15, 122 // functions of the kernel
	)
	tail := int16(len(ports))
	code := []instruction{
		{op: move, regs: 1<<4 | 6}, // r6 = context
		{op: call, imm: currentUser},
		{op: ifEqual32, off: tail + 8}, // the lower half is the user; root may
		{op: move, regs: 6<<4 | 1},
		{op: call, imm: networkOf},
		{op: loadLong, regs: 1, imm: int32(uint32(network))}, //nolint:gosec // the bits count
		{imm: int32(uint32(network >> 32))},                  //nolint:gosec // the upper half belongs to the line above
		{op: ifNotEqualReg, regs: 1 << 4, off: tail + 3},     // another network
		{op: loadWord, regs: 6<<4 | 2, off: protocol},
		{op: ifEqual32, regs: 2, off: tail + 1, imm: unix.IPPROTO_UDP},
		{op: loadWord, regs: 6<<4 | 2, off: userPort},
	}
	for i, p := range ports {
		code = append(code, instruction{op: ifEqual32, regs: 2, off: tail - int16(i) + 1, imm: int32(networkOrder(p))})
	}
	return append(code,
		instruction{op: set, imm: 1}, instruction{op: exit},
		instruction{op: set}, instruction{op: exit},
	)
}

func networkOrder(port int) uint16 {
	return binary.NativeEndian.Uint16(binary.BigEndian.AppendUint16(nil, uint16(port)))
}

// The parts of union bpf_attr that these calls need.
type (
	programAttr struct {
		kind, count       uint32
		code, license     uint64
		logLevel, logSize uint32
		log               uint64
		version, flags    uint32
		name              [16]byte
		device, attach    uint32
	}
	linkAttr struct{ program, target, kind, flags uint32 }
	swapAttr struct{ link, program, flags, old uint32 }
	pinAttr  struct {
		path      uint64
		fd, flags uint32
	}
)

func bpf(command int, attr unsafe.Pointer, size uintptr) (int, error) {
	fd, _, errno := unix.Syscall(unix.SYS_BPF, uintptr(command), uintptr(attr), size)
	if errno != 0 {
		return -1, errno
	}
	return int(fd), nil
}

func loadGuard(kind uint32, code []instruction) (int, error) {
	license := []byte("MIT\x00")
	attr := programAttr{kind: unix.BPF_PROG_TYPE_CGROUP_SOCK_ADDR, count: uint32(len(code)), attach: kind}
	copy(attr.name[:], "bulwarkcp_ssh")
	var pins runtime.Pinner
	defer pins.Unpin()
	pins.Pin(&code[0])
	pins.Pin(&license[0])
	attr.code, attr.license = uint64(uintptr(unsafe.Pointer(&code[0]))), uint64(uintptr(unsafe.Pointer(&license[0])))
	fd, err := bpf(unix.BPF_PROG_LOAD, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	if err != nil {
		return -1, fmt.Errorf("load the program into the kernel: %w", err)
	}
	return fd, nil
}

// attachGuard returns the link. Programs of others at the same place stay.
func attachGuard(top, program int, kind uint32) (int, error) {
	attr := linkAttr{program: uint32(program), target: uint32(top), kind: kind}
	link, err := bpf(unix.BPF_LINK_CREATE, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	if err != nil {
		return -1, fmt.Errorf("attach the program: %w", err)
	}
	return link, nil
}

func swapGuard(link, program int) error {
	attr := swapAttr{link: uint32(link), program: uint32(program)}
	if _, err := bpf(unix.BPF_LINK_UPDATE, unsafe.Pointer(&attr), unsafe.Sizeof(attr)); err != nil {
		return fmt.Errorf("replace the program: %w", err)
	}
	return nil
}

func pinGuard(file string, link int) error {
	if _, err := pinCall(unix.BPF_OBJ_PIN, file, uint32(link)); err != nil {
		return fmt.Errorf("remember the program as %s: %w", file, err)
	}
	return nil
}

// pinned returns -1 when there is none.
func pinned(file string) (int, error) {
	fd, err := pinCall(unix.BPF_OBJ_GET, file, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return -1, nil
	}
	if err != nil {
		return -1, fmt.Errorf("find the program %s: %w", file, err)
	}
	return fd, nil
}

func pinCall(command int, file string, fd uint32) (int, error) {
	name := append([]byte(file), 0)
	var pins runtime.Pinner
	defer pins.Unpin()
	pins.Pin(&name[0])
	attr := pinAttr{path: uint64(uintptr(unsafe.Pointer(&name[0]))), fd: fd}
	return bpf(command, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
}
