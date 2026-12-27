package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"bulwarkcp/internal/agent/proto"
	"bulwarkcp/internal/clock"
	"bulwarkcp/internal/lazyre"
)

// keyQuestion goes to a process that sees home folders, but can change nothing. It answers with numbers only.
type keyQuestion struct {
	Accounts []keyAccount `json:"accounts"`
}

type keyAccount struct {
	Name   string   `json:"name"`
	UID    int      `json:"uid"`
	GID    int      `json:"gid"`
	Home   string   `json:"home"`
	Files  []string `json:"files"`
	Types  []string `json:"types"`
	Strict bool     `json:"strict"`
}

const maxKeyFile = 1 << 20

var keySandbox = []string{
	"CapabilityBoundingSet=CAP_DAC_READ_SEARCH", "NoNewPrivileges=yes", "PrivateNetwork=yes", "RestrictAddressFamilies=AF_UNIX",
	"ProtectSystem=strict", "ProtectHome=read-only", "PrivateTmp=yes", "PrivateDevices=yes", "ProtectKernelTunables=yes",
	"ProtectKernelModules=yes", "ProtectKernelLogs=yes", "ProtectControlGroups=yes", "RestrictNamespaces=yes", "LockPersonality=yes",
	"MemoryDenyWriteExecute=yes", "SystemCallArchitectures=native", "SystemCallFilter=@system-service", "SystemCallErrorNumber=EPERM",
	"MemoryMax=64M", "TasksMax=32", "RuntimeMaxSec=15",
}

func init() { Helpers["ssh-count-keys"] = countKeysHelper }

// keysOf names the files that sshd reads for an account, and the kinds of keys it takes.
func keysOf(a account, v sshdValues) keyAccount {
	out := keyAccount{Name: a.name, UID: a.uid, GID: a.gid, Home: a.home, Strict: !v.is("strictmodes", "no")}
	fill := strings.NewReplacer("%%", "%", "%h", a.home, "%u", a.name, "%U", strconv.Itoa(a.uid))
	for _, file := range v.words("authorizedkeysfile") {
		if file == "none" {
			continue
		}
		if file = fill.Replace(file); !path.IsAbs(file) {
			file = path.Join(a.home, file)
		}
		out.Files = append(out.Files, file)
	}
	for kind := range strings.SplitSeq(strings.Join(v["pubkeyacceptedalgorithms"], ","), ",") {
		if !strings.Contains(kind, "-cert-") {
			out.Types = append(out.Types, kind)
		}
	}
	return out
}

func countKeys(ctx context.Context, ask keyQuestion) (map[string]int, error) {
	if len(ask.Accounts) == 0 {
		return nil, nil
	}
	answer := &boundedBuffer{max: proto.MaxFrame}
	if err := runService(ctx, "ssh-count-keys", ask, answer, nil, keySandbox); err != nil {
		return nil, fmt.Errorf("count the SSH keys of the administrators: %w", err)
	}
	counts := map[string]int{}
	if err := json.Unmarshal(answer.Bytes(), &counts); err != nil {
		return nil, fmt.Errorf("count the SSH keys of the administrators: %w", err)
	}
	return counts, nil
}

func countKeysHelper([]string) error {
	var ask keyQuestion
	if err := json.NewDecoder(io.LimitReader(os.Stdin, proto.MaxFrame)).Decode(&ask); err != nil {
		return err
	}
	counts := map[string]int{}
	for _, a := range ask.Accounts {
		counts[a.Name] = a.count(time.Now())
	}
	return json.NewEncoder(os.Stdout).Encode(counts)
}

// count leaves out what sshd wouldn't take, so a file with a problem counts as empty.
func (a keyAccount) count(now time.Time) int {
	seen := map[string]bool{}
	for _, file := range a.Files {
		text, err := a.read(file)
		if err != nil {
			continue
		}
		for line := range bytes.Lines(text) {
			if key, ok := usableKey(line, a.Types, now); ok {
				seen[key] = true
			}
		}
	}
	return len(seen)
}

// read follows the checks of sshd: with StrictModes nobody else may be able to change the file or a folder above it.
func (a keyAccount) read(file string) ([]byte, error) {
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(real, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0) // a FIFO would wait forever
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || !a.mayRead(st) {
		return nil, errUntrusted
	}
	for _, way := range []string{file, real} {
		if err := a.checkWay(way); err != nil {
			return nil, err
		}
	}
	if a.Strict {
		if err := a.checkOwners(real, st); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(io.LimitReader(f, maxKeyFile))
}

// mayRead: sshd opens the file with the rights of the account.
func (a keyAccount) mayRead(st fs.FileInfo) bool { return a.may(st, 4) }

// may leaves out other groups of the account and access lists: then a key is missing here at worst.
func (a keyAccount) may(st fs.FileInfo, right fs.FileMode) bool {
	owner, mode := statOf(st), st.Mode().Perm()
	switch {
	case a.UID == 0:
		return true
	case int(owner.Uid) == a.UID:
		return mode&(right<<6) != 0
	case int(owner.Gid) == a.GID:
		return mode&(right<<3) != 0
	}
	return mode&right != 0
}

// checkWay finds a folder that the account can't pass.
func (a keyAccount) checkWay(file string) error {
	for at := filepath.Dir(file); ; at = filepath.Dir(at) {
		st, err := os.Stat(at)
		if err != nil {
			return err
		}
		if !a.may(st, 1) {
			return errUntrusted
		}
		if at == "/" || at == "." {
			return nil
		}
	}
}

func (a keyAccount) checkOwners(file string, st fs.FileInfo) error {
	home, err := filepath.EvalSymlinks(a.Home)
	if err != nil {
		home = "" // then all folders up to the top count
	}
	for at := file; ; {
		if owner := ownerOf(st); owner != 0 && owner != a.UID || st.Mode().Perm()&0o022 != 0 {
			return errUntrusted
		}
		if at == "/" || at == home {
			return nil
		}
		at = filepath.Dir(at)
		if st, err = os.Stat(at); err != nil {
			return err
		}
	}
}

func usableKey(line []byte, types []string, now time.Time) (string, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] == '#' {
		return "", false
	}
	key, _, options, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil || !accepts(types, key.Type()) || slices.ContainsFunc(options, func(o string) bool { return hinders(o, now) }) {
		return "", false
	}
	return string(key.Marshal()), true
}

func accepts(types []string, kind string) bool {
	if kind == ssh.KeyAlgoRSA {
		return slices.Contains(types, ssh.KeyAlgoRSASHA256) || slices.Contains(types, ssh.KeyAlgoRSASHA512) || slices.Contains(types, kind)
	}
	return slices.Contains(types, kind)
}

// Options of sshd that leave a shell, and whether they have a value in quotes. sshd skips a key with an option that it doesn't know.
// "command" and "cert-authority" are missing on purpose, and so is "from": nobody knows here where people will sit.
var harmlessOptions = map[string]bool{
	"agent-forwarding": false, "no-agent-forwarding": false, "port-forwarding": false, "no-port-forwarding": false, "x11-forwarding": false,
	"no-x11-forwarding": false, "pty": false, "no-pty": false, "user-rc": false, "no-user-rc": false, "restrict": false,
	"no-touch-required": false, "verify-required": false,
	"environment": true, "permitopen": true, "permitlisten": true, "tunnel": true, "expiry-time": true,
}

var quoted = lazyre.New(`^"((?:[^"\\]|\\.)*)"$`)

// hinders finds options that leave no shell. Cloud images put a command before the keys of root that only prints a hint.
func hinders(option string, now time.Time) bool {
	name, value, given := strings.Cut(option, "=")
	name = strings.ToLower(name)
	needsValue, known := harmlessOptions[name]
	if !known || given != needsValue {
		return true
	}
	if !given {
		return false
	}
	text := quoted.FindStringSubmatch(value)
	if text == nil {
		return true
	}
	if name != "expiry-time" {
		return false
	}
	end, err := keyExpiry(text[1])
	return err != nil || !now.Before(end)
}

func keyExpiry(text string) (time.Time, error) {
	zone := clock.Zone()
	if short, ok := strings.CutSuffix(text, "Z"); ok {
		text, zone = short, time.UTC
	}
	for _, form := range []string{"20060102", "200601021504", "20060102150405"} {
		if at, err := time.ParseInLocation(form, text, zone); err == nil {
			return at, nil
		}
	}
	return time.Time{}, errors.New("not a time")
}

func statOf(st fs.FileInfo) *syscall.Stat_t {
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return &syscall.Stat_t{Uid: ^uint32(0), Gid: ^uint32(0)}
	}
	return sys
}
