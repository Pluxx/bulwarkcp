package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
	"unicode/utf8"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/agent/proto"
)

const maxStackConfig = 1 << 20

// configCall is the input of the steps "config-read" and "config-write".
type configCall struct {
	Volume, Path, Etag string
	Text               []byte
}

type configAnswer struct {
	Missing, Changed, Large, Odd bool
	Text                         []byte
	Etag                         string
}

// StackConfigRead reads one settings file of an app from its volume.
func (a *Agent) StackConfigRead(ctx context.Context, in ops.StackConfigReadIn) (out ops.StackConfigReadOut, err error) {
	answer, err := a.stackConfig(ctx, in.Name, "config-read", configCall{Volume: in.Volume, Path: in.Path})
	return ops.StackConfigReadOut{Text: answer.Text, ETag: answer.Etag}, err
}

// StackConfigWrite replaces it, but only if it is still the one that was read.
func (a *Agent) StackConfigWrite(ctx context.Context, in ops.StackConfigWriteIn) (out ops.StackConfigWriteOut, err error) {
	answer, err := a.stackConfig(ctx, in.Name, "config-write", configCall{Volume: in.Volume, Path: in.Path, Etag: in.ETag, Text: in.Text})
	return ops.StackConfigWriteOut{ETag: answer.Etag}, err
}

func (a *Agent) stackConfig(ctx context.Context, name, step string, call configCall) (answer configAnswer, err error) {
	s, err := readyStack(name)
	if err != nil {
		return answer, err
	}
	unlock, err := a.locks.lock(ctx, "stack:"+name)
	if err != nil {
		return answer, err
	}
	defer unlock()
	call.Volume = name + "_" + call.Volume
	input, err := json.Marshal(call)
	if err != nil {
		return answer, err
	}
	if err := s.askData(ctx, step, bytes.NewReader(input), &answer); err != nil {
		return answer, err
	}
	switch {
	case answer.Missing:
		return answer, proto.Errorf("not_found", "the app has not made this file yet")
	case answer.Changed:
		return answer, proto.Errorf("conflict", "the file was changed meanwhile")
	case answer.Large:
		return answer, proto.Errorf("invalid", "the file is larger than %d MB", maxStackConfig>>20)
	case answer.Odd:
		return answer, proto.Errorf("invalid", "this is not a text file")
	}
	return answer, nil
}

func stackConfigStep(home *os.Root, write bool) error {
	var call configCall
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 2*maxStackConfig)).Decode(&call); err != nil {
		return fmt.Errorf("read the call: %w", err)
	}
	answer, err := readConfig(home, call)
	if err == nil && write && answer.Etag != "" {
		answer, err = writeConfig(home, call, answer.Etag)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(answer)
}

func readConfig(home *os.Root, call configCall) (answer configAnswer, err error) {
	at := path.Join(volumePath(call.Volume), call.Path)
	err = noLinks(home, path.Dir(at))
	var st fs.FileInfo
	if err == nil {
		st, err = home.Lstat(at)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return configAnswer{Missing: true}, nil
	case err != nil:
		return answer, err
	case !st.Mode().IsRegular(): // a link or a pipe of the container
		return configAnswer{Odd: true}, nil
	}
	f, err := home.OpenFile(at, os.O_RDONLY|syscall.O_NONBLOCK, 0) // the container may have put a pipe there since, which would block us
	if err != nil {
		return answer, err
	}
	defer f.Close()
	if st, err = f.Stat(); err != nil || !st.Mode().IsRegular() {
		return configAnswer{Odd: true}, err
	}
	text, err := io.ReadAll(io.LimitReader(f, maxStackConfig+1))
	if err != nil {
		return answer, err
	}
	if len(text) > maxStackConfig {
		return configAnswer{Large: true}, nil
	}
	if !utf8.Valid(text) || bytes.IndexByte(text, 0) >= 0 {
		return configAnswer{Odd: true}, nil
	}
	return configAnswer{Text: text, Etag: contentTag(text)}, nil
}

func contentTag(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:16])
}

// writeConfig keeps the owner and the mode, so the app can still read the file.
func writeConfig(home *os.Root, call configCall, current string) (answer configAnswer, err error) {
	if current != call.Etag {
		return configAnswer{Changed: true}, nil
	}
	at := path.Join(volumePath(call.Volume), call.Path)
	st, err := home.Lstat(at)
	if err != nil {
		return answer, err
	}
	owner, err := ownersOf(st)
	if err != nil {
		return answer, err
	}
	next := path.Join(path.Dir(at), ".bulwarkcp-"+strings.ToLower(rand.Text())+".tmp")
	f, err := home.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return answer, err
	}
	defer func() { _ = home.Remove(next) }() // no effect after the rename
	_, err = f.Write(call.Text)
	if err = errors.Join(err, f.Chown(owner.uid, owner.gid), f.Chmod(st.Mode().Perm()), f.Sync(), f.Close()); err != nil {
		return answer, err
	}
	return configAnswer{Etag: contentTag(call.Text)}, home.Rename(next, at)
}
